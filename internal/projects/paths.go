package projects

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"docker-ops-tool/internal/config"
	"docker-ops-tool/internal/database"
)

// PathKind tells the resolver whether the final path is a directory or file.
type PathKind int

const (
	PathDirectory PathKind = iota
	PathFile
	PathAny
)

// ProjectPaths is the resolved workspace and code directory of a project.
type ProjectPaths struct {
	Workspace string
	Code      string
}

// PathGuard resolves and enforces all host path boundaries.
type PathGuard struct {
	roots   []string
	allowed []string
}

// NewPathGuard validates configured roots and extra host paths at startup.
func NewPathGuard(cfg *config.Config) (*PathGuard, error) {
	guard := &PathGuard{}
	for _, root := range cfg.ProjectsRoots {
		resolved, err := resolveExisting(root, true)
		if err != nil {
			return nil, fmt.Errorf("OPS_PROJECTS_ROOTS %s: %w", root, err)
		}
		guard.roots = append(guard.roots, resolved)
	}
	for _, item := range cfg.AllowedHostPaths {
		resolved, err := resolveExisting(item, false)
		if err != nil {
			return nil, fmt.Errorf("OPS_ALLOWED_HOST_PATHS %s: %w", item, err)
		}
		guard.allowed = append(guard.allowed, resolved)
	}
	if len(guard.roots) == 0 {
		return nil, errors.New("至少需要配置一个项目根目录")
	}
	return guard, nil
}

func resolveExisting(path string, requireDir bool) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("路径必须是绝对路径")
	}
	if err := validatePathCharacters(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if requireDir && !info.IsDir() {
		return "", errors.New("路径不是目录")
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	return resolved, nil
}

// Roots returns resolved roots for doctor output.
func (g *PathGuard) Roots() []string {
	return append([]string(nil), g.roots...)
}

// Allowed returns resolved extra host paths.
func (g *PathGuard) Allowed() []string {
	return append([]string(nil), g.allowed...)
}

// ResolveHostPath validates a workspace path and returns its canonical form.
func (g *PathGuard) ResolveHostPath(hostPath string, allowMissing bool) (string, error) {
	if !filepath.IsAbs(hostPath) {
		return "", errors.New("工作区目录必须是绝对路径")
	}
	if err := validatePathCharacters(hostPath); err != nil {
		return "", err
	}
	clean := filepath.Clean(hostPath)
	resolved, err := canonicalizePathWithMissing(clean)
	if err != nil {
		return "", err
	}
	if err := g.requireUnderRoot(resolved); err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err == nil {
		if !info.IsDir() {
			return "", errors.New("工作区目录不是目录")
		}
		return resolved, nil
	}
	if !allowMissing {
		return "", fmt.Errorf("工作区目录不存在: %w", err)
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	return resolved, nil
}

// ResolveProjectPaths resolves the workspace and the code directory inside it.
func (g *PathGuard) ResolveProjectPaths(workspacePath, codePath string, workspaceAllowMissing, codeAllowMissing bool) (ProjectPaths, error) {
	workspacePath = strings.TrimSpace(workspacePath)
	codePath = strings.TrimSpace(codePath)
	if codePath == "" {
		codePath = "."
	}
	if workspacePath == "" {
		if codePath != "." {
			return ProjectPaths{}, errors.New("填写代码子目录时必须填写工作区目录")
		}
		return ProjectPaths{}, nil
	}
	workspace, err := g.ResolveHostPath(workspacePath, workspaceAllowMissing)
	if err != nil {
		return ProjectPaths{}, fmt.Errorf("工作区目录: %w", err)
	}
	clean, err := cleanRelative(codePath, true)
	if err != nil {
		return ProjectPaths{}, fmt.Errorf("代码目录: %w", err)
	}
	if hasGitSegment(clean) {
		return ProjectPaths{}, errors.New("代码目录不能位于 .git 内")
	}
	if len(filepath.ToSlash(clean)) > 512 {
		return ProjectPaths{}, errors.New("代码目录不能超过 512 字节")
	}
	if clean == "." {
		return ProjectPaths{Workspace: workspace, Code: workspace}, nil
	}
	code, err := resolveRelativeTarget(workspace, clean, PathDirectory, codeAllowMissing)
	if err != nil {
		return ProjectPaths{}, fmt.Errorf("代码目录: %w", err)
	}
	return ProjectPaths{Workspace: workspace, Code: code}, nil
}

// ResolveResourcePath resolves a resource path under workspace, code or an
// explicitly allowed host root.
func (g *PathGuard) ResolveResourcePath(workspacePath, codePath, base, value string, kind PathKind, allowMissing bool) (string, error) {
	base = normalizeResourceBase(base)
	switch base {
	case database.ResourceBaseWorkspace:
		if strings.TrimSpace(workspacePath) == "" {
			return "", errors.New("使用工作区资源时必须填写工作区目录")
		}
		workspace, err := g.ResolveHostPath(workspacePath, true)
		if err != nil {
			return "", err
		}
		clean, err := cleanResourceRelative(value, kind)
		if err != nil {
			return "", err
		}
		if hasGitSegment(clean) {
			return "", errors.New("资源路径不能位于 .git 内")
		}
		return resolveRelativeTarget(workspace, clean, kind, allowMissing)
	case database.ResourceBaseCode:
		if strings.TrimSpace(workspacePath) == "" {
			return "", errors.New("使用代码目录资源时必须填写工作区目录")
		}
		paths, err := g.ResolveProjectPaths(workspacePath, codePath, true, true)
		if err != nil {
			return "", err
		}
		clean, err := cleanResourceRelative(value, kind)
		if err != nil {
			return "", err
		}
		if hasGitSegment(clean) {
			return "", errors.New("资源路径不能位于 .git 内")
		}
		return resolveRelativeTarget(paths.Code, clean, kind, allowMissing)
	case database.ResourceBaseHost:
		if !filepath.IsAbs(value) {
			return "", errors.New("宿主资源路径必须是绝对路径")
		}
		return g.resolveAllowedHostTarget(value, kind, allowMissing)
	default:
		return "", errors.New("资源基准必须是 workspace、code 或 host")
	}
}

func cleanResourceRelative(value string, kind PathKind) (string, error) {
	if (kind == PathDirectory || kind == PathAny) && strings.TrimSpace(value) == "." {
		return ".", nil
	}
	return cleanRelative(strings.TrimSpace(value), false)
}

func (g *PathGuard) resolveAllowedHostTarget(value string, kind PathKind, allowMissing bool) (string, error) {
	if err := validatePathCharacters(value); err != nil {
		return "", err
	}
	clean := filepath.Clean(value)
	resolved, err := canonicalizePathWithMissing(clean)
	if err != nil {
		return "", err
	}
	root, relative, err := g.allowedRoot(resolved)
	if err != nil {
		return "", fmt.Errorf("宿主路径 %s 不在 OPS_ALLOWED_HOST_PATHS 内: %w", value, err)
	}
	if err := rejectSymlinkComponents(root, relative); err != nil {
		return "", err
	}
	return validateTargetType(resolved, kind, allowMissing)
}

func (g *PathGuard) allowedRoot(target string) (string, string, error) {
	for _, allowed := range g.allowed {
		if isWithin(allowed, target) {
			relative, err := filepath.Rel(allowed, target)
			if err != nil {
				return "", "", err
			}
			return allowed, relative, nil
		}
	}
	return "", "", errors.New("路径不在允许列表内")
}

func resolveRelativeTarget(base, relative string, kind PathKind, allowMissing bool) (string, error) {
	target := filepath.Join(base, relative)
	if !isWithin(base, target) {
		return "", errors.New("路径越界（escapes base directory）")
	}
	if err := rejectSymlinkComponents(base, relative); err != nil {
		return "", err
	}
	resolved, err := validateTargetType(target, kind, allowMissing)
	if err != nil {
		return "", err
	}
	if !isWithin(base, resolved) {
		return "", errors.New("路径解析后越界（resolves outside base directory）")
	}
	return resolved, nil
}

func validateTargetType(target string, kind PathKind, allowMissing bool) (string, error) {
	info, err := os.Lstat(target)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("路径不能是符号链接")
		}
		switch kind {
		case PathDirectory:
			if !info.IsDir() {
				return "", errors.New("路径不是目录")
			}
		case PathFile:
			if !info.Mode().IsRegular() {
				return "", errors.New("路径不是普通文件")
			}
		case PathAny:
			if !info.IsDir() && !info.Mode().IsRegular() {
				return "", errors.New("路径必须是目录或普通文件")
			}
		}
		return filepath.EvalSymlinks(target)
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	if !allowMissing {
		return "", err
	}
	return canonicalizePathWithMissing(target)
}

// ResolveProjectPath validates a workspace-relative path.
func (g *PathGuard) ResolveProjectPath(workspacePath, relative string, mustExist bool) (string, error) {
	return g.ResolveResourcePath(workspacePath, ".", database.ResourceBaseWorkspace, relative, PathDirectory, !mustExist)
}

// ValidatePrepareDir checks a runtime directory without creating it.
func (g *PathGuard) ValidatePrepareDir(workspacePath, codePath string, dir database.PrepareDir) error {
	_, err := g.ResolveResourcePath(workspacePath, codePath, dir.Base, dir.Path, PathDirectory, true)
	return err
}

// PrepareDir creates or chmods a directory and optionally applies a recursive
// directory/file mode split.
func (g *PathGuard) PrepareDir(workspacePath, codePath string, dir database.PrepareDir) (string, error) {
	modeText, mode, err := normalizeMode(dir.Mode, defaultPrepareDirMode)
	if err != nil {
		return "", err
	}
	path, err := g.ResolveResourcePath(workspacePath, codePath, dir.Base, dir.Path, PathDirectory, true)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(path, mode); err != nil {
		return "", err
	}
	if err := os.Chmod(path, mode); err != nil {
		return "", err
	}
	if _, err := g.ResolveResourcePath(workspacePath, codePath, dir.Base, dir.Path, PathDirectory, false); err != nil {
		return "", fmt.Errorf("创建后的目录校验失败: %w", err)
	}
	if dir.Recursive {
		_, dirMode, err := normalizeMode(firstNonEmpty(dir.DirMode, modeText), defaultPrepareDirMode)
		if err != nil {
			return "", err
		}
		_, fileMode, err := normalizeMode(firstNonEmpty(dir.FileMode, defaultRecursiveFile), defaultRecursiveFile)
		if err != nil {
			return "", err
		}
		if err := applyTreeModes(path, dirMode, fileMode); err != nil {
			return "", err
		}
	}
	return path, nil
}

func applyTreeModes(root string, dirMode, fileMode os.FileMode) error {
	return filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			if path != root && entry.Name() == ".git" {
				return filepath.SkipDir
			}
			return os.Chmod(path, dirMode)
		}
		return os.Chmod(path, fileMode)
	})
}

// ValidateManagedFileTarget checks a managed file target without following symlinks.
func (g *PathGuard) ValidateManagedFileTarget(workspacePath, codePath, base, path string) (string, error) {
	return g.ResolveResourcePath(workspacePath, codePath, base, path, PathFile, true)
}

// WriteManagedFile writes a complete file with an atomic rename and a checked parent path.
func (g *PathGuard) WriteManagedFile(workspacePath, codePath string, file database.ManagedFile) error {
	_, permission, err := normalizeMode(file.Mode, defaultManagedFileMode)
	if err != nil {
		return err
	}
	if err := g.ensureManagedFileParent(workspacePath, codePath, file); err != nil {
		return err
	}
	target, err := g.ResolveResourcePath(workspacePath, codePath, file.Base, file.Path, PathFile, true)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(target), ".docker-ops-managed-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(permission); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.WriteString(file.Content); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempName, target)
}

func (g *PathGuard) ensureManagedFileParent(workspacePath, codePath string, file database.ManagedFile) error {
	base := normalizeResourceBase(file.Base)
	parent := filepath.Dir(file.Path)
	if base == database.ResourceBaseHost {
		if !filepath.IsAbs(file.Path) {
			return errors.New("宿主托管文件路径必须是绝对路径")
		}
		parent = filepath.Dir(file.Path)
	}
	if parent == "." || parent == string(filepath.Separator) {
		return nil
	}
	if base == database.ResourceBaseHost {
		if info, err := os.Stat(parent); err == nil {
			if !info.IsDir() {
				return errors.New("托管文件的父路径不是目录")
			}
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	parentDir := database.PrepareDir{Base: base, Path: parent, Mode: "0775"}
	_, err := g.PrepareDir(workspacePath, codePath, parentDir)
	return err
}

// ResolveVolumeSource validates and resolves a volume source.
func (g *PathGuard) ResolveVolumeSource(workspacePath, codePath string, volume database.Volume, allowMissing bool) (string, error) {
	switch normalizeResourceBase(volume.SourceType) {
	case database.ResourceBaseWorkspace, database.ResourceBaseCode:
		return g.ResolveResourcePath(workspacePath, codePath, volume.SourceType, volume.Source, PathAny, allowMissing)
	case database.ResourceBaseHost:
		if !filepath.IsAbs(volume.Source) {
			return "", errors.New("宿主机挂载来源必须是绝对路径")
		}
		return g.resolveAllowedHostTarget(volume.Source, PathAny, allowMissing)
	case database.VolumeSourceVolume:
		if !validVolumeName(volume.Source) {
			return "", errors.New("命名卷名称无效")
		}
		return volume.Source, nil
	default:
		return "", errors.New("挂载来源类型必须是 workspace、code、host 或 volume")
	}
}

// ClassifyBindSource maps an existing bind mount source to code, workspace or host.
func (g *PathGuard) ClassifyBindSource(workspacePath, codePath, source string) (string, string, error) {
	paths, err := g.ResolveProjectPaths(workspacePath, codePath, false, false)
	if err != nil {
		return "", "", err
	}
	if !filepath.IsAbs(source) {
		return "", "", errors.New("bind mount 来源必须是绝对路径")
	}
	resolvedSource, err := filepath.EvalSymlinks(filepath.Clean(source))
	if err != nil {
		return "", "", err
	}
	if paths.Code != "" && isWithin(paths.Code, resolvedSource) {
		relative, err := filepath.Rel(paths.Code, resolvedSource)
		if err != nil {
			return "", "", err
		}
		return database.ResourceBaseCode, filepath.ToSlash(relative), nil
	}
	if paths.Workspace != "" && isWithin(paths.Workspace, resolvedSource) {
		relative, err := filepath.Rel(paths.Workspace, resolvedSource)
		if err != nil {
			return "", "", err
		}
		return database.ResourceBaseWorkspace, filepath.ToSlash(relative), nil
	}
	if _, _, err := g.allowedRoot(resolvedSource); err == nil {
		return database.ResourceBaseHost, resolvedSource, nil
	}
	return "", "", fmt.Errorf("bind mount 来源 %s 不在工作区或 OPS_ALLOWED_HOST_PATHS 内", source)
}

// ResolveBuildContext validates build context and Dockerfile boundaries.
func (g *PathGuard) ResolveBuildContext(workspacePath, codePath, buildContext, dockerfile string) (string, string, error) {
	paths, err := g.ResolveProjectPaths(workspacePath, codePath, false, false)
	if err != nil {
		return "", "", err
	}
	contextClean, err := cleanRelative(buildContext, true)
	if err != nil {
		return "", "", fmt.Errorf("构建上下文: %w", err)
	}
	contextPath, err := resolveRelativeTarget(paths.Code, contextClean, PathDirectory, false)
	if err != nil {
		return "", "", fmt.Errorf("构建上下文: %w", err)
	}
	info, err := os.Stat(contextPath)
	if err != nil || !info.IsDir() {
		return "", "", errors.New("构建上下文必须是已存在的目录")
	}
	dockerfileClean := strings.TrimSpace(dockerfile)
	if dockerfileClean == "" {
		dockerfileClean = "Dockerfile"
	}
	if filepath.IsAbs(dockerfileClean) {
		return "", "", errors.New("构建文件 Dockerfile 必须是相对路径")
	}
	dockerfileRel, err := cleanRelative(dockerfileClean, false)
	if err != nil {
		return "", "", fmt.Errorf("构建文件: %w", err)
	}
	dockerfilePath := filepath.Join(contextPath, dockerfileRel)
	if !isWithin(contextPath, dockerfilePath) {
		return "", "", errors.New("构建文件 Dockerfile 越界（escapes build context）")
	}
	if err := rejectSymlinkComponents(contextPath, dockerfileRel); err != nil {
		return "", "", fmt.Errorf("构建文件: %w", err)
	}
	fileInfo, err := os.Lstat(dockerfilePath)
	if err != nil || !fileInfo.Mode().IsRegular() {
		return "", "", errors.New("构建文件 Dockerfile 必须是构建上下文内已存在的普通文件")
	}
	resolvedDockerfile, err := filepath.EvalSymlinks(dockerfilePath)
	if err != nil {
		return "", "", err
	}
	if !isWithin(contextPath, resolvedDockerfile) {
		return "", "", errors.New("构建文件 Dockerfile 解析后越界（resolves outside build context）")
	}
	return contextPath, resolvedDockerfile, nil
}

func (g *PathGuard) requireUnderRoot(path string) error {
	for _, root := range g.roots {
		if isWithin(root, path) {
			return nil
		}
	}
	return fmt.Errorf("路径 %s 不在 OPS_PROJECTS_ROOTS 内", path)
}

func rejectSymlinkComponents(base, relative string) error {
	current := base
	for _, part := range strings.Split(relative, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("路径中包含符号链接 %s", current)
		}
	}
	return nil
}

func isWithin(base, target string) bool {
	base = filepath.Clean(base)
	target = filepath.Clean(target)
	if base == target {
		return true
	}
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func canonicalizePathWithMissing(path string) (string, error) {
	current := path
	var missing []string
	for {
		info, err := os.Lstat(current)
		if err == nil {
			resolved, err := filepath.EvalSymlinks(current)
			if err != nil {
				return "", err
			}
			if len(missing) > 0 && !info.IsDir() {
				return "", fmt.Errorf("%s 不是目录", current)
			}
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return resolved, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

func cleanRelative(value string, allowDot bool) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", errors.New("路径不能为空")
	}
	if filepath.IsAbs(value) {
		return "", errors.New("路径必须是相对路径")
	}
	if err := validatePathCharacters(value); err != nil {
		return "", err
	}
	clean := filepath.Clean(filepath.FromSlash(value))
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", errors.New("路径越界（escapes project directory）")
	}
	if clean == "." && !allowDot {
		return "", errors.New("路径不能是基准目录本身")
	}
	return clean, nil
}

func validatePathCharacters(value string) error {
	if strings.ContainsAny(value, "\x00\n\r:,") {
		return errors.New("路径包含禁止字符（NUL、换行、冒号或逗号）")
	}
	return nil
}

func hasGitSegment(value string) bool {
	for _, part := range strings.Split(filepath.ToSlash(value), "/") {
		if part == ".git" {
			return true
		}
	}
	return false
}

func validVolumeName(value string) bool {
	if value == "" {
		return false
	}
	for i, r := range value {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			if i == 0 && !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
				return false
			}
			continue
		}
		return false
	}
	return true
}

func normalizeResourceBase(value string) string {
	switch strings.TrimSpace(value) {
	case "", database.ResourceBaseWorkspace:
		return database.ResourceBaseWorkspace
	case database.ResourceBaseCode:
		return database.ResourceBaseCode
	case database.ResourceBaseHost:
		return database.ResourceBaseHost
	case database.VolumeSourceVolume:
		return database.VolumeSourceVolume
	default:
		return strings.TrimSpace(value)
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
