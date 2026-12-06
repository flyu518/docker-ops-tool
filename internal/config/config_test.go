package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseEnvValue(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"plain", "plain"},
		{"value # comment", "value"},
		{`'pa ss#word'`, "pa ss#word"},
		{`"line\nnext"`, "line\nnext"},
		{`''`, ""},
	}
	for _, test := range tests {
		got, err := parseEnvValue(test.input)
		if err != nil {
			t.Fatalf("parseEnvValue(%q): %v", test.input, err)
		}
		if got != test.want {
			t.Fatalf("parseEnvValue(%q) = %q, want %q", test.input, got, test.want)
		}
	}
}

func TestParseBytes(t *testing.T) {
	tests := map[string]uint64{
		"512": 512,
		"1KB": 1024,
		"5MB": 5 << 20,
		"2GB": 2 << 30,
		"1TB": 1 << 40,
	}
	for input, want := range tests {
		got, err := ParseBytes(input)
		if err != nil {
			t.Fatalf("ParseBytes(%q): %v", input, err)
		}
		if got != want {
			t.Fatalf("ParseBytes(%q) = %d, want %d", input, got, want)
		}
	}
}

func TestLoadEnvironmentOverridesFile(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	content := strings.Join([]string{
		"OPS_ADDR=127.0.0.1:9000",
		"OPS_PROJECTS_ROOTS=/tmp/a,/tmp/b",
		"OPS_DB_DSN=user:pass@tcp(127.0.0.1:3306)/db",
		"OPS_SESSION_SECRET=" + strings.Repeat("s", 32),
		"OPS_LOG_DIR=/tmp/log",
		"OPS_INSTANCE_LOCK=/tmp/lock",
		"OPS_DOCKER_BIN=/usr/bin/docker",
		"OPS_GIT_BIN=/usr/bin/git",
		"OPS_SESSION_TTL=2h",
		"OPS_OPERATOR_CAN_DEPLOY=false",
	}, "\n")
	if err := os.WriteFile(envFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPS_ADDR", "127.0.0.1:9100")
	cfg, err := Load(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "127.0.0.1:9100" {
		t.Fatalf("Addr = %q", cfg.Addr)
	}
	if cfg.SessionTTL != 2*time.Hour {
		t.Fatalf("SessionTTL = %v", cfg.SessionTTL)
	}
	if cfg.OperatorCanDeploy {
		t.Fatal("expected operator deploy to be disabled")
	}
	if len(cfg.ProjectsRoots) != 2 || cfg.ProjectsRoots[1] != "/tmp/b" {
		t.Fatalf("ProjectsRoots = %#v", cfg.ProjectsRoots)
	}
}

func TestLoadRejectsShortSecret(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	content := "OPS_PROJECTS_ROOTS=/tmp\nOPS_DB_DSN=x\nOPS_SESSION_SECRET=short\nOPS_LOG_DIR=/tmp/log\nOPS_INSTANCE_LOCK=/tmp/lock\nOPS_DOCKER_BIN=docker\nOPS_GIT_BIN=git\n"
	if err := os.WriteFile(envFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(envFile); err == nil {
		t.Fatal("expected short secret to be rejected")
	}
}
