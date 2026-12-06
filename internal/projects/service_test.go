package projects

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"docker-ops-tool/internal/config"
	"docker-ops-tool/internal/database"
	"docker-ops-tool/internal/docker"
)

type delayedStatsDocker struct {
	DockerAPI
	delay time.Duration
	calls atomic.Int32
}

type inspectDocker struct {
	DockerAPI
	container *docker.Container
	err       error
}

type portListDocker struct {
	DockerAPI
	containers []docker.Container
	details    map[string]*docker.Container
	inspected  atomic.Int32
}

func (d *inspectDocker) Inspect(context.Context, string) (*docker.Container, error) {
	return d.container, d.err
}

func (d *portListDocker) ListContainers(context.Context, bool) ([]docker.Container, error) {
	return d.containers, nil
}

func (d *portListDocker) Inspect(_ context.Context, name string) (*docker.Container, error) {
	d.inspected.Add(1)
	container, ok := d.details[name]
	if !ok {
		return nil, docker.ErrNotFound
	}
	return container, nil
}

func (d *delayedStatsDocker) Stats(context.Context) (map[string]docker.Stats, error) {
	d.calls.Add(1)
	time.Sleep(d.delay)
	return map[string]docker.Stats{"demo-api-dev": {CPUPerc: "1%", MemUsage: "1MiB / 1GiB"}}, nil
}

func TestBuildViewKeepsConfiguredPortsAndStartedAt(t *testing.T) {
	startedAt := time.Date(2026, 12, 6, 10, 30, 0, 0, time.Local)
	service := &Service{
		docker: &inspectDocker{container: &docker.Container{
			ID: "abc", State: "running", StartedAt: startedAt,
			Labels: map[string]string{docker.LabelProjectID: "7"},
		}},
		locks: NewLockSet(),
	}
	project := &database.Project{
		ID: 7, Name: "demo", ContainerName: "demo", Mode: database.ModeManaged,
		Ports: []database.Port{{Host: 8080, Container: 80, Protocol: "tcp"}},
	}
	view := service.buildView(context.Background(), project, nil, true)
	if view.StartedAt == nil || !view.StartedAt.Equal(startedAt) {
		t.Fatalf("StartedAt = %v, want %s", view.StartedAt, startedAt)
	}
	if len(view.Ports) != 1 || view.Ports[0].HostPort != 8080 || view.Ports[0].ContainerPort != 80 {
		t.Fatalf("Ports = %#v, want configured fallback port", view.Ports)
	}
}

func TestBuildListViewRunningForAndStatus(t *testing.T) {
	service := &Service{locks: NewLockSet()}
	project := &database.Project{ID: 7, Name: "demo", ContainerName: "demo", Mode: database.ModeManaged}
	container := &docker.Container{
		ID: "abc", State: "running", RunningFor: "2 hours",
		Labels: map[string]string{docker.LabelProjectID: "7"},
	}
	view := service.buildListView(project, container, nil, nil)
	if view.Status != StatusRunning || view.RunningFor != "2 hours" {
		t.Fatalf("view = %#v, want running with runtime duration", view)
	}
	if missing := service.buildListView(project, nil, nil, nil); missing.Status != StatusMissing {
		t.Fatalf("missing status = %q", missing.Status)
	}
	if unknown := service.buildListView(project, nil, nil, context.DeadlineExceeded); unknown.Status != StatusUnknown || unknown.Error == "" {
		t.Fatalf("docker error view = %#v", unknown)
	}
}

func TestStatsSnapshotDoesNotBlockOnDockerStats(t *testing.T) {
	service := &Service{docker: &delayedStatsDocker{delay: 200 * time.Millisecond}}
	started := time.Now()
	if stats := service.statsSnapshot(); len(stats) != 0 {
		t.Fatalf("first snapshot must use the empty cache, got %v", stats)
	}
	if elapsed := time.Since(started); elapsed > 50*time.Millisecond {
		t.Fatalf("stats snapshot blocked for %s", elapsed)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if stats := service.statsSnapshot(); stats["demo-api-dev"].CPUPerc == "1%" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("background docker stats did not populate the cache")
}

func TestCheckRuntimePortConflictsIgnoresStoppedContainers(t *testing.T) {
	dockerAPI := &portListDocker{
		containers: []docker.Container{{Name: "stopped-port", State: "exited"}},
	}
	service := &Service{docker: dockerAPI}
	project := &database.Project{
		ContainerName: "demo",
		Ports:         []database.Port{{Host: 8080, Container: 80, Protocol: "tcp"}},
	}
	if err := service.checkRuntimePortConflicts(context.Background(), project); err != nil {
		t.Fatalf("stopped container must not reserve a host port: %v", err)
	}
	if calls := dockerAPI.inspected.Load(); calls != 0 {
		t.Fatalf("stopped container was inspected %d times", calls)
	}
}

func TestCheckRuntimePortConflictsDetectsRunningContainer(t *testing.T) {
	dockerAPI := &portListDocker{
		containers: []docker.Container{{Name: "running-port", State: "running"}},
		details: map[string]*docker.Container{
			"running-port": {
				Name:  "running-port",
				Ports: []docker.PortBinding{{HostPort: 8080, ContainerPort: 80, Protocol: "tcp"}},
			},
		},
	}
	service := &Service{docker: dockerAPI}
	project := &database.Project{
		ContainerName: "demo",
		Ports:         []database.Port{{Host: 8080, Container: 80, Protocol: "tcp"}},
	}
	err := service.checkRuntimePortConflicts(context.Background(), project)
	if err == nil || !strings.Contains(err.Error(), "8080") {
		t.Fatalf("running container port conflict was not detected: %v", err)
	}
}

func TestSpecDriftDetectsContainerPortChange(t *testing.T) {
	service := &Service{}
	project := &database.Project{
		Ports:         []database.Port{{HostIP: "127.0.0.1", Host: 8080, Container: 80, Protocol: "tcp"}},
		EnvVars:       map[string]string{},
		PrepareDirs:   []database.PrepareDir{},
		ManagedFiles:  []database.ManagedFile{},
		Volumes:       []database.Volume{},
		RestartPolicy: "",
	}
	container := &docker.Container{
		Ports:  []docker.PortBinding{{HostIP: "127.0.0.1", HostPort: 8080, ContainerPort: 8080, Protocol: "tcp"}},
		Labels: map[string]string{docker.LabelProjectVersion: "1"},
		Env:    []string{},
	}
	drift := service.specDrift(context.Background(), project, container)
	if !strings.Contains(strings.Join(drift, "\n"), "port drift") {
		t.Fatalf("drift = %#v, want container port change to be detected", drift)
	}
}

func TestSpecDriftDetectsMountModeAndExtraMount(t *testing.T) {
	service := &Service{}
	project := &database.Project{
		Volumes:       []database.Volume{{Source: "data", SourceType: database.VolumeSourceVolume, Target: "/data", ReadOnly: true}},
		Ports:         []database.Port{},
		EnvVars:       map[string]string{},
		PrepareDirs:   []database.PrepareDir{},
		ManagedFiles:  []database.ManagedFile{},
		RestartPolicy: "",
		Version:       1,
	}
	container := &docker.Container{
		Mounts: []docker.Mount{
			{Type: "volume", Name: "data", Destination: "/data", ReadWrite: true},
			{Type: "bind", Source: "/tmp/extra", Destination: "/extra", ReadWrite: true},
		},
		Labels: map[string]string{docker.LabelProjectVersion: "1"},
		Env:    []string{},
	}
	drift := service.specDrift(context.Background(), project, container)
	text := strings.Join(drift, "\n")
	if !strings.Contains(text, "mount read-only drift at /data") {
		t.Fatalf("drift = %#v, want read-only mount drift", drift)
	}
	if !strings.Contains(text, "unexpected mount at /extra") {
		t.Fatalf("drift = %#v, want extra mount drift", drift)
	}
}

func TestApplyProjectResourcesKeepsManagedFileMode(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "project")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	guard, err := NewPathGuard(&config.Config{ProjectsRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	service := &Service{paths: guard}
	project := &database.Project{
		WorkspacePath: workspace,
		CodePath:      ".",
		PrepareDirs: []database.PrepareDir{{
			Base: database.ResourceBaseCode, Path: "config", Mode: "0775", Recursive: true, DirMode: "0755", FileMode: "0644",
		}},
		ManagedFiles: []database.ManagedFile{{
			Base: database.ResourceBaseCode, Path: "config/app.json", Content: "{}", Mode: "0600",
		}},
	}
	if err := service.applyProjectResources(project, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(workspace, "config", "app.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("managed file mode = %o, want 600", info.Mode().Perm())
	}
}
