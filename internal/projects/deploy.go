package projects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"docker-ops-tool/internal/database"
	"docker-ops-tool/internal/docker"
	"docker-ops-tool/internal/git"
)

// PrepareDeploy validates a deployment request, creates a queued job and
// reserves the project/path locks until the caller releases them.
func (s *Service) PrepareDeploy(ctx context.Context, id uint64, request DeployRequest, userID uint64, username, ip string, isAdmin bool) (*database.Job, DeploySnapshot, func(), error) {
	project, err := s.store.GetProjectByID(ctx, id)
	if err != nil {
		return nil, DeploySnapshot{}, nil, err
	}
	if request.Version != 0 && request.Version != project.Version {
		return nil, DeploySnapshot{}, nil, database.ErrVersionConflict
	}
	if project.Mode != database.ModeManaged {
		return nil, DeploySnapshot{}, nil, ErrObserved
	}
	if request.ClaimExisting && !isAdmin {
		return nil, DeploySnapshot{}, nil, errors.New("只有管理员可以接管已有容器")
	}
	busy, _, err := s.Busy(ctx, id)
	if err != nil {
		return nil, DeploySnapshot{}, nil, err
	}
	if busy {
		return nil, DeploySnapshot{}, nil, ErrBusy
	}
	if !s.locks.TryProject(id) {
		return nil, DeploySnapshot{}, nil, ErrBusy
	}
	lockPath := ""
	if project.WorkspacePath != "" {
		resolvedWorkspace, err := s.paths.ResolveHostPath(project.WorkspacePath, project.GitEnabled)
		if err != nil {
			s.locks.ReleaseProject(id)
			return nil, DeploySnapshot{}, nil, err
		}
		lockPath = resolvedWorkspace
		if !s.locks.TryPath(lockPath) {
			s.locks.ReleaseProject(id)
			return nil, DeploySnapshot{}, nil, ErrBusy
		}
	}
	release := func() {
		if lockPath != "" {
			s.locks.ReleasePath(lockPath)
		}
		s.locks.ReleaseProject(id)
	}

	if err := s.preflightDeploy(ctx, project, request.ClaimExisting, request.ConfirmSpecDrift); err != nil {
		release()
		return nil, DeploySnapshot{}, nil, err
	}
	if err := s.loadManagedFiles(ctx, project); err != nil {
		release()
		return nil, DeploySnapshot{}, nil, err
	}
	snapshot := DeploySnapshot{
		Project:          *project,
		ConfirmReset:     request.ConfirmReset,
		ConfirmSpecDrift: request.ConfirmSpecDrift,
		ClaimExisting:    request.ClaimExisting,
		RequestedBy:      username,
		RequestedIP:      ip,
	}
	input, err := MarshalDeployInput(snapshot, project.SecretEnvKeys)
	if err != nil {
		release()
		return nil, DeploySnapshot{}, nil, fmt.Errorf("生成部署参数失败: %w", err)
	}
	job := &database.Job{
		ProjectID:        &project.ID,
		ProjectName:      project.Name,
		ProjectVersion:   &project.Version,
		OperatorUserID:   &userID,
		OperatorUsername: username,
		Type:             "deploy",
		Status:           database.JobQueued,
		Summary:          "更新部署 " + project.Name,
		Input:            input,
		OperatorIP:       ip,
	}
	if err := s.store.CreateJob(ctx, job); err != nil {
		release()
		return nil, DeploySnapshot{}, nil, err
	}
	return job, snapshot, release, nil
}

func (s *Service) preflightDeploy(ctx context.Context, project *database.Project, claimExisting, confirmSpecDrift bool) error {
	if err := s.validator.Validate(ctx, project); err != nil {
		return err
	}
	diskBase := ""
	if project.WorkspacePath != "" {
		resolvedWorkspace, err := s.paths.ResolveHostPath(project.WorkspacePath, project.GitEnabled)
		if err != nil {
			return err
		}
		if !project.GitEnabled {
			info, err := os.Stat(resolvedWorkspace)
			if err != nil || !info.IsDir() {
				return errors.New("工作区目录不存在（Git 关闭）")
			}
		}
		diskBase = resolvedWorkspace
	} else {
		roots := s.paths.Roots()
		if len(roots) > 0 {
			diskBase = roots[0]
		}
	}
	free, err := DiskAvailable(existingAncestor(diskBase))
	if err != nil {
		return fmt.Errorf("检查磁盘空间失败: %w", err)
	}
	if free < s.cfg.MinFreeDisk {
		return fmt.Errorf("剩余磁盘空间低于 OPS_MIN_FREE_DISK（%d 字节）", s.cfg.MinFreeDisk)
	}
	if err := s.validateDeployTarget(ctx, project, claimExisting, confirmSpecDrift); err != nil {
		return err
	}
	if err := s.checkRuntimePortConflicts(ctx, project); err != nil {
		return err
	}
	if project.ImageMode == database.ImageModeLocal {
		exists, err := s.docker.ImageExists(ctx, project.ImageReference())
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("本地镜像 %s 不存在", project.ImageReference())
		}
	}
	return nil
}

// validateDeployTarget checks the existing container and any unconfirmed spec
// drift before deployment performs Git or host-file side effects.
func (s *Service) validateDeployTarget(ctx context.Context, project *database.Project, claimExisting, confirmSpecDrift bool) error {
	container, err := s.docker.Inspect(ctx, project.ContainerName)
	if errors.Is(err, docker.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	labelID := container.Labels[docker.LabelProjectID]
	projectID := strconv.FormatUint(project.ID, 10)
	if labelID != "" && labelID != projectID {
		return ErrConflict
	}
	if labelID == "" && !claimExisting {
		return ErrConflict
	}
	for _, mount := range container.Mounts {
		if mount.Type == "volume" && !namedVolumeDeclared(project, mount.Name) {
			return fmt.Errorf("容器存在未声明的命名卷 %s（挂载到 %s）；请在挂载中声明命名卷或改用仅接管模式", mount.Name, mount.Destination)
		}
	}
	drift := s.specDrift(ctx, project, container)
	serious := seriousDrift(drift)
	if len(serious) > 0 && !confirmSpecDrift {
		return fmt.Errorf("检测到规格漂移，请勾选“允许覆盖规格漂移”后再部署：%s", strings.Join(serious, "; "))
	}
	return nil
}

// RunDeploy executes a deployment using only the immutable snapshot.
func (s *Service) RunDeploy(ctx context.Context, job *database.Job, snapshot DeploySnapshot, logf func(string, ...any)) (resultJSON []byte, err error) {
	project := snapshot.Project
	logf("开始部署 %s，项目版本 %d", project.Name, project.Version)
	if err := s.validateDeployTarget(ctx, &project, snapshot.ClaimExisting, snapshot.ConfirmSpecDrift); err != nil {
		return nil, err
	}
	var commitBefore, commitAfter string
	if project.GitEnabled {
		commitBefore, commitAfter, err = s.syncGit(ctx, &project, snapshot.ConfirmReset, logf)
		if err != nil {
			return nil, err
		}
	} else if project.WorkspacePath == "" {
		logf("Git 同步已关闭，当前为纯镜像项目，不挂载代码目录")
	} else {
		logf("Git 同步已关闭，使用现有代码目录 %s", filepath.Join(project.WorkspacePath, project.CodePath))
	}
	if err := s.applyProjectResources(&project, logf); err != nil {
		return nil, err
	}
	if err := s.verifyVolumeSources(&project); err != nil {
		return nil, err
	}
	imageID, err := s.ensureImage(ctx, &project, logf)
	if err != nil {
		return nil, err
	}
	logf("镜像准备完成: %s (%s)", project.ImageReference(), imageID)

	old, oldErr := s.docker.Inspect(ctx, project.ContainerName)
	if oldErr != nil && !errors.Is(oldErr, docker.ErrNotFound) {
		return nil, oldErr
	}
	backupName := ""
	oldRunning := false
	if oldErr == nil {
		if labelID := old.Labels[docker.LabelProjectID]; labelID != "" && labelID != strconv.FormatUint(project.ID, 10) {
			return nil, fmt.Errorf("同名容器不属于当前项目: %w", ErrConflict)
		}
		for _, mount := range old.Mounts {
			if mount.Type == "volume" && !namedVolumeDeclared(&project, mount.Name) {
				return nil, fmt.Errorf("容器存在未声明的命名卷 %s（挂载到 %s）；请在挂载中声明命名卷或改用仅接管模式", mount.Name, mount.Destination)
			}
		}
		drift := s.specDrift(ctx, &project, old)
		serious := seriousDrift(drift)
		if len(serious) > 0 && !snapshot.ConfirmSpecDrift {
			return nil, fmt.Errorf("检测到规格漂移，请勾选“允许覆盖规格漂移”后再部署：%s", strings.Join(serious, "; "))
		}
		oldRunning = old.State == "running" || old.State == "restarting" || old.State == "paused"
		logf("停止旧容器 %s", project.ContainerName)
		if err := s.docker.Stop(ctx, project.ContainerName, s.cfg.ContainerStopTimeout); err != nil {
			return nil, fmt.Errorf("停止旧容器失败: %w", err)
		}
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		stopped, checkErr := s.docker.Inspect(checkCtx, project.ContainerName)
		cancel()
		if checkErr != nil || stopped.State == "running" {
			return nil, errors.New("停止后旧容器仍在运行")
		}
		backupName = backupNameFor(project.ContainerName, job.ID)
		if err := s.docker.Rename(ctx, project.ContainerName, backupName); err != nil {
			if oldRunning {
				if startErr := s.docker.Start(context.Background(), project.ContainerName); startErr != nil {
					logf("警告: 旧容器改名失败后重新启动失败: %v", startErr)
				}
			}
			return nil, fmt.Errorf("旧容器改名失败: %w", err)
		}
		logf("旧容器已保留为备份 %s", backupName)
	}

	newCreated := false
	rollback := func(reason error) error {
		rctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if newCreated {
			if removeErr := s.docker.Remove(rctx, project.ContainerName, true); removeErr != nil {
				logf("警告: 清理失败的新容器失败: %v", removeErr)
			}
			newCreated = false
		}
		note := "未保留备份"
		if backupName != "" {
			if renameErr := s.docker.Rename(rctx, backupName, project.ContainerName); renameErr != nil {
				note = "备份恢复失败，需要人工处理: " + renameErr.Error()
			} else {
				note = "已恢复旧容器 " + project.ContainerName
				if oldRunning {
					if startErr := s.docker.Start(rctx, project.ContainerName); startErr != nil {
						note += "，但旧容器启动失败: " + startErr.Error()
					}
				} else {
					note += "，旧容器保持停止状态"
				}
			}
		}
		logf("部署失败: %v；%s", reason, note)
		result := DeployResult{Commit: commitAfter, ImageID: imageID, RolledBack: backupName != "", RollbackNote: note}
		data, marshalErr := marshalResult(result)
		if marshalErr != nil {
			return fmt.Errorf("%w；生成回滚结果失败: %v", reason, marshalErr)
		}
		return &deployError{err: reason, result: data}
	}

	spec, err := s.buildCreateSpec(&project, strconv.FormatUint(job.ID, 10))
	if err != nil {
		return nil, rollback(err)
	}
	if err := s.docker.CreateContainer(ctx, spec); err != nil {
		return nil, rollback(err)
	}
	newCreated = true
	logf("新容器已创建，启动中")
	if err := s.docker.Start(ctx, project.ContainerName); err != nil {
		return nil, rollback(err)
	}
	if err := s.waitStable(ctx, project.ContainerName, 0); err != nil {
		return nil, rollback(err)
	}
	newContainer, inspectErr := s.docker.Inspect(ctx, project.ContainerName)
	if inspectErr != nil {
		return nil, rollback(inspectErr)
	}
	result := DeployResult{Commit: commitAfter, ImageID: imageID, ContainerID: newContainer.ID}
	if backupName != "" {
		if err := s.docker.Remove(ctx, backupName, false); err != nil {
			logf("警告: 备份容器删除失败: %v", err)
		} else {
			logf("备份容器已删除")
		}
	}
	if commitBefore != "" {
		logf("部署完成: %s -> %s", shortCommit(commitBefore), shortCommit(commitAfter))
	} else {
		logf("部署完成")
	}
	data, marshalErr := marshalResult(result)
	if marshalErr != nil {
		return nil, marshalErr
	}
	return data, nil
}

// deployError lets the job runner persist structured rollback information.
type deployError struct {
	err    error
	result []byte
}

func (e *deployError) Error() string { return e.err.Error() }
func (e *deployError) Unwrap() error { return e.err }

func (s *Service) syncGit(ctx context.Context, project *database.Project, confirmReset bool, logf func(string, ...any)) (string, string, error) {
	paths, err := s.paths.ResolveProjectPaths(project.WorkspacePath, project.CodePath, true, true)
	if err != nil {
		return "", "", err
	}
	hostPath := paths.Code
	if err := os.MkdirAll(paths.Workspace, 0o775); err != nil {
		return "", "", err
	}
	info, statErr := os.Stat(hostPath)
	clone := false
	if os.IsNotExist(statErr) {
		clone = true
	} else if statErr != nil {
		return "", "", statErr
	} else if !info.IsDir() {
		return "", "", errors.New("代码目录不是目录")
	} else {
		entries, readErr := os.ReadDir(hostPath)
		if readErr != nil {
			return "", "", readErr
		}
		if len(entries) == 0 {
			clone = true
		} else if !s.git.IsRepository(ctx, hostPath) {
			return "", "", errors.New("代码目录已存在但不是 Git 仓库")
		}
	}
	if clone {
		logf("Git clone %s (%s)", project.GitURL, project.GitBranch)
		if err := os.MkdirAll(filepath.Dir(hostPath), 0o775); err != nil {
			return "", "", err
		}
		if err := s.git.Clone(ctx, project.GitURL, project.GitBranch, hostPath); err != nil {
			return "", "", err
		}
		if project.GitRemote != "origin" {
			if err := s.git.RenameRemote(ctx, hostPath, "origin", project.GitRemote); err != nil {
				return "", "", err
			}
		}
	} else {
		remoteURL, err := s.git.RemoteURL(ctx, hostPath, project.GitRemote)
		if err != nil {
			return "", "", err
		}
		if !git.SameRepository(remoteURL, project.GitURL) {
			return "", "", fmt.Errorf("Git remote %s 的 URL %q 与项目 Git URL 不一致", project.GitRemote, remoteURL)
		}
	}
	headBefore, err := s.git.Head(ctx, hostPath)
	if err != nil {
		return "", "", fmt.Errorf("读取当前提交失败: %w", err)
	}
	changed, err := s.git.ChangedFiles(ctx, hostPath)
	if err != nil {
		return "", "", err
	}
	if len(changed) > 0 {
		managedOnly := s.onlyManagedFileChanges(project, changed)
		if !confirmReset && !managedOnly {
			return "", "", errors.New("工作区存在已跟踪改动，请勾选“允许丢弃本地修改”后再部署")
		}
		if managedOnly {
			logf("仅托管文件存在已跟踪改动，部署会覆盖这些文件")
		}
	}
	if status, statusErr := s.git.StatusPorcelain(ctx, hostPath); statusErr != nil {
		return "", "", fmt.Errorf("读取 Git 状态失败: %w", statusErr)
	} else if status != "" {
		logf("工作区存在未跟踪文件，未自动删除:\n%s", status)
	}
	logf("Git fetch %s", project.GitRemote)
	if err := s.git.Fetch(ctx, hostPath); err != nil {
		return "", "", err
	}
	ref := project.GitRemote + "/" + project.GitBranch
	logf("Git reset --hard %s", ref)
	if err := s.git.ResetHard(ctx, hostPath, ref); err != nil {
		return "", "", err
	}
	if project.GitSubmodules {
		logf("更新 Git submodules")
		if err := s.git.SubmoduleUpdate(ctx, hostPath); err != nil {
			return "", "", err
		}
	}
	headAfter, err := s.git.Head(ctx, hostPath)
	if err != nil {
		return "", "", err
	}
	return headBefore, headAfter, nil
}

func (s *Service) onlyManagedFileChanges(project *database.Project, changed []string) bool {
	if len(project.ManagedFiles) == 0 {
		return false
	}
	managed := make(map[string]bool, len(project.ManagedFiles))
	for _, file := range project.ManagedFiles {
		switch normalizeResourceBase(file.Base) {
		case database.ResourceBaseCode:
			managed[filepath.ToSlash(filepath.Clean(file.Path))] = true
		case database.ResourceBaseWorkspace:
			codePath := filepath.Clean(firstNonEmpty(project.CodePath, "."))
			workspacePath := filepath.Clean(file.Path)
			if codePath == "." {
				managed[filepath.ToSlash(workspacePath)] = true
				continue
			}
			if relative, err := filepath.Rel(codePath, workspacePath); err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				managed[filepath.ToSlash(relative)] = true
			}
		}
	}
	if len(managed) == 0 {
		return false
	}
	for _, value := range changed {
		if !managed[filepath.ToSlash(filepath.Clean(value))] {
			return false
		}
	}
	return true
}

func (s *Service) ensureImage(ctx context.Context, project *database.Project, logf func(string, ...any)) (string, error) {
	image := project.ImageReference()
	switch project.ImageMode {
	case database.ImageModePull:
		logf("拉取镜像 %s", image)
		if _, err := s.docker.Pull(ctx, image); err != nil {
			return "", err
		}
	case database.ImageModeBuild:
		contextPath, dockerfile, err := s.paths.ResolveBuildContext(project.WorkspacePath, project.CodePath, project.BuildContext, project.Dockerfile)
		if err != nil {
			return "", err
		}
		logf("构建镜像 %s，上下文 %s", image, project.BuildContext)
		if _, err := s.docker.Build(ctx, contextPath, dockerfile, image); err != nil {
			return "", err
		}
	case database.ImageModeLocal:
		exists, err := s.docker.ImageExists(ctx, image)
		if err != nil {
			return "", err
		}
		if !exists {
			return "", fmt.Errorf("本地镜像 %s 不存在", image)
		}
	}
	return s.docker.ImageID(ctx, image)
}

func seriousDrift(drift []string) []string {
	var result []string
	for _, item := range drift {
		if strings.HasPrefix(item, "image drift") || item == "pending deploy" {
			continue
		}
		result = append(result, item)
	}
	return result
}

func backupNameFor(name string, jobID uint64) string {
	suffix := "-bak-" + strconv.FormatUint(jobID, 10)
	max := 128 - len(suffix)
	if max < 1 {
		max = 1
	}
	if len(name) > max {
		name = name[:max]
	}
	return name + suffix
}

func existingAncestor(path string) string {
	current := path
	for {
		if _, err := os.Stat(current); err == nil {
			return current
		}
		parent := filepath.Dir(current)
		if parent == current {
			return current
		}
		current = parent
	}
}

func shortCommit(value string) string {
	if len(value) > 12 {
		return value[:12]
	}
	return value
}

func marshalResult(result DeployResult) ([]byte, error) {
	return json.Marshal(result)
}

// DeployErrorResult extracts the structured rollback result from a deploy
// error so the job runner can persist it.
func DeployErrorResult(err error) ([]byte, bool) {
	var deployErr *deployError
	if errors.As(err, &deployErr) {
		return deployErr.result, true
	}
	return nil, false
}
