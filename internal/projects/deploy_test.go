package projects

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"docker-ops-tool/internal/config"
	"docker-ops-tool/internal/database"
	"docker-ops-tool/internal/docker"
)

type driftTargetDocker struct {
	DockerAPI
	container *docker.Container
}

func (d *driftTargetDocker) Inspect(context.Context, string) (*docker.Container, error) {
	if d.container == nil {
		return nil, docker.ErrNotFound
	}
	return d.container, nil
}

func TestRunDeployRejectsSpecDriftBeforeHostSideEffects(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "demo")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	guard, err := NewPathGuard(&config.Config{ProjectsRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	target := &docker.Container{
		ID: "old-container", State: "running", Image: "nginx:latest",
		Ports:  []docker.PortBinding{{HostIP: "127.0.0.1", HostPort: 8081, ContainerPort: 80, Protocol: "tcp"}},
		Labels: map[string]string{docker.LabelProjectID: "9", docker.LabelProjectVersion: "2"},
		Env:    []string{},
	}
	service := &Service{
		docker: &driftTargetDocker{container: target},
		paths:  guard,
		locks:  NewLockSet(),
	}
	project := database.Project{
		ID: 9, Name: "demo", ContainerName: "demo", Env: "dev", Mode: database.ModeManaged,
		ImageMode: database.ImageModeLocal, ImageRepo: "nginx:latest",
		WorkspacePath: workspace, CodePath: ".", Version: 2,
		Ports:         []database.Port{{HostIP: "127.0.0.1", Host: 8080, Container: 80, Protocol: "tcp"}},
		EnvVars:       map[string]string{},
		RestartPolicy: "always",
		ManagedFiles: []database.ManagedFile{{
			Base: database.ResourceBaseCode, Path: "config/app.json", Content: "{}", Mode: "0644",
		}},
	}
	_, err = service.RunDeploy(context.Background(), &database.Job{ID: 1}, DeploySnapshot{Project: project}, func(string, ...any) {})
	if err == nil || !strings.Contains(err.Error(), "检测到规格漂移") {
		t.Fatalf("RunDeploy error = %v, want unconfirmed spec drift", err)
	}
	if _, statErr := os.Stat(filepath.Join(workspace, "config", "app.json")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("managed file was written before spec drift validation: %v", statErr)
	}
}

func TestOnlyManagedFileChanges(t *testing.T) {
	service := &Service{}
	project := &database.Project{
		CodePath: ".",
		ManagedFiles: []database.ManagedFile{
			{Base: database.ResourceBaseCode, Path: "docker/config/config.json"},
			{Base: database.ResourceBaseWorkspace, Path: "docker/config/htpasswd"},
		},
	}
	if !service.onlyManagedFileChanges(project, []string{"docker/config/config.json", "docker/config/htpasswd"}) {
		t.Fatal("expected managed file changes to be ignored")
	}
	if service.onlyManagedFileChanges(project, []string{"docker/config/config.json", "app/main.go"}) {
		t.Fatal("non-managed change must not be ignored")
	}
}

func TestOnlyManagedFileChangesIgnoresWorkspaceBaseWhenCodePathIsNested(t *testing.T) {
	service := &Service{}
	project := &database.Project{
		CodePath: "src",
		ManagedFiles: []database.ManagedFile{
			{Base: database.ResourceBaseWorkspace, Path: "config/htpasswd"},
		},
	}
	if service.onlyManagedFileChanges(project, []string{"config/htpasswd"}) {
		t.Fatal("workspace file outside nested code root is not a Git change")
	}
}
