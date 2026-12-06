package git

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

func TestSafeDirectoryRunsInRepository(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	if output, err := exec.Command(gitBin, "init", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, output)
	}
	client := &Client{bin: gitBin, timeout: 10 * time.Second}
	ok, detail := client.SafeDirectory(context.Background(), dir)
	if !ok {
		t.Fatalf("SafeDirectory failed: %s", detail)
	}
}

func TestValidateRemoteURL(t *testing.T) {
	valid := []string{
		"https://gitlab.example.com/group/repo.git",
		"ssh://git@gitlab.example.com/group/repo.git",
		"git@gitlab.example.com:group/repo.git",
		"git://gitlab.example.com/group/repo.git",
	}
	for _, value := range valid {
		if err := ValidateRemoteURL(value); err != nil {
			t.Fatalf("valid URL %q rejected: %v", value, err)
		}
	}
	invalid := []string{
		"",
		"-uhttps://example.com/repo",
		"file:///tmp/repo",
		"ext::sh -c whoami",
		"https://userinfo@example.com/repo.git",
		"http://example.com/repo.git",
		"https://example.com/repo\n.git",
	}
	for _, value := range invalid {
		if err := ValidateRemoteURL(value); err == nil {
			t.Fatalf("invalid URL %q accepted", value)
		}
	}
}

func TestSameRepository(t *testing.T) {
	equivalent := [][2]string{
		{"git@gitlab.example.com:group/repo.git", "https://gitlab.example.com/group/repo.git"},
		{"ssh://git@gitlab.example.com/group/repo.git", "git@gitlab.example.com:group/repo"},
		{"https://gitlab.example.com/group/repo.git/", "https://gitlab.example.com/group/repo"},
	}
	for _, pair := range equivalent {
		if !SameRepository(pair[0], pair[1]) {
			t.Fatalf("expected %q and %q to identify the same repository", pair[0], pair[1])
		}
	}
	different := [][2]string{
		{"git@gitlab.example.com:group/repo.git", "https://gitlab.example.com/group/other.git"},
		{"git@gitlab.example.com:group/repo.git", "https://gitlab.other.com/group/repo.git"},
	}
	for _, pair := range different {
		if SameRepository(pair[0], pair[1]) {
			t.Fatalf("expected %q and %q to be different repositories", pair[0], pair[1])
		}
	}
}
