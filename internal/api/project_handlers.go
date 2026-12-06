package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"docker-ops-tool/internal/database"
	"docker-ops-tool/internal/docker"
	"docker-ops-tool/internal/jobs"
	"docker-ops-tool/internal/projects"

	"github.com/gin-gonic/gin"
)

func projectListOptions(c *gin.Context) (projects.ListOptions, bool) {
	page, size, ok := pageOptions(c, 20)
	if !ok {
		return projects.ListOptions{}, false
	}
	return projects.ListOptions{
		Page: page, PageSize: size,
		Query: c.Query("q"), Status: c.Query("status"), Env: c.Query("env"),
	}, true
}

func (s *Server) handleListProjects(c *gin.Context) {
	options, ok := projectListOptions(c)
	if !ok {
		return
	}
	page, err := s.projects.List(c.Request.Context(), options)
	if err != nil {
		abortAPI(c, http.StatusInternalServerError, "list_projects_failed", "读取项目失败", nil)
		return
	}
	c.JSON(http.StatusOK, page)
}

func (s *Server) handleGetProject(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	view, err := s.projects.Get(c.Request.Context(), id)
	if err != nil {
		abortAPI(c, http.StatusNotFound, "project_not_found", "项目不存在", nil)
		return
	}
	c.JSON(http.StatusOK, view)
}

func (s *Server) handleEditProject(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	project, err := s.projects.EditProject(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			abortAPI(c, http.StatusNotFound, "project_not_found", "项目不存在", nil)
			return
		}
		abortAPI(c, http.StatusInternalServerError, "edit_project_failed", "读取项目编辑配置失败", nil)
		return
	}
	project.ManagedFiles = projects.MaskManagedFiles(project.ManagedFiles)
	c.JSON(http.StatusOK, gin.H{"project": project})
}

func (s *Server) handleProjectCopyPreview(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	preview, err := s.projects.CopyPreview(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			abortAPI(c, http.StatusNotFound, "project_not_found", "项目不存在", nil)
			return
		}
		abortAPI(c, http.StatusInternalServerError, "copy_preview_failed", "读取复制配置失败", nil)
		return
	}
	c.JSON(http.StatusOK, preview)
}

func (s *Server) handleCreateProject(c *gin.Context) {
	var project database.Project
	if !bindJSON(c, &project) {
		return
	}
	project.ID = 0
	project.Version = 0
	if !auditEntry(c, s, nil, "", "project.create", "requested container="+project.ContainerName) {
		return
	}
	created, err := s.projects.Create(c.Request.Context(), &project)
	if err != nil {
		auditResult(c, s, nil, "", "project.create", "failed", err.Error(), nil)
		writeProjectError(c, err)
		return
	}
	auditResult(c, s, &created.ID, created.Name, "project.create", "success", "", nil)
	c.JSON(http.StatusCreated, gin.H{"project": projects.MaskProject(created)})
}

func (s *Server) handleUpdateProject(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	var project database.Project
	if !bindJSON(c, &project) {
		return
	}
	project.ID = id
	if project.Version == 0 {
		abortAPI(c, http.StatusBadRequest, "missing_version", "更新项目必须携带 version", nil)
		return
	}
	expected := project.Version
	if !auditEntry(c, s, &id, project.Name, "project.update", "requested") {
		return
	}
	updated, err := s.projects.Update(c.Request.Context(), &project, expected)
	if err != nil {
		auditResult(c, s, &id, project.Name, "project.update", "failed", err.Error(), nil)
		writeProjectError(c, err)
		return
	}
	auditResult(c, s, &id, updated.Name, "project.update", "success", "", nil)
	c.JSON(http.StatusOK, gin.H{"project": projects.MaskProject(updated)})
}

func (s *Server) handleProjectManagedFiles(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	files, err := s.projects.ManagedFiles(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			abortAPI(c, http.StatusNotFound, "project_not_found", "项目不存在", nil)
			return
		}
		abortAPI(c, http.StatusInternalServerError, "managed_files_failed", "读取托管文件失败", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": files})
}

func (s *Server) handleDeleteProject(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	project, err := s.projects.GetProject(c.Request.Context(), id)
	if err != nil {
		abortAPI(c, http.StatusNotFound, "project_not_found", "项目不存在", nil)
		return
	}
	deleteContainer := queryBool(c, "deleteContainer")
	if !auditEntry(c, s, &id, project.Name, "project.delete", "deleteContainer="+strconv.FormatBool(deleteContainer)) {
		return
	}
	if err := s.projects.Delete(c.Request.Context(), id, deleteContainer); err != nil {
		auditResult(c, s, &id, project.Name, "project.delete", "failed", err.Error(), nil)
		writeProjectError(c, err)
		return
	}
	auditResult(c, s, &id, project.Name, "project.delete", "success", "", nil)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) handleStartProject(c *gin.Context) {
	s.handleProjectAction(c, "start")
}

func (s *Server) handleStopProject(c *gin.Context) {
	s.handleProjectAction(c, "stop")
}

func (s *Server) handleRestartProject(c *gin.Context) {
	s.handleProjectAction(c, "restart")
}

func (s *Server) handleProjectAction(c *gin.Context, action string) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	project, err := s.projects.GetProject(c.Request.Context(), id)
	if err != nil {
		abortAPI(c, http.StatusNotFound, "project_not_found", "项目不存在", nil)
		return
	}
	if !auditEntry(c, s, &id, project.Name, "project."+action, "requested") {
		return
	}
	switch action {
	case "start":
		err = s.projects.Start(c.Request.Context(), id)
	case "stop":
		err = s.projects.Stop(c.Request.Context(), id)
	case "restart":
		err = s.projects.Restart(c.Request.Context(), id)
	}
	if err != nil {
		auditResult(c, s, &id, project.Name, "project."+action, "failed", err.Error(), nil)
		writeProjectError(c, err)
		return
	}
	auditResult(c, s, &id, project.Name, "project."+action, "success", "", nil)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

type batchRequest struct {
	Action     string   `json:"action"`
	ProjectIDs []uint64 `json:"projectIds"`
}

func (s *Server) handleBatch(c *gin.Context) {
	var request batchRequest
	if !bindJSON(c, &request) {
		return
	}
	if request.Action != "start" && request.Action != "stop" && request.Action != "restart" {
		abortAPI(c, http.StatusBadRequest, "invalid_action", "批量操作只支持 start、stop、restart", nil)
		return
	}
	if len(request.ProjectIDs) == 0 || len(request.ProjectIDs) > 100 {
		abortAPI(c, http.StatusBadRequest, "invalid_projects", "项目数量必须在 1-100 之间", nil)
		return
	}
	user := currentUser(c)
	if user == nil {
		abortAPI(c, http.StatusUnauthorized, "unauthorized", "请先登录", nil)
		return
	}
	if !auditEntry(c, s, nil, "", "project.batch", "action="+request.Action+" count="+strconv.Itoa(len(request.ProjectIDs))) {
		return
	}
	input, err := json.Marshal(request.ProjectIDs)
	if err != nil {
		auditResult(c, s, nil, "", "project.batch", "failed", err.Error(), nil)
		abortAPI(c, http.StatusInternalServerError, "job_input_failed", "生成任务参数失败", nil)
		return
	}
	actionText := map[string]string{"start": "启动", "stop": "停止", "restart": "重启"}[request.Action]
	job := &database.Job{
		OperatorUserID: &user.ID, OperatorUsername: user.Username,
		Type: "batch_" + request.Action, Status: database.JobQueued,
		Summary: "批量" + actionText, Input: input, OperatorIP: clientIP(c),
	}
	if err := s.store.CreateJob(c.Request.Context(), job); err != nil {
		auditResult(c, s, nil, "", "project.batch", "failed", err.Error(), nil)
		abortAPI(c, http.StatusInternalServerError, "job_create_failed", "创建任务失败", nil)
		return
	}
	ids := append([]uint64(nil), request.ProjectIDs...)
	task := &jobs.Task{
		Job: job,
		Run: func(ctx context.Context, current *database.Job, logf func(string, ...any)) ([]byte, error) {
			results := s.projects.Batch(ctx, ids, request.Action)
			data, err := json.Marshal(results)
			if err != nil {
				return nil, err
			}
			for _, result := range results {
				if result.Status != "success" {
					return data, errors.New("部分项目操作失败，详情见任务结果")
				}
			}
			return data, nil
		},
	}
	if err := s.jobs.Enqueue(task); err != nil {
		auditResult(c, s, nil, "", "project.batch", "failed", err.Error(), &job.ID)
		abortAPI(c, http.StatusServiceUnavailable, "queue_full", "任务队列已满", nil)
		return
	}
	auditResult(c, s, nil, "", "project.batch", "success", "job="+strconv.FormatUint(job.ID, 10), &job.ID)
	c.JSON(http.StatusAccepted, gin.H{"jobId": job.ID})
}

func (s *Server) handleDeployProject(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	user := currentUser(c)
	if user == nil {
		abortAPI(c, http.StatusUnauthorized, "unauthorized", "请先登录", nil)
		return
	}
	if user.Role == database.RoleOperator && !s.cfg.OperatorCanDeploy {
		abortAPI(c, http.StatusForbidden, "forbidden", "当前配置不允许普通用户更新部署", nil)
		return
	}
	var request projects.DeployRequest
	if !bindJSON(c, &request) {
		return
	}
	if request.Version == 0 {
		abortAPI(c, http.StatusBadRequest, "missing_version", "部署必须携带 version", nil)
		return
	}
	project, err := s.projects.GetProject(c.Request.Context(), id)
	if err != nil {
		abortAPI(c, http.StatusNotFound, "project_not_found", "项目不存在", nil)
		return
	}
	if !auditEntry(c, s, &id, project.Name, "project.deploy", "requested version="+strconv.FormatUint(uint64(request.Version), 10)) {
		return
	}
	job, snapshot, release, err := s.projects.PrepareDeploy(c.Request.Context(), id, request, user.ID, user.Username, clientIP(c), user.Role == database.RoleAdmin)
	if err != nil {
		auditResult(c, s, &id, project.Name, "project.deploy", "failed", err.Error(), nil)
		writeProjectError(c, err)
		return
	}
	task := &jobs.Task{
		Job: job,
		Run: func(ctx context.Context, current *database.Job, logf func(string, ...any)) ([]byte, error) {
			logf("任务 %d 开始，项目 %s", current.ID, snapshot.Project.Name)
			result, runErr := s.projects.RunDeploy(ctx, current, snapshot, func(format string, args ...any) {
				logf(format, args...)
			})
			if runErr != nil {
				if deployResult, ok := projects.DeployErrorResult(runErr); ok {
					return deployResult, runErr
				}
				return result, runErr
			}
			return result, nil
		},
		Release: release,
	}
	if err := s.jobs.Enqueue(task); err != nil {
		auditResult(c, s, &id, project.Name, "project.deploy", "failed", err.Error(), &job.ID)
		abortAPI(c, http.StatusServiceUnavailable, "queue_full", "任务队列已满", nil)
		return
	}
	auditResult(c, s, &id, project.Name, "project.deploy", "success", "job="+strconv.FormatUint(job.ID, 10), &job.ID)
	c.JSON(http.StatusAccepted, gin.H{"jobId": job.ID})
}

func (s *Server) handleProjectLogs(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	tail := queryInt(c, "tail", 200)
	logText, err := s.projects.Logs(c.Request.Context(), id, tail, queryBool(c, "timestamps"))
	if err != nil {
		writeProjectError(c, err)
		return
	}
	c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(logText))
}

type discoverItem struct {
	Name                    string               `json:"name"`
	Image                   string               `json:"image"`
	State                   string               `json:"state"`
	Status                  string               `json:"status"`
	Ports                   []docker.PortBinding `json:"ports"`
	ComposeProject          string               `json:"composeProject,omitempty"`
	Recommended             bool                 `json:"recommended"`
	WorkspacePath           string               `json:"workspacePath,omitempty"`
	WorkspacePathCandidates []string             `json:"workspacePathCandidates"`
	Warnings                []string             `json:"warnings,omitempty"`
	ProjectID               *uint64              `json:"projectId,omitempty"`
}

func (s *Server) handleDiscoverContainers(c *gin.Context) {
	all := queryBool(c, "all")
	containers, err := s.docker.ListContainers(c.Request.Context(), all)
	if err != nil {
		abortAPI(c, http.StatusServiceUnavailable, "docker_unavailable", "Docker 不可用", gin.H{"reason": err.Error()})
		return
	}
	query := strings.ToLower(strings.TrimSpace(c.Query("q")))
	existing, err := s.store.ListProjects(c.Request.Context())
	if err != nil {
		abortAPI(c, http.StatusInternalServerError, "list_projects_failed", "读取已纳管项目失败", nil)
		return
	}
	managed := make(map[string]uint64, len(existing))
	for _, project := range existing {
		managed[project.ContainerName] = project.ID
	}
	filtered := make([]docker.Container, 0, len(containers))
	for _, item := range containers {
		if query != "" && !strings.Contains(strings.ToLower(item.Name), query) && !strings.Contains(strings.ToLower(item.Image), query) {
			continue
		}
		filtered = append(filtered, item)
	}
	found := make([]*discoverItem, len(filtered))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for index := range filtered {
		index := index
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			container, err := s.docker.Inspect(c.Request.Context(), filtered[index].Name)
			if err != nil {
				return
			}
			discover := discoverItem{
				Name: container.Name, Image: container.Image, State: container.State, Status: container.Status,
				Ports: container.Ports, ComposeProject: container.ComposeProject,
				WorkspacePathCandidates: []string{},
			}
			if projectID, ok := managed[container.Name]; ok {
				id := projectID
				discover.ProjectID = &id
			}
			for _, mount := range container.Mounts {
				if mount.Type != "bind" {
					continue
				}
				if _, err := s.projects.Paths().ResolveHostPath(mount.Source, false); err == nil {
					discover.WorkspacePathCandidates = append(discover.WorkspacePathCandidates, mount.Source)
					if discover.WorkspacePath == "" {
						discover.WorkspacePath = mount.Source
					}
				}
			}
			discover.Recommended = discover.WorkspacePath != "" || strings.HasSuffix(container.Name, "-dev") || strings.HasSuffix(container.Name, "-test") || container.ComposeProject != ""
			if container.ComposeProject != "" {
				discover.Warnings = append(discover.Warnings, "compose 容器建议使用“仅接管”模式")
			}
			if container.NetworkMode != "" && container.NetworkMode != "bridge" && container.NetworkMode != "default" {
				discover.Warnings = append(discover.Warnings, "自定义 network 模式 "+container.NetworkMode+" 暂不支持自动重建")
			}
			if container.User != "" {
				discover.Warnings = append(discover.Warnings, "容器用户 "+container.User+" 暂不支持自动重建")
			}
			if container.Privileged {
				discover.Warnings = append(discover.Warnings, "特权容器暂不支持自动重建")
			}
			if len(container.CapAdd) > 0 || len(container.Devices) > 0 || container.Memory > 0 || container.NanoCPUs > 0 {
				discover.Warnings = append(discover.Warnings, "capabilities、devices 或资源限制暂不支持自动重建")
			}
			found[index] = &discover
		}()
	}
	wg.Wait()
	items := make([]discoverItem, 0, len(filtered))
	for _, discover := range found {
		if discover != nil {
			items = append(items, *discover)
		}
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

type adoptRequest struct {
	Name          string `json:"name"`
	WorkspacePath string `json:"workspacePath"`
	CodePath      string `json:"codePath"`
	Mode          string `json:"mode"`
	Runtime       string `json:"runtime"`
	Env           string `json:"env"`
	GitURL        string `json:"gitUrl"`
	GitBranch     string `json:"gitBranch"`
	GitRemote     string `json:"gitRemote"`
	GitEnabled    bool   `json:"gitEnabled"`
	WorkingDir    string `json:"workingDir"`
}

func (s *Server) handleAdoptContainer(c *gin.Context) {
	name := c.Param("name")
	container, err := s.docker.Inspect(c.Request.Context(), name)
	if err != nil {
		abortAPI(c, http.StatusNotFound, "container_not_found", "容器不存在", nil)
		return
	}
	var request adoptRequest
	if !bindJSON(c, &request) {
		return
	}
	mode := request.Mode
	if mode == "" {
		mode = database.ModeObserved
	}
	if mode != database.ModeObserved && mode != database.ModeManaged {
		abortAPI(c, http.StatusBadRequest, "invalid_mode", "mode 必须是 observed 或 managed", nil)
		return
	}
	workspacePath := request.WorkspacePath
	if workspacePath == "" {
		for _, mount := range container.Mounts {
			if mount.Type == "bind" {
				if _, err := s.projects.Paths().ResolveHostPath(mount.Source, false); err == nil {
					workspacePath = mount.Source
					break
				}
			}
		}
	}
	if workspacePath != "" {
		resolvedWorkspace, err := s.projects.Paths().ResolveHostPath(workspacePath, false)
		if err != nil {
			abortAPI(c, http.StatusBadRequest, "invalid_workspace_path", "工作区目录不在允许范围内", gin.H{"reason": err.Error()})
			return
		}
		workspacePath = resolvedWorkspace
	}
	if request.GitEnabled && workspacePath == "" {
		abortAPI(c, http.StatusBadRequest, "workspace_required", "启用 Git 时必须选择工作区目录", nil)
		return
	}
	codePath := firstNonEmpty(request.CodePath, ".")
	_, err = s.projects.Paths().ResolveProjectPaths(workspacePath, codePath, true, true)
	if err != nil {
		abortAPI(c, http.StatusBadRequest, "invalid_code_path", "代码目录无效", gin.H{"reason": err.Error()})
		return
	}
	runtimeName := request.Runtime
	if runtimeName == "" {
		runtimeName = "custom"
	}
	displayName := request.Name
	if displayName == "" {
		displayName = container.Name
	}
	envVars := envSliceToMap(container.Env)
	project := &database.Project{
		Name: displayName, ContainerName: container.Name, Env: firstNonEmpty(request.Env, "dev"),
		Mode: mode, Runtime: runtimeName, ImageMode: database.ImageModeLocal, ImageRepo: container.Image,
		GitEnabled: request.GitEnabled, GitURL: request.GitURL, GitBranch: firstNonEmpty(request.GitBranch, "dev"),
		GitRemote: firstNonEmpty(request.GitRemote, "origin"), WorkspacePath: workspacePath, CodePath: codePath,
		WorkingDir:    firstNonEmpty(request.WorkingDir, container.WorkingDir),
		RestartPolicy: firstNonEmpty(container.RestartPolicy, "always"), Ports: []database.Port{},
		EnvVars: envVars, SecretEnvKeys: envKeys(envVars), Volumes: []database.Volume{},
		PrepareDirs: []database.PrepareDir{},
	}
	for _, port := range container.Ports {
		if port.HostPort < 1 || port.ContainerPort < 1 {
			continue
		}
		project.Ports = append(project.Ports, database.Port{Host: port.HostPort, Container: port.ContainerPort, Protocol: port.Protocol, HostIP: port.HostIP})
	}
	if mode == database.ModeManaged {
		var unsupported []string
		for _, mount := range container.Mounts {
			volume := database.Volume{Target: mount.Destination, ReadOnly: !mount.ReadWrite}
			switch mount.Type {
			case "volume":
				volume.Source = mount.Name
				volume.SourceType = "volume"
			case "bind":
				sourceType, source, classifyErr := s.projects.Paths().ClassifyBindSource(workspacePath, codePath, mount.Source)
				if classifyErr != nil {
					unsupported = append(unsupported, mount.Source+" -> "+mount.Destination)
					continue
				}
				volume.Source = source
				volume.SourceType = sourceType
			default:
				unsupported = append(unsupported, mount.Type+" "+mount.Source+" -> "+mount.Destination)
				continue
			}
			project.Volumes = append(project.Volumes, volume)
		}
		if len(unsupported) > 0 {
			abortAPI(c, http.StatusBadRequest, "unsupported_mounts", "存在无法纳管的挂载，请先加入 OPS_ALLOWED_HOST_PATHS 或改用 observed 模式", gin.H{"mounts": unsupported})
			return
		}
	}
	if mode == database.ModeObserved {
		project.ImageRepo = container.Image
		project.ImageTag = ""
	}
	if !auditEntry(c, s, nil, "", "container.adopt", "container="+container.Name+" mode="+mode) {
		return
	}
	created, err := s.projects.Create(c.Request.Context(), project)
	if err != nil {
		auditResult(c, s, nil, "", "container.adopt", "failed", err.Error(), nil)
		writeProjectError(c, err)
		return
	}
	auditResult(c, s, &created.ID, created.Name, "container.adopt", "success", "", nil)
	c.JSON(http.StatusCreated, gin.H{"project": projects.MaskProject(created)})
}

func writeProjectError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, database.ErrNotFound):
		abortAPI(c, http.StatusNotFound, "project_not_found", "项目不存在", nil)
	case errors.Is(err, docker.ErrNotFound):
		abortAPI(c, http.StatusNotFound, "container_not_found", "容器不存在", nil)
	case errors.Is(err, database.ErrVersionConflict):
		abortAPI(c, http.StatusConflict, "version_conflict", "项目已被修改，请刷新后重试", nil)
	case errors.Is(err, database.ErrDuplicate):
		abortAPI(c, http.StatusConflict, "duplicate", "项目容器名或目录与现有项目冲突", nil)
	case errors.Is(err, projects.ErrBusy):
		abortAPI(c, http.StatusConflict, "busy", "项目正在执行其他操作", nil)
	case errors.Is(err, projects.ErrObserved):
		abortAPI(c, http.StatusForbidden, "observed_project", "仅接管项目不能执行重建或部署", nil)
	case errors.Is(err, projects.ErrConflict):
		abortAPI(c, http.StatusConflict, "container_conflict", "同名容器不属于当前项目", nil)
	case errors.Is(err, projects.ErrBackupsExist):
		abortAPI(c, http.StatusConflict, "backups_exist", "存在遗留备份容器，请人工处理后再删除", nil)
	default:
		message := strings.TrimSpace(err.Error())
		if message == "" || !containsCJK(message) {
			slog.Error("project operation failed", "error", err)
			message = "操作失败，请查看任务日志或服务日志"
		}
		abortAPI(c, http.StatusBadRequest, "operation_failed", message, nil)
	}
}

func containsCJK(value string) bool {
	for _, char := range value {
		if unicode.Is(unicode.Han, char) {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func envSliceToMap(values []string) map[string]string {
	result := make(map[string]string, len(values))
	for _, item := range values {
		key, value, ok := strings.Cut(item, "=")
		if !ok || key == "" {
			continue
		}
		result[key] = value
	}
	return result
}

func envKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
