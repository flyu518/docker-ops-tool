package projects

import (
	"bytes"
	"testing"

	"docker-ops-tool/internal/database"
)

func TestManagedFileContentsNeverEnterDeployInput(t *testing.T) {
	secretContent := "htpasswd-user:$apr1$do-not-log-this"
	secretEnv := "sensitive" + "-env-" + "value"
	snapshot := DeploySnapshot{
		Project: database.Project{
			ID: 1, Name: "test", SecretEnvKeys: []string{"API_TOKEN"},
			EnvVars: map[string]string{"API_TOKEN": secretEnv},
			ManagedFiles: []database.ManagedFile{{
				Path: "docker/config/htpasswd", Content: secretContent, Mode: "0600", HasContent: true, Size: len(secretContent),
			}},
		},
	}
	data, err := MarshalDeployInput(snapshot, snapshot.Project.SecretEnvKeys)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(secretContent)) {
		t.Fatal("deploy input must not contain managed file content")
	}
	if bytes.Contains(data, []byte(secretEnv)) {
		t.Fatal("deploy input must not contain secret environment values")
	}
}

func TestMaskProjectClearsManagedFileContentWithoutMutatingSource(t *testing.T) {
	project := &database.Project{
		ManagedFiles: []database.ManagedFile{{
			Path: "docker/config/config.json", Content: `{"credential":"secret"}`, Mode: "0600", HasContent: true, Size: 24,
		}},
	}
	masked := MaskProject(project)
	if len(masked.ManagedFiles) != 1 || masked.ManagedFiles[0].Content != "" {
		t.Fatalf("managed file content was not masked: %#v", masked.ManagedFiles)
	}
	if project.ManagedFiles[0].Content == "" {
		t.Fatal("masking must not mutate the source project")
	}
}

func TestMaskProjectMasksSecretEnvValuesWithoutMutatingSource(t *testing.T) {
	project := &database.Project{
		EnvVars:       map[string]string{"DB_PASSWORD": "real-secret", "APP_ENV": "test"},
		SecretEnvKeys: []string{"DB_PASSWORD"},
	}
	masked := MaskProject(project)
	if masked.EnvVars["DB_PASSWORD"] != "********" {
		t.Fatalf("secret environment value = %q, want masked", masked.EnvVars["DB_PASSWORD"])
	}
	if masked.EnvVars["APP_ENV"] != "test" {
		t.Fatalf("non-secret environment value = %q, want test", masked.EnvVars["APP_ENV"])
	}
	if project.EnvVars["DB_PASSWORD"] != "real-secret" {
		t.Fatal("masking must not mutate the source project")
	}
}
