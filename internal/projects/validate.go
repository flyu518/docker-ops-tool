package projects

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"docker-ops-tool/internal/config"
	"docker-ops-tool/internal/database"
	"docker-ops-tool/internal/git"
)

var (
	containerNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	envNamePattern       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	projectEnvPattern    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
	gitRemotePattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	imageTagPattern      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
)

// Validator applies all project-level input checks.
type Validator struct {
	cfg    *config.Config
	paths  *PathGuard
	store  *database.Store
	docker DockerAPI
}

// NewValidator creates a project validator.
func NewValidator(cfg *config.Config, paths *PathGuard, store *database.Store, dockerAPI DockerAPI) *Validator {
	return &Validator{cfg: cfg, paths: paths, store: store, docker: dockerAPI}
}

// Normalize fills defaults and trims project fields.
func Normalize(project *database.Project) {
	project.Name = strings.TrimSpace(project.Name)
	project.ContainerName = strings.TrimSpace(project.ContainerName)
	project.Env = strings.TrimSpace(project.Env)
	project.Mode = strings.TrimSpace(project.Mode)
	project.Runtime = strings.TrimSpace(project.Runtime)
	project.ImageMode = strings.TrimSpace(project.ImageMode)
	project.ImageRepo = strings.TrimSpace(project.ImageRepo)
	project.ImageTag = strings.TrimSpace(project.ImageTag)
	project.BuildContext = strings.TrimSpace(project.BuildContext)
	project.Dockerfile = strings.TrimSpace(project.Dockerfile)
	project.GitURL = strings.TrimSpace(project.GitURL)
	project.GitRemote = strings.TrimSpace(project.GitRemote)
	project.GitBranch = strings.TrimSpace(project.GitBranch)
	project.WorkspacePath = strings.TrimSpace(project.WorkspacePath)
	project.CodePath = strings.TrimSpace(project.CodePath)
	project.WorkingDir = strings.TrimSpace(project.WorkingDir)
	project.RestartPolicy = strings.TrimSpace(project.RestartPolicy)
	project.Notes = strings.TrimSpace(project.Notes)
	if project.Env == "" {
		project.Env = "dev"
	}
	if project.Mode == "" {
		project.Mode = database.ModeManaged
	}
	if project.Runtime == "" {
		project.Runtime = "custom"
	}
	if project.ImageMode == "" {
		project.ImageMode = database.ImageModePull
	}
	if project.GitRemote == "" {
		project.GitRemote = "origin"
	}
	if project.GitBranch == "" {
		project.GitBranch = "dev"
	}
	if project.CodePath == "" {
		project.CodePath = "."
	}
	if project.RestartPolicy == "" {
		project.RestartPolicy = "always"
	}
	if project.Ports == nil {
		project.Ports = []database.Port{}
	}
	if project.EnvVars == nil {
		project.EnvVars = map[string]string{}
	}
	if project.SecretEnvKeys == nil {
		project.SecretEnvKeys = []string{}
	}
	if project.Volumes == nil {
		project.Volumes = []database.Volume{}
	}
	if project.PrepareDirs == nil {
		project.PrepareDirs = []database.PrepareDir{}
	}
	if project.ManagedFiles == nil {
		project.ManagedFiles = []database.ManagedFile{}
	}
	for index := range project.Volumes {
		volume := &project.Volumes[index]
		volume.SourceType = normalizeVolumeSource(volume.SourceType)
		volume.Source = strings.TrimSpace(volume.Source)
		volume.Target = strings.TrimSpace(volume.Target)
	}
	for index := range project.PrepareDirs {
		dir := &project.PrepareDirs[index]
		dir.Base = normalizeResourceBase(dir.Base)
		dir.Path = strings.TrimSpace(dir.Path)
		dir.Mode = strings.TrimSpace(dir.Mode)
		if dir.Mode == "" {
			dir.Mode = defaultPrepareDirMode
		}
		dir.DirMode = strings.TrimSpace(dir.DirMode)
		dir.FileMode = strings.TrimSpace(dir.FileMode)
		if dir.Recursive {
			if dir.DirMode == "" {
				dir.DirMode = dir.Mode
			}
			if dir.FileMode == "" {
				dir.FileMode = defaultRecursiveFile
			}
		}
	}
	for index := range project.ManagedFiles {
		file := &project.ManagedFiles[index]
		file.Base = normalizeResourceBase(file.Base)
		file.Path = strings.TrimSpace(file.Path)
		file.Mode = strings.TrimSpace(file.Mode)
		if file.Mode == "" {
			file.Mode = defaultManagedFileMode
		}
	}
}

func normalizeVolumeSource(value string) string {
	switch strings.TrimSpace(value) {
	case "", database.ResourceBaseWorkspace:
		return database.VolumeSourceWorkspace
	case database.ResourceBaseCode:
		return database.VolumeSourceCode
	case database.ResourceBaseHost:
		return database.VolumeSourceHost
	case database.VolumeSourceVolume:
		return database.VolumeSourceVolume
	default:
		return strings.TrimSpace(value)
	}
}

// Validate checks a project and performs cross-project uniqueness checks.
func (v *Validator) Validate(ctx context.Context, project *database.Project) error {
	Normalize(project)
	if project.Name == "" || len(project.Name) > 100 {
		return errors.New("项目名称必须为 1-100 个字符")
	}
	if !containerNamePattern.MatchString(project.ContainerName) {
		return errors.New("容器名格式无效")
	}
	if project.ContainerName[0] == '-' {
		return errors.New("容器名不能以 - 开头")
	}
	if !projectEnvPattern.MatchString(project.Env) {
		return errors.New("环境标识只能包含字母、数字、点、下划线或横线")
	}
	if project.Mode != database.ModeManaged && project.Mode != database.ModeObserved {
		return errors.New("模式必须是 managed 或 observed")
	}
	if !validRuntime(project.Runtime) {
		return errors.New("runtime 无效")
	}
	if project.ImageMode != database.ImageModePull && project.ImageMode != database.ImageModeBuild && project.ImageMode != database.ImageModeLocal {
		return errors.New("镜像来源必须是 pull、build 或 local")
	}
	if project.Notes != "" && len([]rune(project.Notes)) > 1000 {
		return errors.New("备注不能超过 1000 个字符")
	}
	if project.GitRemote != "" && !gitRemotePattern.MatchString(project.GitRemote) {
		return errors.New("远程名 gitRemote 无效")
	}
	if strings.HasPrefix(project.GitBranch, "-") || strings.ContainsAny(project.GitBranch, " \t\r\n") || len(project.GitBranch) > 128 {
		return errors.New("分支名无效")
	}
	if project.WorkingDir != "" {
		if !filepath.IsAbs(project.WorkingDir) || strings.Contains(project.WorkingDir, "..") || strings.ContainsAny(project.WorkingDir, "\x00\n\r") {
			return errors.New("容器工作目录必须是绝对路径")
		}
	}
	if !validRestartPolicy(project.RestartPolicy) {
		return errors.New("重启策略无效")
	}
	if err := v.validateProjectPaths(project); err != nil {
		return err
	}
	if err := v.validateImage(ctx, project); err != nil {
		return err
	}
	if err := v.validateGit(ctx, project); err != nil {
		return err
	}
	if err := v.validatePorts(project); err != nil {
		return err
	}
	if err := v.validateEnv(project); err != nil {
		return err
	}
	if err := v.validateVolumes(project); err != nil {
		return err
	}
	if err := v.validatePrepareDirs(project); err != nil {
		return err
	}
	if err := v.validateManagedFiles(project); err != nil {
		return err
	}
	return v.validateCrossProject(ctx, project)
}

func validRuntime(value string) bool {
	switch value {
	case "yii2", "php", "python", "custom":
		return true
	default:
		return false
	}
}

func validRestartPolicy(value string) bool {
	if value == "no" || value == "always" || value == "unless-stopped" || value == "on-failure" {
		return true
	}
	if strings.HasPrefix(value, "on-failure:") {
		number := strings.TrimPrefix(value, "on-failure:")
		parsed, err := strconv.Atoi(number)
		return err == nil && parsed > 0
	}
	return false
}

func (v *Validator) validateProjectPaths(project *database.Project) error {
	if project.WorkspacePath == "" {
		if project.CodePath != "." {
			return errors.New("未填写工作区目录时，代码子目录不能单独设置")
		}
		if project.GitEnabled {
			return errors.New("启用 Git 时必须填写工作区目录")
		}
		if project.ImageMode == database.ImageModeBuild {
			return errors.New("build 模式必须有工作区和代码目录")
		}
		if usesWorkspaceResources(project) {
			return errors.New("存在工作区/代码目录资源时必须填写工作区目录")
		}
		return nil
	}
	allowMissing := project.Mode == database.ModeManaged && project.GitEnabled
	if _, err := v.paths.ResolveHostPath(project.WorkspacePath, allowMissing); err != nil {
		return fmt.Errorf("工作区目录: %w", err)
	}
	if _, err := v.paths.ResolveProjectPaths(project.WorkspacePath, project.CodePath, true, true); err != nil {
		return err
	}
	return nil
}

func usesWorkspaceResources(project *database.Project) bool {
	if project.GitEnabled {
		return true
	}
	for _, volume := range project.Volumes {
		if volume.SourceType == database.VolumeSourceWorkspace || volume.SourceType == database.VolumeSourceCode {
			return true
		}
	}
	for _, dir := range project.PrepareDirs {
		if dir.Base == database.ResourceBaseWorkspace || dir.Base == database.ResourceBaseCode {
			return true
		}
	}
	for _, file := range project.ManagedFiles {
		if file.Base == database.ResourceBaseWorkspace || file.Base == database.ResourceBaseCode {
			return true
		}
	}
	return false
}

func (v *Validator) validateImage(ctx context.Context, project *database.Project) error {
	if project.Mode == database.ModeObserved && project.ImageRepo == "" {
		return nil
	}
	if strings.HasPrefix(project.ImageRepo, "-") || strings.ContainsAny(project.ImageRepo, " \t\r\n\x00") {
		return errors.New("镜像名称无效")
	}
	if project.ImageRepo == "" {
		if project.Mode == database.ModeManaged {
			return errors.New("managed 项目必须填写镜像名称")
		}
		return nil
	}
	switch project.ImageMode {
	case database.ImageModePull:
		if project.ImageTag == "" && !database.ImageRepoContainsTag(project.ImageRepo) {
			return errors.New("pull 模式必须填写镜像 tag")
		}
	case database.ImageModeBuild:
		if (project.ImageTag == "" && !database.ImageRepoContainsTag(project.ImageRepo)) || strings.TrimSpace(project.BuildContext) == "" {
			return errors.New("build 模式必须填写镜像 tag（或镜像名自带 tag）和构建上下文")
		}
	case database.ImageModeLocal:
	}
	if project.ImageTag != "" && !imageTagPattern.MatchString(project.ImageTag) {
		return errors.New("镜像 tag 无效")
	}
	if project.ImageMode != database.ImageModeBuild {
		return nil
	}
	if project.GitEnabled {
		paths, err := v.paths.ResolveProjectPaths(project.WorkspacePath, project.CodePath, true, true)
		if err != nil {
			return err
		}
		if info, statErr := os.Stat(paths.Code); statErr != nil || !info.IsDir() {
			return nil
		}
	}
	if _, _, err := v.paths.ResolveBuildContext(project.WorkspacePath, project.CodePath, project.BuildContext, project.Dockerfile); err != nil {
		return err
	}
	return nil
}

func (v *Validator) validateGit(ctx context.Context, project *database.Project) error {
	if !project.GitEnabled {
		return nil
	}
	if project.WorkspacePath == "" {
		return errors.New("启用 Git 时必须填写工作区目录")
	}
	if err := git.ValidateRemoteURL(project.GitURL); err != nil {
		return err
	}
	if project.GitRemote == "" {
		return errors.New("启用 Git 时必须填写 remote")
	}
	return nil
}

func (v *Validator) validatePorts(project *database.Project) error {
	targets := map[string]bool{}
	for _, port := range project.Ports {
		if port.Host < 1 || port.Host > 65535 || port.Container < 1 || port.Container > 65535 {
			return errors.New("端口必须在 1-65535 之间")
		}
		if port.Protocol != "tcp" && port.Protocol != "udp" {
			return errors.New("端口协议必须是 tcp 或 udp")
		}
		if port.HostIP != "" && net.ParseIP(port.HostIP) == nil {
			return errors.New("绑定 IP 无效")
		}
		key := fmt.Sprintf("%s|%d|%s", normalizePortHost(port.HostIP), port.Host, port.Protocol)
		if targets[key] {
			return errors.New("存在重复的宿主端口绑定")
		}
		targets[key] = true
	}
	if platformHost, platformPort, ok := splitAddr(v.cfg.Addr); ok {
		for _, port := range project.Ports {
			if port.Host != platformPort || port.Protocol != "tcp" {
				continue
			}
			if ipOverlap(platformHost, port.HostIP) {
				return fmt.Errorf("宿主端口 %d 与平台监听端口冲突", port.Host)
			}
		}
	}
	return nil
}

func splitAddr(value string) (string, int, bool) {
	host, portText, err := net.SplitHostPort(value)
	if err != nil {
		return "", 0, false
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return "", 0, false
	}
	return host, port, true
}

func ipOverlap(left, right string) bool {
	if left == "" || right == "" {
		return true
	}
	if left == "0.0.0.0" || left == "::" || right == "0.0.0.0" || right == "::" {
		return true
	}
	return left == right
}

func (v *Validator) validateEnv(project *database.Project) error {
	for key, value := range project.EnvVars {
		if !envNamePattern.MatchString(key) {
			return fmt.Errorf("环境变量名 %q 无效", key)
		}
		if strings.Contains(value, "\x00") {
			return fmt.Errorf("环境变量 %s 包含 NUL", key)
		}
	}
	for _, key := range project.SecretEnvKeys {
		if _, ok := project.EnvVars[key]; !ok {
			return fmt.Errorf("敏感变量 %q 不在环境变量中", key)
		}
	}
	return nil
}

func (v *Validator) validateVolumes(project *database.Project) error {
	targets := map[string]bool{}
	for _, volume := range project.Volumes {
		sourceType := normalizeVolumeSource(volume.SourceType)
		if sourceType != database.VolumeSourceWorkspace && sourceType != database.VolumeSourceCode &&
			sourceType != database.VolumeSourceHost && sourceType != database.VolumeSourceVolume {
			return errors.New("挂载来源类型必须是 workspace、code、host 或 volume")
		}
		if volume.Target == "" || !filepath.IsAbs(volume.Target) || strings.Contains(volume.Target, "..") ||
			strings.ContainsAny(volume.Target, "\x00\n\r,") {
			return errors.New("容器内挂载路径必须是不含逗号的绝对路径")
		}
		cleanTarget := filepath.Clean(volume.Target)
		if targets[cleanTarget] {
			return fmt.Errorf("容器内挂载路径 %s 重复", volume.Target)
		}
		targets[cleanTarget] = true
		switch sourceType {
		case database.VolumeSourceWorkspace, database.VolumeSourceCode:
			if _, err := v.paths.ResolveResourcePath(project.WorkspacePath, project.CodePath, sourceType, volume.Source, PathAny, true); err != nil {
				return fmt.Errorf("挂载来源 %q: %w", volume.Source, err)
			}
		case database.VolumeSourceHost:
			if !filepath.IsAbs(volume.Source) {
				return errors.New("宿主机挂载来源必须是绝对路径")
			}
			if _, err := v.paths.resolveAllowedHostTarget(volume.Source, PathAny, true); err != nil {
				return fmt.Errorf("挂载来源 %q: %w", volume.Source, err)
			}
		case database.VolumeSourceVolume:
			if !validVolumeName(volume.Source) {
				return errors.New("命名卷名称无效")
			}
		}
	}
	return nil
}

func (v *Validator) validatePrepareDirs(project *database.Project) error {
	if len(project.PrepareDirs) > 64 {
		return errors.New("准备目录最多 64 条")
	}
	seen := map[string]bool{}
	for _, dir := range project.PrepareDirs {
		base := normalizeResourceBase(dir.Base)
		if base != database.ResourceBaseWorkspace && base != database.ResourceBaseCode && base != database.ResourceBaseHost {
			return errors.New("准备目录的基准必须是 workspace、code 或 host")
		}
		if _, _, err := normalizeMode(dir.Mode, defaultPrepareDirMode); err != nil {
			return fmt.Errorf("准备目录 %q 的权限: %w", dir.Path, err)
		}
		if dir.Recursive {
			if _, _, err := normalizeMode(firstNonEmpty(dir.DirMode, dir.Mode), defaultPrepareDirMode); err != nil {
				return fmt.Errorf("准备目录 %q 的目录权限: %w", dir.Path, err)
			}
			if _, _, err := normalizeMode(dir.FileMode, defaultRecursiveFile); err != nil {
				return fmt.Errorf("准备目录 %q 的文件权限: %w", dir.Path, err)
			}
		}
		key, err := resourceKey(base, dir.Path)
		if err != nil {
			return fmt.Errorf("准备目录 %q: %w", dir.Path, err)
		}
		if seen[key] {
			return fmt.Errorf("准备目录 %q 重复", dir.Path)
		}
		seen[key] = true
		if _, err := v.paths.ResolveResourcePath(project.WorkspacePath, project.CodePath, base, dir.Path, PathDirectory, true); err != nil {
			return fmt.Errorf("准备目录 %q: %w", dir.Path, err)
		}
	}
	return nil
}

func (v *Validator) validateManagedFiles(project *database.Project) error {
	if len(project.ManagedFiles) > maxManagedFiles {
		return fmt.Errorf("托管文件最多 %d 个", maxManagedFiles)
	}
	seen := make(map[string]bool, len(project.ManagedFiles))
	for _, file := range project.ManagedFiles {
		base := normalizeResourceBase(file.Base)
		if base != database.ResourceBaseWorkspace && base != database.ResourceBaseCode && base != database.ResourceBaseHost {
			return fmt.Errorf("托管文件 %q 的基准无效", file.Path)
		}
		if len(file.Content) > maxManagedFileBytes {
			return fmt.Errorf("托管文件 %q 超过 %d 字节", file.Path, maxManagedFileBytes)
		}
		if _, _, err := normalizeMode(file.Mode, defaultManagedFileMode); err != nil {
			return fmt.Errorf("托管文件 %q: %w", file.Path, err)
		}
		key, err := resourceKey(base, file.Path)
		if err != nil {
			return fmt.Errorf("托管文件 %q: %w", file.Path, err)
		}
		if seen[key] {
			return fmt.Errorf("托管文件 %q 重复", file.Path)
		}
		seen[key] = true
		if _, err := v.paths.ResolveResourcePath(project.WorkspacePath, project.CodePath, base, file.Path, PathFile, true); err != nil {
			return fmt.Errorf("托管文件 %q: %w", file.Path, err)
		}
	}
	return nil
}

func resourceKey(base, value string) (string, error) {
	if normalizeResourceBase(base) == database.ResourceBaseHost {
		if !filepath.IsAbs(value) {
			return "", errors.New("host 路径必须是绝对路径")
		}
		return database.ResourceBaseHost + "|" + filepath.Clean(value), nil
	}
	clean, err := cleanRelative(strings.TrimSpace(value), true)
	if err != nil {
		return "", err
	}
	return normalizeResourceBase(base) + "|" + filepath.ToSlash(clean), nil
}

func (v *Validator) validateCrossProject(ctx context.Context, project *database.Project) error {
	if v.store == nil {
		return nil
	}
	if project.Mode == database.ModeManaged && project.WorkspacePath != "" {
		other, err := v.store.ManagedProjectUsingWorkspacePath(ctx, project.WorkspacePath, project.ID)
		if err != nil {
			return err
		}
		if other != nil {
			return fmt.Errorf("工作区目录已被项目 %q 使用", other.Name)
		}
	}
	projects, err := v.store.ListProjects(ctx)
	if err != nil {
		return err
	}
	if project.Mode == database.ModeManaged && project.WorkspacePath != "" {
		currentWorkspace, resolveErr := v.paths.ResolveHostPath(project.WorkspacePath, true)
		if resolveErr == nil {
			for _, other := range projects {
				if other.ID == project.ID || other.Mode != database.ModeManaged || other.WorkspacePath == "" {
					continue
				}
				otherWorkspace, otherErr := v.paths.ResolveHostPath(other.WorkspacePath, true)
				if otherErr == nil && currentWorkspace == otherWorkspace {
					return fmt.Errorf("工作区目录已被项目 %q 使用", other.Name)
				}
			}
		}
	}
	for _, other := range projects {
		if other.ID == project.ID {
			continue
		}
		for _, left := range project.Ports {
			for _, right := range other.Ports {
				if left.Host == right.Host && left.Protocol == right.Protocol && ipOverlap(left.HostIP, right.HostIP) {
					return fmt.Errorf("宿主端口 %d 与项目 %q 冲突", left.Host, other.Name)
				}
			}
		}
	}
	return nil
}
