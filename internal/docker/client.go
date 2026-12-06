package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"docker-ops-tool/internal/config"
)

var containerNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

const (
	LabelManaged        = "com.docker-ops.managed"
	LabelProjectID      = "com.docker-ops.project-id"
	LabelProjectVersion = "com.docker-ops.project-version"
	LabelJobID          = "com.docker-ops.job-id"
)

// Container is the normalized inspect view used by the platform.
type Container struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Image          string            `json:"image"`
	ImageID        string            `json:"imageId"`
	State          string            `json:"state"`
	Status         string            `json:"status"`
	RunningFor     string            `json:"runningFor,omitempty"`
	Health         string            `json:"health,omitempty"`
	RestartCount   int               `json:"restartCount"`
	StartedAt      time.Time         `json:"startedAt,omitempty"`
	FinishedAt     time.Time         `json:"finishedAt,omitempty"`
	Ports          []PortBinding     `json:"ports"`
	Labels         map[string]string `json:"labels"`
	Mounts         []Mount           `json:"mounts"`
	Env            []string          `json:"-"`
	WorkingDir     string            `json:"workingDir"`
	RestartPolicy  string            `json:"restartPolicy"`
	ComposeProject string            `json:"composeProject,omitempty"`
	NetworkMode    string            `json:"networkMode,omitempty"`
	User           string            `json:"user,omitempty"`
	Privileged     bool              `json:"privileged,omitempty"`
	CapAdd         []string          `json:"capAdd,omitempty"`
	Devices        []string          `json:"devices,omitempty"`
	Memory         int64             `json:"memory,omitempty"`
	NanoCPUs       int64             `json:"nanoCpus,omitempty"`
}

// PortBinding is one exposed container port.
type PortBinding struct {
	HostIP        string `json:"hostIp"`
	HostPort      int    `json:"hostPort"`
	ContainerPort int    `json:"containerPort"`
	Protocol      string `json:"protocol"`
}

// Mount is one container mount.
type Mount struct {
	Type        string `json:"type"`
	Name        string `json:"name,omitempty"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	ReadWrite   bool   `json:"readWrite"`
}

// Stats is a single docker stats sample.
type Stats struct {
	Name     string `json:"Name"`
	CPUPerc  string `json:"CPUPerc"`
	MemUsage string `json:"MemUsage"`
	MemPerc  string `json:"MemPerc"`
	NetIO    string `json:"NetIO"`
	BlockIO  string `json:"BlockIO"`
	PIDs     string `json:"PIDs"`
}

// Client wraps the configured docker binary with structured argv execution.
type Client struct {
	bin     string
	useSudo bool
	timeout time.Duration
}

// NewClient creates a Docker CLI client.
func NewClient(cfg *config.Config) *Client {
	return &Client{bin: cfg.DockerBin, useSudo: cfg.DockerUseSudo, timeout: cfg.DockerTimeout}
}

// Command returns an exec.Cmd with the configured sudo prefix and no shell.
func (c *Client) Command(ctx context.Context, args ...string) *exec.Cmd {
	if c.useSudo {
		full := append([]string{"-n", c.bin}, args...)
		return exec.CommandContext(ctx, "sudo", full...)
	}
	return exec.CommandContext(ctx, c.bin, args...)
}

func (c *Client) run(ctx context.Context, args ...string) ([]byte, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	cmd := c.Command(cmdCtx, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		if cmdCtx.Err() != nil {
			return nil, fmt.Errorf("docker %s: %w", args[0], cmdCtx.Err())
		}
		return nil, fmt.Errorf("docker %s: %s", args[0], truncate(message, 1200))
	}
	return stdout.Bytes(), nil
}

// Version checks the daemon connection.
func (c *Client) Version(ctx context.Context) (string, error) {
	out, err := c.run(ctx, "version", "--format", "{{.Server.Version}}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// ListContainers returns all containers or only running containers.
func (c *Client) ListContainers(ctx context.Context, all bool) ([]Container, error) {
	args := []string{"ps", "--format", "{{json .}}"}
	if all {
		args = append(args, "-a")
	}
	out, err := c.run(ctx, args...)
	if err != nil {
		return nil, err
	}
	var result []Container
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row struct {
			ID         string `json:"ID"`
			Names      string `json:"Names"`
			Image      string `json:"Image"`
			State      string `json:"State"`
			Status     string `json:"Status"`
			RunningFor string `json:"RunningFor"`
			Labels     string `json:"Labels"`
			Ports      string `json:"Ports"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return nil, fmt.Errorf("parse docker ps: %w", err)
		}
		container := Container{
			ID:         row.ID,
			Name:       strings.TrimPrefix(row.Names, "/"),
			Image:      row.Image,
			State:      row.State,
			Status:     row.Status,
			RunningFor: row.RunningFor,
			Labels:     parseLabelList(row.Labels),
		}
		switch {
		case strings.Contains(row.Status, "(unhealthy)"):
			container.Health = "unhealthy"
		case strings.Contains(row.Status, "(healthy)"):
			container.Health = "healthy"
		case strings.Contains(row.Status, "(health: starting)"):
			container.Health = "starting"
		}
		result = append(result, container)
	}
	return result, nil
}

type inspectPortBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}

// Inspect returns normalized container details.
func (c *Client) Inspect(ctx context.Context, name string) (*Container, error) {
	if err := validateContainerName(name); err != nil {
		return nil, err
	}
	out, err := c.run(ctx, "inspect", "--type", "container", name)
	if err != nil {
		if strings.Contains(err.Error(), "No such object") || strings.Contains(err.Error(), "No such container") {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var raw []struct {
		ID    string `json:"Id"`
		Name  string `json:"Name"`
		Image string `json:"Image"`
		State struct {
			Status       string    `json:"Status"`
			Running      bool      `json:"Running"`
			Restarting   bool      `json:"Restarting"`
			Dead         bool      `json:"Dead"`
			Paused       bool      `json:"Paused"`
			RestartCount int       `json:"RestartCount"`
			StartedAt    time.Time `json:"StartedAt"`
			FinishedAt   time.Time `json:"FinishedAt"`
			Health       *struct {
				Status string `json:"Status"`
			} `json:"Health"`
		} `json:"State"`
		Config struct {
			Image      string            `json:"Image"`
			Env        []string          `json:"Env"`
			WorkingDir string            `json:"WorkingDir"`
			Labels     map[string]string `json:"Labels"`
		} `json:"Config"`
		HostConfig struct {
			NetworkMode string   `json:"NetworkMode"`
			Privileged  bool     `json:"Privileged"`
			CapAdd      []string `json:"CapAdd"`
			Memory      int64    `json:"Memory"`
			NanoCPUs    int64    `json:"NanoCpus"`
			User        string   `json:"User"`
			Devices     []struct {
				PathOnHost        string `json:"PathOnHost"`
				PathInContainer   string `json:"PathInContainer"`
				CgroupPermissions string `json:"CgroupPermissions"`
			} `json:"Devices"`
			RestartPolicy struct {
				Name              string `json:"Name"`
				MaximumRetryCount int    `json:"MaximumRetryCount"`
			} `json:"RestartPolicy"`
			PortBindings map[string][]inspectPortBinding `json:"PortBindings"`
		} `json:"HostConfig"`
		NetworkSettings struct {
			Ports map[string][]inspectPortBinding `json:"Ports"`
		} `json:"NetworkSettings"`
		Mounts []struct {
			Type        string `json:"Type"`
			Name        string `json:"Name"`
			Source      string `json:"Source"`
			Destination string `json:"Destination"`
			RW          bool   `json:"RW"`
		} `json:"Mounts"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("parse docker inspect: %w", err)
	}
	if len(raw) == 0 {
		return nil, ErrNotFound
	}
	item := raw[0]
	container := &Container{
		ID:             item.ID,
		Name:           strings.TrimPrefix(item.Name, "/"),
		Image:          item.Config.Image,
		ImageID:        item.Image,
		State:          item.State.Status,
		Status:         item.State.Status,
		RestartCount:   item.State.RestartCount,
		StartedAt:      item.State.StartedAt,
		FinishedAt:     item.State.FinishedAt,
		Labels:         item.Config.Labels,
		Env:            item.Config.Env,
		WorkingDir:     item.Config.WorkingDir,
		RestartPolicy:  restartPolicyString(item.HostConfig.RestartPolicy.Name, item.HostConfig.RestartPolicy.MaximumRetryCount),
		ComposeProject: labelValue(item.Config.Labels, "com.docker.compose.project"),
		NetworkMode:    item.HostConfig.NetworkMode,
		User:           item.HostConfig.User,
		Privileged:     item.HostConfig.Privileged,
		CapAdd:         item.HostConfig.CapAdd,
		Memory:         item.HostConfig.Memory,
		NanoCPUs:       item.HostConfig.NanoCPUs,
	}
	if container.Labels == nil {
		container.Labels = map[string]string{}
	}
	if item.State.Health != nil {
		container.Health = item.State.Health.Status
	}
	for _, device := range item.HostConfig.Devices {
		container.Devices = append(container.Devices, device.PathOnHost+":"+device.PathInContainer)
	}
	portBindings := item.NetworkSettings.Ports
	if len(portBindings) == 0 {
		portBindings = item.HostConfig.PortBindings
	}
	seenPorts := make(map[string]bool)
	for key, values := range portBindings {
		containerPort, protocol, ok := parsePortKey(key)
		if !ok {
			continue
		}
		for _, value := range values {
			hostPort, err := strconv.Atoi(value.HostPort)
			if err != nil || hostPort < 1 || hostPort > 65535 {
				continue
			}
			hostIP := normalizeHostIP(value.HostIP)
			dedupeKey := fmt.Sprintf("%s|%d|%d|%s", hostIP, hostPort, containerPort, protocol)
			if seenPorts[dedupeKey] {
				continue
			}
			seenPorts[dedupeKey] = true
			container.Ports = append(container.Ports, PortBinding{HostIP: hostIP, HostPort: hostPort, ContainerPort: containerPort, Protocol: protocol})
		}
	}
	for _, mount := range item.Mounts {
		container.Mounts = append(container.Mounts, Mount{Type: mount.Type, Name: mount.Name, Source: mount.Source, Destination: mount.Destination, ReadWrite: mount.RW})
	}
	return container, nil
}

// Start starts an existing container.
func (c *Client) Start(ctx context.Context, name string) error {
	if err := validateContainerName(name); err != nil {
		return err
	}
	_, err := c.run(ctx, "start", name)
	return err
}

// Stop stops a container after the configured grace period.
func (c *Client) Stop(ctx context.Context, name string, timeout time.Duration) error {
	if err := validateContainerName(name); err != nil {
		return err
	}
	_, err := c.run(ctx, "stop", "-t", strconv.Itoa(int(timeout.Seconds())), name)
	return err
}

// Restart restarts a container after the configured grace period.
func (c *Client) Restart(ctx context.Context, name string, timeout time.Duration) error {
	if err := validateContainerName(name); err != nil {
		return err
	}
	_, err := c.run(ctx, "restart", "-t", strconv.Itoa(int(timeout.Seconds())), name)
	return err
}

// CreateContainer builds a docker create argv from structured values.
func (c *Client) CreateContainer(ctx context.Context, spec CreateSpec) error {
	if err := validateContainerName(spec.Name); err != nil {
		return err
	}
	if err := validateImageReference(spec.Image); err != nil {
		return err
	}
	args := []string{"create", "--name", spec.Name}
	if spec.RestartPolicy != "" {
		args = append(args, "--restart", spec.RestartPolicy)
	}
	for _, key := range sortedMapKeys(spec.Labels) {
		value := spec.Labels[key]
		args = append(args, "--label", key+"="+value)
	}
	for _, key := range sortedMapKeys(spec.Env) {
		value := spec.Env[key]
		args = append(args, "-e", key+"="+value)
	}
	for _, port := range spec.Ports {
		args = append(args, "-p", formatPortBinding(port))
	}
	for _, volume := range spec.Volumes {
		if err := validateMount(volume); err != nil {
			return err
		}
		value := fmt.Sprintf("type=%s,source=%s,target=%s", volume.Type, volume.Source, volume.Target)
		if volume.ReadOnly {
			value += ",readonly"
		}
		args = append(args, "--mount", value)
	}
	if spec.WorkingDir != "" {
		args = append(args, "--workdir", spec.WorkingDir)
	}
	args = append(args, spec.Image)
	_, err := c.run(ctx, args...)
	return err
}

// CreateSpec is the normalized input to docker create.
type CreateSpec struct {
	Name          string
	Image         string
	RestartPolicy string
	Labels        map[string]string
	Env           map[string]string
	Ports         []PortBinding
	Volumes       []CreateMount
	WorkingDir    string
}

// CreateMount is a normalized docker --mount argument.
type CreateMount struct {
	Type     string
	Source   string
	Target   string
	ReadOnly bool
}

// Rename renames a container.
func (c *Client) Rename(ctx context.Context, oldName, newName string) error {
	if err := validateContainerName(oldName); err != nil {
		return err
	}
	if err := validateContainerName(newName); err != nil {
		return err
	}
	_, err := c.run(ctx, "rename", oldName, newName)
	return err
}

// Remove deletes a container. Running containers must be stopped first.
func (c *Client) Remove(ctx context.Context, name string, force bool) error {
	if err := validateContainerName(name); err != nil {
		return err
	}
	args := []string{"rm"}
	if force {
		args = append(args, "-f")
	}
	args = append(args, name)
	_, err := c.run(ctx, args...)
	return err
}

// Pull pulls an image.
func (c *Client) Pull(ctx context.Context, image string) (string, error) {
	if err := validateImageReference(image); err != nil {
		return "", err
	}
	out, err := c.run(ctx, "pull", image)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Build builds an image.
func (c *Client) Build(ctx context.Context, contextDir, dockerfile, tag string) (string, error) {
	if err := validateImageReference(tag); err != nil {
		return "", err
	}
	if strings.TrimSpace(contextDir) == "" || strings.HasPrefix(contextDir, "-") {
		return "", errors.New("构建上下文无效")
	}
	if strings.TrimSpace(dockerfile) == "" {
		dockerfile = ""
	} else if strings.HasPrefix(dockerfile, "-") || strings.ContainsAny(dockerfile, "\x00\n\r") {
		return "", errors.New("Dockerfile 路径无效")
	}
	args := []string{"build", "-t", tag}
	if dockerfile != "" {
		args = append(args, "-f", dockerfile)
	}
	args = append(args, contextDir)
	out, err := c.run(ctx, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// ImageExists reports whether an image is present locally.
func (c *Client) ImageExists(ctx context.Context, image string) (bool, error) {
	if err := validateImageReference(image); err != nil {
		return false, err
	}
	_, err := c.run(ctx, "image", "inspect", image)
	if err != nil {
		if strings.Contains(err.Error(), "No such image") || strings.Contains(err.Error(), "No such object") {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// ImageID returns the local image ID.
func (c *Client) ImageID(ctx context.Context, image string) (string, error) {
	if err := validateImageReference(image); err != nil {
		return "", err
	}
	out, err := c.run(ctx, "image", "inspect", "--format", "{{.Id}}", image)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Logs returns a bounded log snapshot.
func (c *Client) Logs(ctx context.Context, name string, tail int, timestamps bool) (string, error) {
	if err := validateContainerName(name); err != nil {
		return "", err
	}
	if tail < 1 {
		tail = 200
	}
	if tail > 5000 {
		tail = 5000
	}
	args := []string{"logs", "--tail", strconv.Itoa(tail)}
	if timestamps {
		args = append(args, "--timestamps")
	}
	args = append(args, name)
	out, err := c.run(ctx, args...)
	if err != nil {
		if strings.Contains(err.Error(), "No such object") || strings.Contains(err.Error(), "No such container") {
			return "", ErrNotFound
		}
		return "", err
	}
	return string(out), nil
}

// Stats returns a single stats sample keyed by container name.
func (c *Client) Stats(ctx context.Context) (map[string]Stats, error) {
	out, err := c.run(ctx, "stats", "--no-stream", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	result := map[string]Stats{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var item Stats
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			return nil, err
		}
		result[item.Name] = item
	}
	return result, nil
}

// ExecCommand builds the fixed PTY command. Callers must not pass page input
// into this method.
func (c *Client) ExecCommand(ctx context.Context, name, shell, user string) *exec.Cmd {
	args := []string{"exec", "-it"}
	if user != "" {
		args = append(args, "--user", user)
	}
	args = append(args, name, shell)
	return c.Command(ctx, args...)
}

// DetectShell picks /bin/bash and falls back to /bin/sh without accepting a
// user-supplied command.
func (c *Client) DetectShell(ctx context.Context, name string) (string, error) {
	if err := validateContainerName(name); err != nil {
		return "", err
	}
	for _, shell := range []string{"/bin/bash", "/bin/sh"} {
		cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err := c.run(cmdCtx, "exec", name, "test", "-x", shell)
		cancel()
		if err == nil {
			return shell, nil
		}
	}
	return "", errors.New("容器内没有 /bin/bash 或 /bin/sh")
}

var ErrNotFound = errors.New("docker container not found")

func normalizeHostIP(value string) string {
	if value == "0.0.0.0" || value == "::" {
		return ""
	}
	return value
}

func formatPortBinding(port PortBinding) string {
	hostIP := port.HostIP
	if hostIP != "" {
		if strings.Contains(hostIP, ":") {
			hostIP = "[" + hostIP + "]"
		}
		hostIP += ":"
	}
	return fmt.Sprintf("%s%d:%d/%s", hostIP, port.HostPort, port.ContainerPort, port.Protocol)
}

func parseLabelList(value string) map[string]string {
	result := map[string]string{}
	for _, pair := range strings.Split(value, ",") {
		key, val, ok := strings.Cut(pair, "=")
		if ok {
			result[key] = val
		}
	}
	return result
}

func validateContainerName(name string) error {
	if !containerNamePattern.MatchString(name) {
		return fmt.Errorf("invalid container name %q", name)
	}
	return nil
}

func validateImageReference(image string) error {
	image = strings.TrimSpace(image)
	if image == "" || strings.HasPrefix(image, "-") || strings.ContainsAny(image, " \t\r\n\x00") {
		return fmt.Errorf("invalid image reference %q", image)
	}
	return nil
}

func validateMount(mount CreateMount) error {
	if mount.Type != "bind" && mount.Type != "volume" {
		return fmt.Errorf("invalid mount type %q", mount.Type)
	}
	for label, value := range map[string]string{"source": mount.Source, "target": mount.Target} {
		if strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\x00\n\r,") {
			return fmt.Errorf("invalid mount %s %q", label, value)
		}
	}
	if !strings.HasPrefix(mount.Target, "/") {
		return fmt.Errorf("invalid mount target %q", mount.Target)
	}
	return nil
}

func labelValue(labels map[string]string, key string) string {
	if labels == nil {
		return ""
	}
	return labels[key]
}

func parsePortKey(value string) (int, string, bool) {
	portPart, protocol, _ := strings.Cut(value, "/")
	port, err := strconv.Atoi(portPart)
	if err != nil || port < 1 || port > 65535 {
		return 0, "", false
	}
	if protocol == "" {
		protocol = "tcp"
	}
	if protocol != "tcp" && protocol != "udp" {
		return 0, "", false
	}
	return port, protocol, true
}

func restartPolicyString(name string, retries int) string {
	if name == "" {
		return "no"
	}
	if name == "on-failure" && retries > 0 {
		return fmt.Sprintf("on-failure:%d", retries)
	}
	return name
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "..."
}

func sortedMapKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
