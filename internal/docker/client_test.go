package docker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"docker-ops-tool/internal/config"
)

func TestCreateContainerBuildsShellFreeArgv(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.txt")
	script := filepath.Join(dir, "fake-docker")
	content := "#!/bin/sh\n: > \"$ARGS_FILE\"\nfor arg in \"$@\"; do printf '%s\\n' \"$arg\" >> \"$ARGS_FILE\"; done\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARGS_FILE", argsFile)
	client := NewClient(&config.Config{DockerBin: script, DockerTimeout: 5 * time.Second})
	spec := CreateSpec{
		Name:          "demo",
		Image:         "nginx:1",
		RestartPolicy: "always",
		Labels:        map[string]string{"ops.project.id": "7", "ops.managed": "true"},
		Env:           map[string]string{"B": "2", "A": "1"},
		Ports:         []PortBinding{{HostIP: "127.0.0.1", HostPort: 8080, ContainerPort: 80, Protocol: "tcp"}},
		Volumes:       []CreateMount{{Type: "bind", Source: "/tmp/source", Target: "/app", ReadOnly: true}},
		WorkingDir:    "/app",
	}
	if err := client.CreateContainer(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	want := []string{
		"create", "--name", "demo", "--restart", "always",
		"--label", "ops.managed=true", "--label", "ops.project.id=7",
		"-e", "A=1", "-e", "B=2",
		"-p", "127.0.0.1:8080:80/tcp",
		"--mount", "type=bind,source=/tmp/source,target=/app,readonly",
		"--workdir", "/app", "nginx:1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected argv\n got: %#v\nwant: %#v", got, want)
	}
}

func TestCommandUsesSudoWithoutShell(t *testing.T) {
	client := &Client{bin: "/usr/bin/docker", useSudo: true}
	cmd := client.Command(context.Background(), "ps", "-a")
	if filepath.Base(cmd.Path) != "sudo" {
		t.Fatalf("expected sudo executable, got %s", cmd.Path)
	}
	want := []string{"sudo", "-n", "/usr/bin/docker", "ps", "-a"}
	if !reflect.DeepEqual(cmd.Args, want) {
		t.Fatalf("unexpected command args: %#v", cmd.Args)
	}
}

func TestCreateContainerFormatsIPv6HostIP(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.txt")
	script := filepath.Join(dir, "fake-docker")
	content := "#!/bin/sh\n: > \"$ARGS_FILE\"\nfor arg in \"$@\"; do printf '%s\\n' \"$arg\" >> \"$ARGS_FILE\"; done\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARGS_FILE", argsFile)
	client := NewClient(&config.Config{DockerBin: script, DockerTimeout: 5 * time.Second})
	spec := CreateSpec{
		Name:  "demo",
		Image: "nginx:1",
		Ports: []PortBinding{{HostIP: "::1", HostPort: 8080, ContainerPort: 80, Protocol: "tcp"}},
	}
	if err := client.CreateContainer(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if !reflect.DeepEqual(got, []string{"create", "--name", "demo", "-p", "[::1]:8080:80/tcp", "nginx:1"}) {
		t.Fatalf("unexpected IPv6 argv: %#v", got)
	}
}

func TestCreateContainerRejectsOptionInjectionAndInvalidMount(t *testing.T) {
	client := NewClient(&config.Config{DockerBin: "/bin/true", DockerTimeout: 5 * time.Second})
	tests := []CreateSpec{
		{Name: "-oops", Image: "nginx:1"},
		{Name: "demo", Image: "-image"},
		{Name: "demo", Image: "nginx:1", Volumes: []CreateMount{{Type: "bind", Source: "/tmp/a,b", Target: "/app"}}},
		{Name: "demo", Image: "nginx:1", Volumes: []CreateMount{{Type: "bind", Source: "/tmp/a", Target: "relative"}}},
	}
	for _, spec := range tests {
		if err := client.CreateContainer(context.Background(), spec); err == nil {
			t.Fatalf("expected invalid spec to be rejected: %#v", spec)
		}
	}
}

func TestLogsMapsMissingContainerToNotFound(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-docker")
	content := "#!/bin/sh\necho 'Error response from daemon: No such container: missing' >&2\nexit 1\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	client := NewClient(&config.Config{DockerBin: script, DockerTimeout: 5 * time.Second})
	_, err := client.Logs(context.Background(), "missing", 200, false)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Logs error = %v, want ErrNotFound", err)
	}
}

func TestInspectNormalizesWildcardPortBindings(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-docker")
	content := `#!/bin/sh
cat <<'JSON'
[{"Id":"container-id","Name":"/demo","State":{"Status":"running"},"Config":{"Image":"nginx:1","Env":[],"Labels":{}},"HostConfig":{"PortBindings":{}},"NetworkSettings":{"Ports":{"80/tcp":[{"HostIp":"0.0.0.0","HostPort":"8080"},{"HostIp":"::","HostPort":"8080"}]}},"Mounts":[]}]
JSON
`
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	client := NewClient(&config.Config{DockerBin: script, DockerTimeout: 5 * time.Second})
	container, err := client.Inspect(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(container.Ports) != 1 {
		t.Fatalf("ports = %#v, want one normalized binding", container.Ports)
	}
	if container.Ports[0].HostIP != "" || container.Ports[0].HostPort != 8080 || container.Ports[0].ContainerPort != 80 {
		t.Fatalf("unexpected normalized port: %#v", container.Ports[0])
	}
}
