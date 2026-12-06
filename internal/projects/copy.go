package projects

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"docker-ops-tool/internal/config"
	"docker-ops-tool/internal/database"
)

const (
	copyNameSuffix      = "-copy"
	copyContainerSuffix = "-copy"
	copyWorkspaceSuffix = "-copy"
)

// CopyPreview contains the complete source project and collision-free defaults
// for creating a copy. Managed file contents are returned only through the
// admin-only copy endpoint.
type CopyPreview struct {
	Project     database.Project `json:"project"`
	Suggestions CopySuggestions  `json:"suggestions"`
}

// CopySuggestions are the fields that must change when a project is copied.
type CopySuggestions struct {
	Name          string          `json:"name"`
	ContainerName string          `json:"containerName"`
	WorkspacePath string          `json:"workspacePath"`
	Ports         []database.Port `json:"ports"`
	Warnings      []string        `json:"warnings,omitempty"`
}

// CopyPreview returns a project with complete managed file contents and
// defaults that do not collide with existing projects.
func (s *Service) CopyPreview(ctx context.Context, id uint64) (*CopyPreview, error) {
	project, err := s.store.GetProjectByID(ctx, id)
	if err != nil {
		return nil, err
	}
	files, err := s.store.GetProjectManagedFileContents(ctx, id)
	if err != nil {
		return nil, err
	}
	project.ManagedFiles = files
	all, err := s.store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	return &CopyPreview{
		Project:     *project,
		Suggestions: buildCopySuggestions(s.cfg, *project, all),
	}, nil
}

func buildCopySuggestions(cfg *config.Config, source database.Project, all []database.Project) CopySuggestions {
	usedNames := make(map[string]bool, len(all))
	usedContainers := make(map[string]bool, len(all))
	usedWorkspaces := make(map[string]bool, len(all))
	usedPorts := make(map[string]bool)
	for _, project := range all {
		usedNames[project.Name] = true
		usedContainers[project.ContainerName] = true
		if project.WorkspacePath != "" {
			usedWorkspaces[filepath.Clean(project.WorkspacePath)] = true
		}
		for _, port := range project.Ports {
			usedPorts[portKey(port.HostIP, port.Host, port.Protocol)] = true
		}
	}

	suggestions := CopySuggestions{
		Name:          uniqueCopyName(source.Name, 100, usedNames, copyNameSuffix),
		ContainerName: uniqueCopyName(source.ContainerName, 128, usedContainers, copyContainerSuffix),
		WorkspacePath: uniqueCopyWorkspace(source.WorkspacePath, usedWorkspaces),
		Ports:         make([]database.Port, 0, len(source.Ports)),
	}
	if source.WorkspacePath != "" && !source.GitEnabled {
		suggestions.Warnings = append(suggestions.Warnings,
			"源项目未启用 Git，平台不会自动创建新的工作区；请先在服务器创建该目录，或在保存前改成已有的独立目录。")
	}
	hasHostResource := false
	var namedVolumes []string
	for _, file := range source.ManagedFiles {
		if normalizeResourceBase(file.Base) == database.ResourceBaseHost {
			hasHostResource = true
		}
	}
	for _, dir := range source.PrepareDirs {
		if normalizeResourceBase(dir.Base) == database.ResourceBaseHost {
			hasHostResource = true
		}
	}
	for _, volume := range source.Volumes {
		switch normalizeVolumeSource(volume.SourceType) {
		case database.VolumeSourceHost:
			hasHostResource = true
		case database.VolumeSourceVolume:
			namedVolumes = append(namedVolumes, volume.Source)
		}
	}
	if hasHostResource {
		suggestions.Warnings = append(suggestions.Warnings,
			"源项目包含宿主绝对路径资源；复制后仍指向原路径，部署可能与源项目共用或覆盖同一文件/目录。")
	}
	if len(namedVolumes) > 0 {
		suggestions.Warnings = append(suggestions.Warnings,
			"源项目使用命名卷 "+strings.Join(namedVolumes, "、")+"；复制后仍共用同一个卷，请改成新的卷名。")
	}
	for _, port := range source.Ports {
		candidate := nextCopyPort(cfg, port, usedPorts)
		usedPorts[portKey(candidate.HostIP, candidate.Host, candidate.Protocol)] = true
		suggestions.Ports = append(suggestions.Ports, candidate)
	}
	return suggestions
}

func uniqueCopyName(base string, maxBytes int, used map[string]bool, suffix string) string {
	base = strings.TrimSpace(base)
	for index := 1; ; index++ {
		currentSuffix := suffix
		if index > 1 {
			currentSuffix = fmt.Sprintf("%s-%d", suffix, index)
		}
		keep := maxBytes - len(currentSuffix)
		if keep < 1 {
			keep = 1
		}
		candidate := truncateUTF8(base, keep) + currentSuffix
		if !used[candidate] {
			used[candidate] = true
			return candidate
		}
	}
}

func uniqueCopyWorkspace(source string, used map[string]bool) string {
	source = strings.TrimSpace(source)
	if source == "" {
		return ""
	}
	base := filepath.Clean(source)
	for index := 1; ; index++ {
		suffix := copyWorkspaceSuffix
		if index > 1 {
			suffix = fmt.Sprintf("%s-%d", copyWorkspaceSuffix, index)
		}
		candidate := base + suffix
		if len(candidate) > 512 {
			candidate = truncateUTF8(base, 512-len(suffix)) + suffix
		}
		if !used[candidate] {
			used[candidate] = true
			return candidate
		}
	}
}

func nextCopyPort(cfg *config.Config, source database.Port, used map[string]bool) database.Port {
	for offset := 1; offset <= 65535; offset++ {
		host := ((source.Host - 1 + offset) % 65535) + 1
		if isPlatformPort(cfg, source.HostIP, host, source.Protocol) {
			continue
		}
		if !portBindingUsed(source.HostIP, host, source.Protocol, used) {
			return database.Port{Host: host, Container: source.Container, Protocol: source.Protocol, HostIP: source.HostIP}
		}
	}
	return source
}

func isPlatformPort(cfg *config.Config, hostIP string, host int, protocol string) bool {
	if cfg == nil || protocol != "tcp" {
		return false
	}
	platformIP, platformPort, ok := splitAddr(cfg.Addr)
	return ok && host == platformPort && ipOverlap(platformIP, hostIP)
}

func portBindingUsed(hostIP string, host int, protocol string, used map[string]bool) bool {
	for key := range used {
		parts := strings.Split(key, "|")
		if len(parts) != 3 || parts[1] != fmt.Sprint(host) || parts[2] != protocol {
			continue
		}
		if ipOverlap(parts[0], hostIP) {
			return true
		}
	}
	return false
}

func truncateUTF8(value string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(value) <= maxBytes {
		return value
	}
	for maxBytes > 0 && !utf8.ValidString(value[:maxBytes]) {
		maxBytes--
	}
	return value[:maxBytes]
}
