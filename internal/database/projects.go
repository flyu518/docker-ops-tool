package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const projectColumns = `id, name, container_name, env, mode, runtime, image_mode, image_repo, image_tag, build_context, dockerfile,
	git_enabled, git_url, git_remote, git_branch, git_submodules, workspace_path, code_path, working_dir,
	ports, env_vars, secret_env_keys, volumes, prepare_dirs, restart_policy, notes, version, created_at, updated_at`

func scanProject(scanner interface{ Scan(...any) error }) (*Project, error) {
	var project Project
	var ports, envVars, secretKeys, volumes, prepareDirs []byte
	err := scanner.Scan(
		&project.ID, &project.Name, &project.ContainerName, &project.Env, &project.Mode, &project.Runtime,
		&project.ImageMode, &project.ImageRepo, &project.ImageTag, &project.BuildContext, &project.Dockerfile,
		&project.GitEnabled, &project.GitURL, &project.GitRemote, &project.GitBranch, &project.GitSubmodules,
		&project.WorkspacePath, &project.CodePath, &project.WorkingDir, &ports, &envVars, &secretKeys, &volumes, &prepareDirs,
		&project.RestartPolicy, &project.Notes, &project.Version, &project.CreatedAt, &project.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if err := unmarshalJSON(ports, &project.Ports); err != nil {
		return nil, fmt.Errorf("project %d ports: %w", project.ID, err)
	}
	if err := unmarshalJSON(envVars, &project.EnvVars); err != nil {
		return nil, fmt.Errorf("project %d env_vars: %w", project.ID, err)
	}
	if err := unmarshalJSON(secretKeys, &project.SecretEnvKeys); err != nil {
		return nil, fmt.Errorf("project %d secret_env_keys: %w", project.ID, err)
	}
	if err := unmarshalJSON(volumes, &project.Volumes); err != nil {
		return nil, fmt.Errorf("project %d volumes: %w", project.ID, err)
	}
	if err := unmarshalJSON(prepareDirs, &project.PrepareDirs); err != nil {
		return nil, fmt.Errorf("project %d prepare_dirs: %w", project.ID, err)
	}
	if project.EnvVars == nil {
		project.EnvVars = map[string]string{}
	}
	return &project, nil
}

func unmarshalJSON(data []byte, target any) error {
	if len(data) == 0 {
		data = []byte("null")
	}
	return json.Unmarshal(data, target)
}

func projectJSONFields(project *Project) (ports, envVars, secretKeys, volumes, prepareDirs []byte, err error) {
	if ports, err = JSONValue(project.Ports); err != nil {
		return
	}
	if envVars, err = JSONValue(project.EnvVars); err != nil {
		return
	}
	if secretKeys, err = JSONValue(project.SecretEnvKeys); err != nil {
		return
	}
	if volumes, err = JSONValue(project.Volumes); err != nil {
		return
	}
	if prepareDirs, err = JSONValue(project.PrepareDirs); err != nil {
		return
	}
	return
}

// CreateProject inserts a project and assigns its id/version.
func (s *Store) CreateProject(ctx context.Context, project *Project) error {
	ports, envVars, secretKeys, volumes, prepareDirs, err := projectJSONFields(project)
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT INTO projects
		(name, container_name, env, mode, runtime, image_mode, image_repo, image_tag, build_context, dockerfile,
		 git_enabled, git_url, git_remote, git_branch, git_submodules, workspace_path, code_path, working_dir, ports, env_vars,
		 secret_env_keys, volumes, prepare_dirs, restart_policy, notes, version)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1)`,
		project.Name, project.ContainerName, project.Env, project.Mode, project.Runtime, project.ImageMode, project.ImageRepo,
		project.ImageTag, project.BuildContext, project.Dockerfile, project.GitEnabled, project.GitURL, project.GitRemote,
		project.GitBranch, project.GitSubmodules, project.WorkspacePath, project.CodePath, project.WorkingDir, ports, envVars, secretKeys,
		volumes, prepareDirs, project.RestartPolicy, project.Notes)
	if err != nil {
		if isDuplicateError(err) {
			return ErrDuplicate
		}
		return err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return err
	}
	if err := replaceProjectManagedFiles(ctx, tx, uint64(id), project.ManagedFiles); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	project.ID = uint64(id)
	project.Version = 1
	stored, err := s.GetProjectByID(ctx, project.ID)
	if err == nil {
		*project = *stored
	}
	return nil
}

// UpdateProject performs an optimistic-lock update.
func (s *Store) UpdateProject(ctx context.Context, project *Project, expectedVersion uint32) error {
	ports, envVars, secretKeys, volumes, prepareDirs, err := projectJSONFields(project)
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE projects SET
		name = ?, env = ?, mode = ?, runtime = ?, image_mode = ?, image_repo = ?, image_tag = ?, build_context = ?, dockerfile = ?,
		git_enabled = ?, git_url = ?, git_remote = ?, git_branch = ?, git_submodules = ?, workspace_path = ?, code_path = ?, working_dir = ?,
		ports = ?, env_vars = ?, secret_env_keys = ?, volumes = ?, prepare_dirs = ?,
		restart_policy = ?, notes = ?, version = version + 1
		WHERE id = ? AND version = ?`,
		project.Name, project.Env, project.Mode, project.Runtime, project.ImageMode, project.ImageRepo, project.ImageTag,
		project.BuildContext, project.Dockerfile, project.GitEnabled, project.GitURL, project.GitRemote, project.GitBranch,
		project.GitSubmodules, project.WorkspacePath, project.CodePath, project.WorkingDir, ports, envVars, secretKeys, volumes, prepareDirs,
		project.RestartPolicy, project.Notes, project.ID, expectedVersion)
	if err != nil {
		if isDuplicateError(err) {
			return ErrDuplicate
		}
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		if _, getErr := s.GetProjectByID(ctx, project.ID); errors.Is(getErr, ErrNotFound) {
			return ErrNotFound
		}
		return ErrVersionConflict
	}
	if err := replaceProjectManagedFiles(ctx, tx, project.ID, project.ManagedFiles); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	stored, err := s.GetProjectByID(ctx, project.ID)
	if err == nil {
		*project = *stored
	} else {
		project.Version = expectedVersion + 1
	}
	return nil
}

func replaceProjectManagedFiles(ctx context.Context, tx *sql.Tx, projectID uint64, files []ManagedFile) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM project_managed_files WHERE project_id = ?", projectID); err != nil {
		return err
	}
	for _, file := range files {
		_, err := tx.ExecContext(ctx, `INSERT INTO project_managed_files (project_id, base, path, content, mode)
			VALUES (?, ?, ?, ?, ?)`, projectID, file.Base, file.Path, file.Content, file.Mode)
		if err != nil {
			if isDuplicateError(err) {
				return ErrDuplicate
			}
			return err
		}
	}
	return nil
}

// GetProjectByID loads a project.
func (s *Store) GetProjectByID(ctx context.Context, id uint64) (*Project, error) {
	project, err := scanProject(s.DB.QueryRowContext(ctx, "SELECT "+projectColumns+" FROM projects WHERE id = ?", id))
	if err != nil {
		return nil, err
	}
	files, err := s.getProjectManagedFiles(ctx, id, false)
	if err != nil {
		return nil, err
	}
	project.ManagedFiles = files
	return project, nil
}

// GetProjectByContainerName loads a project by Docker name.
func (s *Store) GetProjectByContainerName(ctx context.Context, name string) (*Project, error) {
	project, err := scanProject(s.DB.QueryRowContext(ctx, "SELECT "+projectColumns+" FROM projects WHERE container_name = ?", name))
	if err != nil {
		return nil, err
	}
	files, err := s.getProjectManagedFiles(ctx, project.ID, false)
	if err != nil {
		return nil, err
	}
	project.ManagedFiles = files
	return project, nil
}

// GetProjectManagedFileContents loads complete file contents for internal use.
func (s *Store) GetProjectManagedFileContents(ctx context.Context, projectID uint64) ([]ManagedFile, error) {
	return s.getProjectManagedFiles(ctx, projectID, true)
}

func (s *Store) getProjectManagedFiles(ctx context.Context, projectID uint64, includeContent bool) ([]ManagedFile, error) {
	query := "SELECT base, path, mode, OCTET_LENGTH(content), updated_at FROM project_managed_files WHERE project_id = ? ORDER BY base, path, id"
	if includeContent {
		query = "SELECT base, path, content, mode, OCTET_LENGTH(content), updated_at FROM project_managed_files WHERE project_id = ? ORDER BY base, path, id"
	}
	rows, err := s.DB.QueryContext(ctx, query, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := make([]ManagedFile, 0)
	for rows.Next() {
		file := ManagedFile{HasContent: true}
		if includeContent {
			if err := rows.Scan(&file.Base, &file.Path, &file.Content, &file.Mode, &file.Size, &file.UpdatedAt); err != nil {
				return nil, err
			}
		} else if err := rows.Scan(&file.Base, &file.Path, &file.Mode, &file.Size, &file.UpdatedAt); err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, rows.Err()
}

// ListProjects loads all projects ordered by display name.
func (s *Store) ListProjects(ctx context.Context) ([]Project, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+projectColumns+" FROM projects ORDER BY name, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var projects []Project
	for rows.Next() {
		project, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		projects = append(projects, *project)
	}
	return projects, rows.Err()
}

// DeleteProject removes a project row without touching its container.
func (s *Store) DeleteProject(ctx context.Context, id uint64) error {
	result, err := s.DB.ExecContext(ctx, "DELETE FROM projects WHERE id = ?", id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// ManagedProjectUsingWorkspacePath finds another managed project sharing a workspace.
func (s *Store) ManagedProjectUsingWorkspacePath(ctx context.Context, workspacePath string, excludeID uint64) (*Project, error) {
	clean := strings.TrimRight(workspacePath, "/")
	project, err := scanProject(s.DB.QueryRowContext(ctx,
		"SELECT "+projectColumns+" FROM projects WHERE mode = ? AND (workspace_path = ? OR workspace_path = ?) AND id <> ? LIMIT 1",
		ModeManaged, clean, clean+"/", excludeID))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return project, err
}

// CountProjects returns the total project count.
func (s *Store) CountProjects(ctx context.Context) (int64, error) {
	var count int64
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM projects").Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}
