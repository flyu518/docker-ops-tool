package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"docker-ops-tool/internal/config"
)

// Client wraps the configured git binary with non-interactive credentials.
type Client struct {
	bin        string
	sshKey     string
	knownHosts string
	timeout    time.Duration
}

// NewClient creates a Git client.
func NewClient(cfg *config.Config) *Client {
	return &Client{bin: cfg.GitBin, sshKey: cfg.GitSSHKey, knownHosts: cfg.GitSSHKnownHosts, timeout: cfg.GitTimeout}
}

func (c *Client) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	out, code, err := c.runStatus(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("git %s exited with %d: %s", args[0], code, truncate(string(out), 1200))
	}
	return out, nil
}

func (c *Client) runStatus(ctx context.Context, dir string, args ...string) ([]byte, int, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if dir != "" {
		args = append([]string{"-c", "safe.directory=" + dir}, args...)
	}
	cmd := exec.CommandContext(cmdCtx, c.bin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	if c.sshKey != "" || c.knownHosts != "" {
		parts := []string{"ssh", "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes"}
		if c.sshKey != "" {
			parts = append(parts, "-i", c.sshKey)
		}
		if c.knownHosts != "" {
			parts = append(parts, "-o", "UserKnownHostsFile="+c.knownHosts, "-o", "StrictHostKeyChecking=yes")
		}
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND="+strings.Join(parts, " "))
	}
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	err := cmd.Run()
	if err == nil {
		return output.Bytes(), 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return output.Bytes(), exitErr.ExitCode(), nil
	}
	if cmdCtx.Err() != nil {
		return output.Bytes(), -1, cmdCtx.Err()
	}
	return output.Bytes(), -1, err
}

// Clone clones a repository into dir.
func (c *Client) Clone(ctx context.Context, url, branch, dir string) error {
	_, err := c.run(ctx, "", "clone", "--branch", branch, "--", url, dir)
	return err
}

// RemoteURL returns the URL configured for a remote.
func (c *Client) RemoteURL(ctx context.Context, dir, remote string) (string, error) {
	out, err := c.run(ctx, dir, "remote", "get-url", remote)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// RenameRemote renames a Git remote.
func (c *Client) RenameRemote(ctx context.Context, dir, oldName, newName string) error {
	_, err := c.run(ctx, dir, "remote", "rename", oldName, newName)
	return err
}

// CheckDirty reports tracked file modifications (staged or unstaged).
func (c *Client) CheckDirty(ctx context.Context, dir string) (bool, error) {
	_, code, err := c.runStatus(ctx, dir, "diff", "--quiet")
	if err != nil {
		return false, err
	}
	if code != 0 {
		return true, nil
	}
	_, code, err = c.runStatus(ctx, dir, "diff", "--cached", "--quiet")
	if err != nil {
		return false, err
	}
	return code != 0, nil
}

// ChangedFiles returns tracked file changes relative to dir. It uses NUL
// delimiters so paths containing spaces or non-ASCII characters stay intact.
func (c *Client) ChangedFiles(ctx context.Context, dir string) ([]string, error) {
	seen := map[string]bool{}
	var result []string
	for _, args := range [][]string{
		{"diff", "--name-only", "-z"},
		{"diff", "--cached", "--name-only", "-z"},
	} {
		out, code, err := c.runStatus(ctx, dir, args...)
		if err != nil {
			return nil, err
		}
		if code != 0 {
			return nil, fmt.Errorf("git %s exited with %d: %s", args[0], code, truncate(string(out), 1200))
		}
		for _, item := range strings.Split(string(out), "\x00") {
			item = strings.TrimSpace(item)
			if item == "" || seen[item] {
				continue
			}
			seen[item] = true
			result = append(result, item)
		}
	}
	return result, nil
}

// StatusPorcelain returns the short working tree status.
func (c *Client) StatusPorcelain(ctx context.Context, dir string) (string, error) {
	out, err := c.run(ctx, dir, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Fetch fetches all remotes and prunes deleted branches.
func (c *Client) Fetch(ctx context.Context, dir string) error {
	_, err := c.run(ctx, dir, "fetch", "--all", "--prune")
	return err
}

// ResetHard resets the working tree and index to a reference.
func (c *Client) ResetHard(ctx context.Context, dir, ref string) error {
	_, err := c.run(ctx, dir, "reset", "--hard", ref)
	return err
}

// SubmoduleUpdate initializes recursive submodules.
func (c *Client) SubmoduleUpdate(ctx context.Context, dir string) error {
	if _, err := c.run(ctx, dir, "submodule", "sync", "--recursive"); err != nil {
		return err
	}
	_, err := c.run(ctx, dir, "submodule", "update", "--init", "--recursive")
	return err
}

// Head returns the current commit hash.
func (c *Client) Head(ctx context.Context, dir string) (string, error) {
	out, err := c.run(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// LSRemote verifies that the remote can be contacted.
func (c *Client) LSRemote(ctx context.Context, dir, remote string) error {
	_, err := c.run(ctx, dir, "ls-remote", "--heads", remote)
	return err
}

// IsRepository reports whether dir contains a Git work tree.
func (c *Client) IsRepository(ctx context.Context, dir string) bool {
	_, code, err := c.runStatus(ctx, dir, "rev-parse", "--is-inside-work-tree")
	return err == nil && code == 0
}

// SafeDirectory returns a best-effort `safe.directory` status string.
func (c *Client) SafeDirectory(ctx context.Context, dir string) (bool, string) {
	out, code, err := c.runStatus(ctx, dir, "status", "--porcelain")
	if err != nil {
		return false, err.Error()
	}
	if code != 0 {
		return false, strings.TrimSpace(string(out))
	}
	return true, ""
}

// ValidateRemoteURL rejects dangerous transport and option injection.
func ValidateRemoteURL(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return errors.New("git URL is required")
	}
	if strings.HasPrefix(value, "-") {
		return errors.New("git URL must not start with '-'")
	}
	lower := strings.ToLower(value)
	if strings.HasPrefix(lower, "ext::") || strings.HasPrefix(lower, "file://") {
		return errors.New("git URL transport is not allowed")
	}
	if strings.ContainsAny(value, "\x00\n\r") {
		return errors.New("git URL contains control characters")
	}
	if strings.Contains(value, "://") {
		scheme := strings.ToLower(strings.SplitN(value, "://", 2)[0])
		if scheme != "https" && scheme != "ssh" && scheme != "git" {
			return fmt.Errorf("git URL scheme %q is not allowed", scheme)
		}
		if strings.Contains(value, "@") {
			// Credentials must come from a helper or key, not the URL.
			authority := strings.SplitN(strings.SplitN(value, "://", 2)[1], "/", 2)[0]
			if strings.Contains(authority, "@") && scheme == "https" {
				return errors.New("git URL must not embed HTTPS credentials")
			}
		}
		return nil
	}
	// scp-like user@host:path
	at := strings.Index(value, "@")
	colon := strings.Index(value, ":")
	if at > 0 && colon > at {
		return nil
	}
	return errors.New("git URL must be https://, ssh://, git:// or user@host:path")
}

// SameRepository reports whether two remote URLs identify the same host and
// repository path. It accepts both scp-style SSH and URL forms so an existing
// HTTPS remote is not rejected just because the project stores an SSH URL.
func SameRepository(left, right string) bool {
	leftIdentity, leftOK := repositoryIdentity(left)
	rightIdentity, rightOK := repositoryIdentity(right)
	return leftOK && rightOK && leftIdentity == rightIdentity
}

func repositoryIdentity(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}
	var host, repositoryPath string
	if strings.Contains(value, "://") {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Hostname() == "" {
			return "", false
		}
		host = parsed.Hostname()
		repositoryPath = parsed.Path
	} else {
		at := strings.Index(value, "@")
		if at < 0 {
			return "", false
		}
		rest := value[at+1:]
		colon := strings.Index(rest, ":")
		if colon <= 0 {
			return "", false
		}
		host = rest[:colon]
		repositoryPath = rest[colon+1:]
	}
	host = strings.ToLower(strings.TrimSpace(host))
	repositoryPath = strings.TrimPrefix(strings.TrimSpace(repositoryPath), "/")
	repositoryPath = strings.TrimSuffix(repositoryPath, "/")
	repositoryPath = strings.TrimSuffix(repositoryPath, ".git")
	if host == "" || repositoryPath == "" {
		return "", false
	}
	return host + "/" + repositoryPath, true
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "..."
}
