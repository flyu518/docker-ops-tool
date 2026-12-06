package projects

import (
	"strings"
	"testing"

	"docker-ops-tool/internal/database"
)

func TestPrepareManagedFilesInheritsExistingContentAndMode(t *testing.T) {
	existing := []database.ManagedFile{
		{Path: "docker/config/config.json", Content: `{"env":"dev"}`, Mode: "0600"},
	}
	incoming := []database.ManagedFile{
		{Path: "docker/config/config.json", Content: "", Mode: ""},
	}
	files, err := prepareManagedFiles(incoming, existing)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("expected one managed file, got %d", len(files))
	}
	if files[0].Content != `{"env":"dev"}` {
		t.Fatalf("existing content was not inherited: %q", files[0].Content)
	}
	if files[0].Mode != "0600" {
		t.Fatalf("existing mode was not inherited: %s", files[0].Mode)
	}
	if !files[0].HasContent || files[0].Size != len(`{"env":"dev"}`) {
		t.Fatalf("unexpected metadata: %#v", files[0])
	}
}

func TestPrepareManagedFilesRequiresContentForNewFile(t *testing.T) {
	_, err := prepareManagedFiles([]database.ManagedFile{{Path: "docker/config/htpasswd"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "必须提供完整内容") {
		t.Fatalf("expected missing-content error, got %v", err)
	}
}

func TestPrepareManagedFilesAllowsRemovingAllFiles(t *testing.T) {
	files, err := prepareManagedFiles([]database.ManagedFile{}, []database.ManagedFile{
		{Path: "docker/config/config.json", Content: "saved", Mode: "0644"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("expected all files removed, got %#v", files)
	}
}

func TestPrepareManagedFilesRejectsUnsafeInputs(t *testing.T) {
	tests := []struct {
		name string
		file database.ManagedFile
	}{
		{name: "absolute", file: database.ManagedFile{Path: "/etc/passwd", Content: "x"}},
		{name: "traversal", file: database.ManagedFile{Path: "../config.json", Content: "x"}},
		{name: "git", file: database.ManagedFile{Path: ".git/config", Content: "x"}},
		{name: "mode", file: database.ManagedFile{Path: "config.json", Content: "x", Mode: "0999"}},
		{name: "duplicate", file: database.ManagedFile{Path: "config.json", Content: "x"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := []database.ManagedFile{test.file}
			if test.name == "duplicate" {
				input = append(input, test.file)
			}
			if _, err := prepareManagedFiles(input, nil); err == nil {
				t.Fatalf("expected %s input to be rejected", test.name)
			}
		})
	}
}

func TestPrepareManagedFilesAllowsArbitraryModeAndHostBase(t *testing.T) {
	files, err := prepareManagedFiles([]database.ManagedFile{
		{Base: database.ResourceBaseHost, Path: "/srv/app/config.json", Content: "{}", Mode: "0777"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Mode != "0777" || files[0].Base != database.ResourceBaseHost {
		t.Fatalf("unexpected prepared file: %#v", files)
	}
}

func TestPrepareManagedFilesRejectsOversizedContent(t *testing.T) {
	_, err := prepareManagedFiles([]database.ManagedFile{{
		Path: "config.json", Content: strings.Repeat("x", maxManagedFileBytes+1),
	}}, nil)
	if err == nil {
		t.Fatal("expected oversized content to be rejected")
	}
}
