package projects

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"docker-ops-tool/internal/config"
	"docker-ops-tool/internal/database"
)

func TestImageOnlyProjectAllowsEmptyWorkspace(t *testing.T) {
	root := t.TempDir()
	guard, err := NewPathGuard(&config.Config{ProjectsRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	validator := NewValidator(&config.Config{Addr: "127.0.0.1:8090"}, guard, nil, nil)
	project := &database.Project{
		Name: "observe-only", ContainerName: "observe-only", Env: "dev",
		Mode: database.ModeObserved, Runtime: "custom", ImageMode: database.ImageModeLocal,
		ImageRepo: "nginx:latest", RestartPolicy: "always",
		Ports: []database.Port{}, EnvVars: map[string]string{}, SecretEnvKeys: []string{},
		Volumes: []database.Volume{}, PrepareDirs: []database.PrepareDir{},
	}
	if err := validator.Validate(context.Background(), project); err != nil {
		t.Fatalf("observed project without host path rejected: %v", err)
	}
	project.Mode = database.ModeManaged
	if err := validator.Validate(context.Background(), project); err != nil {
		t.Fatalf("image-only managed project without workspace must be valid: %v", err)
	}
	project.Volumes = []database.Volume{{Source: ".", SourceType: database.VolumeSourceCode, Target: "/app"}}
	if err := validator.Validate(context.Background(), project); err == nil {
		t.Fatal("workspace volume without workspace must be rejected")
	}
}

func TestImageOnlyProjectWithHostManagedFileAndMount(t *testing.T) {
	root := t.TempDir()
	configRoot := t.TempDir()
	configDir := filepath.Join(configRoot, "docker", "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	guard, err := NewPathGuard(&config.Config{ProjectsRoots: []string{root}, AllowedHostPaths: []string{configRoot}})
	if err != nil {
		t.Fatal(err)
	}
	validator := NewValidator(&config.Config{Addr: "127.0.0.1:8090"}, guard, nil, nil)
	project := &database.Project{
		Name: "image-with-config", ContainerName: "image-with-config", Env: "dev",
		Mode: database.ModeManaged, Runtime: "custom", ImageMode: database.ImageModePull,
		ImageRepo: "nginx", ImageTag: "latest", RestartPolicy: "always",
		Ports: []database.Port{}, EnvVars: map[string]string{}, SecretEnvKeys: []string{},
		Volumes: []database.Volume{
			{Source: configDir, SourceType: database.VolumeSourceHost, Target: "/etc/app"},
			{Source: filepath.Join(configDir, "config.json"), SourceType: database.VolumeSourceHost, Target: "/etc/app/config.json"},
			{Source: filepath.Join(configDir, "htpasswd"), SourceType: database.VolumeSourceHost, Target: "/etc/nginx/htpasswd", ReadOnly: true},
		},
		ManagedFiles: []database.ManagedFile{
			{Base: database.ResourceBaseHost, Path: filepath.Join(configDir, "config.json"), Mode: "0640", Content: "{}"},
			{Base: database.ResourceBaseHost, Path: filepath.Join(configDir, "htpasswd"), Mode: "0600", Content: "user:hash"},
		},
		PrepareDirs: []database.PrepareDir{},
	}
	if err := validator.Validate(context.Background(), project); err != nil {
		t.Fatalf("image-only project with host managed files must be valid: %v", err)
	}
	for _, file := range project.ManagedFiles {
		if err := guard.WriteManagedFile("", "", file); err != nil {
			t.Fatalf("write managed file %s: %v", file.Path, err)
		}
	}
	for _, volume := range project.Volumes {
		if _, err := guard.ResolveVolumeSource("", "", volume, false); err != nil {
			t.Fatalf("resolve host mount %s: %v", volume.Source, err)
		}
	}
}

func TestProjectWithSubdirectoryCode(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "project")
	if err := os.MkdirAll(filepath.Join(workspace, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	guard, err := NewPathGuard(&config.Config{ProjectsRoots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	validator := NewValidator(&config.Config{Addr: "127.0.0.1:8090"}, guard, nil, nil)
	project := &database.Project{
		Name: "subdir", ContainerName: "subdir", Env: "dev",
		Mode: database.ModeManaged, Runtime: "php", ImageMode: database.ImageModePull,
		ImageRepo: "nginx", ImageTag: "latest", WorkspacePath: workspace, CodePath: "src", RestartPolicy: "always",
		Ports: []database.Port{}, EnvVars: map[string]string{}, SecretEnvKeys: []string{},
		Volumes: []database.Volume{{Source: ".", SourceType: database.VolumeSourceCode, Target: "/application"}},
		PrepareDirs: []database.PrepareDir{
			{Base: database.ResourceBaseWorkspace, Path: "var/cache", Mode: "0770"},
			{Base: database.ResourceBaseCode, Path: "runtime", Mode: "0775"},
		},
		ManagedFiles: []database.ManagedFile{
			{Base: database.ResourceBaseWorkspace, Path: "docker/config/config.json", Mode: "0640", Content: "{}"},
			{Base: database.ResourceBaseCode, Path: "config/local.php", Mode: "0600", Content: "<?php\n"},
		},
	}
	if err := validator.Validate(context.Background(), project); err != nil {
		t.Fatalf("subdirectory code project rejected: %v", err)
	}
}

func TestPortKeyTreatsWildcardBindingsAsEquivalent(t *testing.T) {
	if portKey("", 8080, "tcp") != portKey("0.0.0.0", 8080, "tcp") {
		t.Fatal("empty and IPv4 wildcard bindings must be equivalent")
	}
	if portKey("", 8080, "tcp") != portKey("::", 8080, "tcp") {
		t.Fatal("empty and IPv6 wildcard bindings must be equivalent")
	}
}

func TestValidRestartPolicyAllowsDockerOnFailure(t *testing.T) {
	if !validRestartPolicy("on-failure") {
		t.Fatal("on-failure without retry limit must be accepted for adopted containers")
	}
	if !validRestartPolicy("on-failure:5") {
		t.Fatal("on-failure:5 must be accepted")
	}
	if validRestartPolicy("on-failure:0") {
		t.Fatal("on-failure:0 must be rejected")
	}
}
