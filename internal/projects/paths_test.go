package projects

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"docker-ops-tool/internal/config"
	"docker-ops-tool/internal/database"
)

func testGuard(t *testing.T) (*PathGuard, string, string, string) {
	t.Helper()
	root := t.TempDir()
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	allowedDir := t.TempDir()
	guard, err := NewPathGuard(&config.Config{ProjectsRoots: []string{root}, AllowedHostPaths: []string{allowedDir}})
	if err != nil {
		t.Fatal(err)
	}
	return guard, root, project, allowedDir
}

func TestPathGuardRejectsSymlinkEscape(t *testing.T) {
	guard, _, project, _ := testGuard(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(project, "leak")); err != nil {
		t.Fatal(err)
	}
	if _, err := guard.ResolveHostPath(filepath.Join(project, "leak"), false); err == nil {
		t.Fatal("expected symlinked host path to be rejected")
	}
	if _, err := guard.ResolveHostPath(filepath.Join(project, "leak", "new"), true); err == nil {
		t.Fatal("expected missing path below symlink to be rejected")
	}
}

func TestPrepareDirCreatesAndChmods(t *testing.T) {
	guard, _, project, _ := testGuard(t)
	dir := database.PrepareDir{Base: database.ResourceBaseCode, Path: "runtime/logs", Mode: "0770"}
	path, err := guard.PrepareDir(project, ".", dir)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(project, "runtime", "logs")
	resolvedWant, err := filepath.EvalSymlinks(want)
	if err != nil {
		t.Fatal(err)
	}
	if path != resolvedWant {
		t.Fatalf("path = %q, want %q", path, resolvedWant)
	}
	assertMode(t, want, 0o770)
	if err := os.Chmod(want, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := guard.PrepareDir(project, ".", dir); err != nil {
		t.Fatal(err)
	}
	assertMode(t, want, 0o770)
}

func TestPrepareDirRecursiveSplitsModesAndSkipsSymlinks(t *testing.T) {
	guard, _, project, _ := testGuard(t)
	root := filepath.Join(project, "app")
	if err := os.MkdirAll(filepath.Join(root, "data", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.php"), []byte("<?php\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data", ".git", "config"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "outside-link")); err != nil {
		t.Fatal(err)
	}
	dir := database.PrepareDir{
		Base: database.ResourceBaseCode, Path: "app", Mode: "0755", Recursive: true,
		DirMode: "0750", FileMode: "0640",
	}
	if _, err := guard.PrepareDir(project, ".", dir); err != nil {
		t.Fatal(err)
	}
	assertMode(t, root, 0o750)
	assertMode(t, filepath.Join(root, "data"), 0o750)
	assertMode(t, filepath.Join(root, "index.php"), 0o640)
	assertMode(t, filepath.Join(root, "data", ".git"), 0o755)
	assertMode(t, filepath.Join(root, "data", ".git", "config"), 0o600)
	assertMode(t, outside, 0o640)
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != want {
		t.Fatalf("%s mode = %o, want %o", path, info.Mode().Perm(), want)
	}
}

func TestWriteManagedFileCreatesArbitraryMode(t *testing.T) {
	guard, _, project, _ := testGuard(t)
	content := "server {\n  listen 80;\n}\n"
	file := database.ManagedFile{Base: database.ResourceBaseCode, Path: "docker/config/config.json", Content: content, Mode: "0640"}
	if err := guard.WriteManagedFile(project, ".", file); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(project, "docker", "config", "config.json")
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != content {
		t.Fatalf("unexpected managed file content: %q", data)
	}
	assertMode(t, target, 0o640)
}

func TestWriteManagedFileSupportsAllowedHostPath(t *testing.T) {
	guard, _, _, allowedDir := testGuard(t)
	target := filepath.Join(allowedDir, "config", "app.json")
	file := database.ManagedFile{Base: database.ResourceBaseHost, Path: target, Content: "{}", Mode: "0600"}
	if err := guard.WriteManagedFile("", ".", file); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "{}" {
		t.Fatalf("content = %q", data)
	}
	assertMode(t, target, 0o600)
}

func TestWriteManagedFileRejectsSymlinkTargetAndParent(t *testing.T) {
	guard, _, project, _ := testGuard(t)
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "config.json")
	if err := os.WriteFile(outsideFile, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(project, "config.json")); err != nil {
		t.Fatal(err)
	}
	if err := guard.WriteManagedFile(project, ".", database.ManagedFile{Path: "config.json", Content: "inside"}); err == nil {
		t.Fatal("expected symlink target to be rejected")
	}
	if err := os.Symlink(outside, filepath.Join(project, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := guard.WriteManagedFile(project, ".", database.ManagedFile{Path: "linked/config.json", Content: "inside"}); err == nil {
		t.Fatal("expected symlink parent to be rejected")
	}
}

func TestWriteManagedFileRejectsDirectoryTarget(t *testing.T) {
	guard, _, project, _ := testGuard(t)
	if err := os.Mkdir(filepath.Join(project, "config.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := guard.WriteManagedFile(project, ".", database.ManagedFile{Path: "config.json", Content: "inside"}); err == nil {
		t.Fatal("expected directory target to be rejected")
	}
}

func TestPathGuardClassifyBindSource(t *testing.T) {
	guard, _, project, allowedDir := testGuard(t)
	if err := os.Mkdir(filepath.Join(project, "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	sourceType, source, err := guard.ClassifyBindSource(project, ".", filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	if sourceType != database.ResourceBaseCode || source != "runtime" {
		t.Fatalf("unexpected code classification: %s %s", sourceType, source)
	}
	if err := os.Mkdir(filepath.Join(project, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(project, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(project, "src", "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	sourceType, source, err = guard.ClassifyBindSource(project, "src", filepath.Join(project, "config"))
	if err != nil {
		t.Fatal(err)
	}
	if sourceType != database.ResourceBaseWorkspace || source != "config" {
		t.Fatalf("unexpected workspace classification: %s %s", sourceType, source)
	}
	sourceType, source, err = guard.ClassifyBindSource(project, "src", filepath.Join(project, "src", "app"))
	if err != nil {
		t.Fatal(err)
	}
	if sourceType != database.ResourceBaseCode || source != "app" {
		t.Fatalf("unexpected code classification: %s %s", sourceType, source)
	}
	sourceType, source, err = guard.ClassifyBindSource(project, ".", allowedDir)
	if err != nil {
		t.Fatal(err)
	}
	resolvedAllowed, err := filepath.EvalSymlinks(allowedDir)
	if err != nil {
		t.Fatal(err)
	}
	if sourceType != database.ResourceBaseHost || source != resolvedAllowed {
		t.Fatalf("unexpected host classification: %s %s", sourceType, source)
	}
	if _, _, err := guard.ClassifyBindSource(project, ".", t.TempDir()); err == nil {
		t.Fatal("expected unlisted host path to be rejected")
	}
}

func TestPathGuardRejectsTraversal(t *testing.T) {
	guard, root, project, _ := testGuard(t)
	if _, err := guard.ResolveHostPath(filepath.Join(root, "..", "outside"), false); err == nil {
		t.Fatal("expected traversal outside root to be rejected")
	}
	dir := database.PrepareDir{Base: database.ResourceBaseWorkspace, Path: "../runtime"}
	if err := guard.ValidatePrepareDir(project, ".", dir); err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("expected prepare dir escape error, got %v", err)
	}
}

func TestResolveBuildContextUsesCodeDirectory(t *testing.T) {
	guard, _, project, _ := testGuard(t)
	code := filepath.Join(project, "src")
	if err := os.MkdirAll(code, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(code, "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	contextPath, dockerfilePath, err := guard.ResolveBuildContext(project, "src", ".", "Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	resolvedCode, err := filepath.EvalSymlinks(code)
	if err != nil {
		t.Fatal(err)
	}
	if contextPath != resolvedCode {
		t.Fatalf("context path = %q, want %q", contextPath, resolvedCode)
	}
	if dockerfilePath != filepath.Join(resolvedCode, "Dockerfile") {
		t.Fatalf("dockerfile path = %q", dockerfilePath)
	}
}

func TestResolveBuildContextRejectsDockerfileSymlink(t *testing.T) {
	guard, _, project, _ := testGuard(t)
	outside := filepath.Join(t.TempDir(), "Dockerfile")
	if err := os.WriteFile(outside, []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(project, "Dockerfile")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := guard.ResolveBuildContext(project, ".", ".", "Dockerfile"); err == nil {
		t.Fatal("expected Dockerfile symlink to be rejected")
	}
}
