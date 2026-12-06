package projects

import (
	"strings"
	"testing"

	"docker-ops-tool/internal/config"
	"docker-ops-tool/internal/database"
)

func TestBuildCopySuggestionsAvoidsNamesWorkspaceAndPorts(t *testing.T) {
	source := database.Project{
		ID: 1, Name: "demo-api-dev", ContainerName: "demo-api-dev",
		WorkspacePath: "/srv/apps/demo-api-dev",
		Ports:         []database.Port{{Host: 8090, Container: 80, Protocol: "tcp"}},
	}
	existing := []database.Project{
		source,
		{ID: 2, Name: "demo-api-dev-copy", ContainerName: "demo-api-dev-copy", WorkspacePath: "/srv/apps/demo-api-dev-copy"},
	}
	cfg := &config.Config{Addr: "127.0.0.1:8090"}
	suggestions := buildCopySuggestions(cfg, source, existing)

	if suggestions.Name != "demo-api-dev-copy-2" {
		t.Fatalf("name = %q, want demo-api-dev-copy-2", suggestions.Name)
	}
	if suggestions.ContainerName != "demo-api-dev-copy-2" {
		t.Fatalf("containerName = %q, want demo-api-dev-copy-2", suggestions.ContainerName)
	}
	if suggestions.WorkspacePath != "/srv/apps/demo-api-dev-copy-2" {
		t.Fatalf("workspacePath = %q, want /srv/apps/demo-api-dev-copy-2", suggestions.WorkspacePath)
	}
	if len(suggestions.Ports) != 1 || suggestions.Ports[0].Host != 8091 {
		t.Fatalf("ports = %+v, want host 8091", suggestions.Ports)
	}
}

func TestBuildCopySuggestionsSkipsPlatformPort(t *testing.T) {
	source := database.Project{
		ID: 1, Name: "api", ContainerName: "api",
		Ports: []database.Port{{Host: 8089, Container: 80, Protocol: "tcp"}},
	}
	cfg := &config.Config{Addr: "0.0.0.0:8090"}
	suggestions := buildCopySuggestions(cfg, source, []database.Project{source})
	if len(suggestions.Ports) != 1 || suggestions.Ports[0].Host != 8091 {
		t.Fatalf("ports = %+v, want host 8091 after skipping platform port", suggestions.Ports)
	}
}

func TestBuildCopySuggestionsWarnsWhenWorkspaceWillNotBeCreated(t *testing.T) {
	source := database.Project{
		ID: 1, Name: "existing-dir", ContainerName: "existing-dir",
		WorkspacePath: "/srv/apps/existing-dir", GitEnabled: false,
	}
	suggestions := buildCopySuggestions(&config.Config{}, source, []database.Project{source})
	if suggestions.WorkspacePath != "/srv/apps/existing-dir-copy" {
		t.Fatalf("workspacePath = %q, want copy path", suggestions.WorkspacePath)
	}
	if len(suggestions.Warnings) != 1 {
		t.Fatalf("warnings = %v, want one warning", suggestions.Warnings)
	}
}

func TestUniqueCopyNameTruncatesAtUTF8Boundary(t *testing.T) {
	got := uniqueCopyName("项目项目项目项目项目", 16, map[string]bool{}, "-copy")
	if len(got) > 16 {
		t.Fatalf("name length = %d, want <= 16", len(got))
	}
	if got[len(got)-len("-copy"):] != "-copy" {
		t.Fatalf("name = %q, want -copy suffix", got)
	}
}

func TestBuildCopySuggestionsWarnsAboutSharedHostResourcesAndVolumes(t *testing.T) {
	source := database.Project{
		ID: 1, Name: "shared", ContainerName: "shared", GitEnabled: true,
		WorkspacePath: "/srv/apps/shared",
		ManagedFiles:  []database.ManagedFile{{Base: database.ResourceBaseHost, Path: "/srv/config/shared.json"}},
		PrepareDirs:   []database.PrepareDir{{Base: database.ResourceBaseHost, Path: "/srv/runtime/shared"}},
		Volumes: []database.Volume{
			{Source: "/srv/shared-data", SourceType: database.VolumeSourceHost, Target: "/data"},
			{Source: "shared-volume", SourceType: database.VolumeSourceVolume, Target: "/volume"},
		},
	}
	suggestions := buildCopySuggestions(&config.Config{}, source, []database.Project{source})
	text := strings.Join(suggestions.Warnings, "\n")
	if !strings.Contains(text, "宿主绝对路径资源") {
		t.Fatalf("warnings = %#v, want host resource warning", suggestions.Warnings)
	}
	if !strings.Contains(text, "shared-volume") {
		t.Fatalf("warnings = %#v, want shared named volume warning", suggestions.Warnings)
	}
}
