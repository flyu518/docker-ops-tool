package projects

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"docker-ops-tool/internal/database"
)

const (
	maxManagedFiles     = 32
	maxManagedFileBytes = 256 << 10
)

func prepareCreatedManagedFiles(project *database.Project) error {
	files, err := prepareManagedFiles(project.ManagedFiles, nil)
	if err != nil {
		return err
	}
	project.ManagedFiles = files
	return nil
}

func prepareManagedFiles(incoming, existing []database.ManagedFile) ([]database.ManagedFile, error) {
	if len(incoming) > maxManagedFiles {
		return nil, fmt.Errorf("托管文件最多 %d 个", maxManagedFiles)
	}
	existingByKey := make(map[string]database.ManagedFile, len(existing))
	for _, file := range existing {
		existingByKey[managedFileKey(file.Base, file.Path)] = file
	}
	files := make([]database.ManagedFile, 0, len(incoming))
	seen := make(map[string]bool, len(incoming))
	for _, input := range incoming {
		base, path, err := normalizeManagedFileTarget(input.Base, input.Path)
		if err != nil {
			return nil, fmt.Errorf("托管文件 %q: %w", input.Path, err)
		}
		key := managedFileKey(base, path)
		if seen[key] {
			return nil, fmt.Errorf("托管文件路径 %q 重复", path)
		}
		seen[key] = true

		content := input.Content
		if content == "" {
			previous, ok := existingByKey[key]
			if !ok {
				return nil, fmt.Errorf("托管文件 %q 必须提供完整内容", path)
			}
			content = previous.Content
		}
		if len(content) > maxManagedFileBytes {
			return nil, fmt.Errorf("托管文件 %q 超过 %d 字节", path, maxManagedFileBytes)
		}

		mode := strings.TrimSpace(input.Mode)
		if mode == "" {
			if previous, ok := existingByKey[key]; ok {
				mode = previous.Mode
			}
		}
		mode, _, err = normalizeMode(mode, defaultManagedFileMode)
		if err != nil {
			return nil, fmt.Errorf("托管文件 %q: %w", path, err)
		}
		files = append(files, database.ManagedFile{
			Base:       base,
			Path:       path,
			Content:    content,
			Mode:       mode,
			HasContent: true,
			Size:       len(content),
		})
	}
	return files, nil
}

func normalizeManagedFileTarget(baseValue, pathValue string) (string, string, error) {
	base := normalizeResourceBase(baseValue)
	switch base {
	case database.ResourceBaseWorkspace, database.ResourceBaseCode:
		clean, err := cleanRelative(strings.TrimSpace(pathValue), false)
		if err != nil {
			return "", "", err
		}
		if hasGitSegment(clean) {
			return "", "", errors.New("路径不能位于 .git 内")
		}
		normalized := filepath.ToSlash(clean)
		if len(normalized) > 512 {
			return "", "", errors.New("路径不能超过 512 字节")
		}
		return base, normalized, nil
	case database.ResourceBaseHost:
		value := strings.TrimSpace(pathValue)
		if !filepath.IsAbs(value) {
			return "", "", errors.New("宿主路径必须是绝对路径")
		}
		if err := validatePathCharacters(value); err != nil {
			return "", "", err
		}
		clean := filepath.Clean(value)
		if len(clean) > 512 {
			return "", "", errors.New("宿主路径不能超过 512 字节")
		}
		return base, clean, nil
	default:
		return "", "", errors.New("基准必须是 workspace、code 或 host")
	}
}

func managedFileKey(base, path string) string {
	return normalizeResourceBase(base) + "|" + filepath.Clean(path)
}

// ManagedFiles returns complete saved contents for an admin-only edit view.
func (s *Service) ManagedFiles(ctx context.Context, id uint64) ([]database.ManagedFile, error) {
	if _, err := s.store.GetProjectByID(ctx, id); err != nil {
		return nil, err
	}
	return s.store.GetProjectManagedFileContents(ctx, id)
}

func (s *Service) managedFilesForUpdate(ctx context.Context, project *database.Project, provided bool) ([]database.ManagedFile, error) {
	existing, err := s.store.GetProjectManagedFileContents(ctx, project.ID)
	if err != nil {
		return nil, err
	}
	incoming := project.ManagedFiles
	if !provided {
		incoming = MaskManagedFiles(existing)
	}
	return prepareManagedFiles(incoming, existing)
}

func (s *Service) loadManagedFiles(ctx context.Context, project *database.Project) error {
	files, err := s.store.GetProjectManagedFileContents(ctx, project.ID)
	if err != nil {
		return err
	}
	project.ManagedFiles = files
	return nil
}

func (s *Service) writeManagedFiles(project *database.Project, logf func(string, ...any)) error {
	for _, file := range project.ManagedFiles {
		if len(file.Content) > maxManagedFileBytes {
			return fmt.Errorf("托管文件 %q 超过 %d 字节", file.Path, maxManagedFileBytes)
		}
		if err := s.paths.WriteManagedFile(project.WorkspacePath, project.CodePath, file); err != nil {
			return fmt.Errorf("写入托管文件 %s 失败: %w", file.Path, err)
		}
		logf("写入托管文件 %s:%s（%d 字节）", normalizeResourceBase(file.Base), file.Path, len(file.Content))
	}
	return nil
}
