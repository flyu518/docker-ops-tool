package projects

import (
	"context"
	"os/exec"
	"time"

	"docker-ops-tool/internal/docker"
)

// DockerAPI is the subset used by the project service and deployment runner.
type DockerAPI interface {
	ListContainers(ctx context.Context, all bool) ([]docker.Container, error)
	Inspect(ctx context.Context, name string) (*docker.Container, error)
	Start(ctx context.Context, name string) error
	Stop(ctx context.Context, name string, timeout time.Duration) error
	Restart(ctx context.Context, name string, timeout time.Duration) error
	CreateContainer(ctx context.Context, spec docker.CreateSpec) error
	Rename(ctx context.Context, oldName, newName string) error
	Remove(ctx context.Context, name string, force bool) error
	Pull(ctx context.Context, image string) (string, error)
	Build(ctx context.Context, contextDir, dockerfile, tag string) (string, error)
	ImageExists(ctx context.Context, image string) (bool, error)
	ImageID(ctx context.Context, image string) (string, error)
	Logs(ctx context.Context, name string, tail int, timestamps bool) (string, error)
	Stats(ctx context.Context) (map[string]docker.Stats, error)
	DetectShell(ctx context.Context, name string) (string, error)
	ExecCommand(ctx context.Context, name, shell, user string) *exec.Cmd
}

// GitAPI is the subset used by deployment.
type GitAPI interface {
	Clone(ctx context.Context, url, branch, dir string) error
	RemoteURL(ctx context.Context, dir, remote string) (string, error)
	RenameRemote(ctx context.Context, dir, oldName, newName string) error
	CheckDirty(ctx context.Context, dir string) (bool, error)
	ChangedFiles(ctx context.Context, dir string) ([]string, error)
	StatusPorcelain(ctx context.Context, dir string) (string, error)
	Fetch(ctx context.Context, dir string) error
	ResetHard(ctx context.Context, dir, ref string) error
	SubmoduleUpdate(ctx context.Context, dir string) error
	Head(ctx context.Context, dir string) (string, error)
	LSRemote(ctx context.Context, dir, remote string) error
	IsRepository(ctx context.Context, dir string) bool
}
