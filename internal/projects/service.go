package projects

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"docker-ops-tool/internal/config"
	"docker-ops-tool/internal/database"
	"docker-ops-tool/internal/docker"
)

var (
	ErrBusy          = errors.New("project is busy")
	ErrObserved      = errors.New("observed projects cannot be rebuilt")
	ErrConflict      = errors.New("container is not owned by this project")
	ErrBackupsExist  = errors.New("backup containers exist")
	ErrAlreadyExists = errors.New("container already exists")
)

const (
	statsCacheTTL = 5 * time.Second
)

// LockSet serializes operations on the same project and host path.
type LockSet struct {
	mu       sync.Mutex
	projects map[uint64]bool
	paths    map[string]bool
}

// NewLockSet creates an empty lock set.
func NewLockSet() *LockSet {
	return &LockSet{projects: map[uint64]bool{}, paths: map[string]bool{}}
}

// TryProject attempts to reserve a project lock.
func (l *LockSet) TryProject(id uint64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.projects[id] {
		return false
	}
	l.projects[id] = true
	return true
}

// ReleaseProject releases a project lock.
func (l *LockSet) ReleaseProject(id uint64) {
	l.mu.Lock()
	delete(l.projects, id)
	l.mu.Unlock()
}

// ProjectBusy reports whether a project lock is held.
func (l *LockSet) ProjectBusy(id uint64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.projects[id]
}

// TryPath attempts to reserve a host-path lock.
func (l *LockSet) TryPath(path string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.paths[path] {
		return false
	}
	l.paths[path] = true
	return true
}

// ReleasePath releases a host-path lock.
func (l *LockSet) ReleasePath(path string) {
	l.mu.Lock()
	delete(l.paths, path)
	l.mu.Unlock()
}

// ListOptions filters the project list.
type ListOptions struct {
	Page     int
	PageSize int
	Query    string
	Status   string
	Env      string
}

// ListResult is the project page plus status counts for the query/env-filtered set.
type ListResult struct {
	Items    []View         `json:"items"`
	Total    int64          `json:"total"`
	Page     int            `json:"page"`
	PageSize int            `json:"pageSize"`
	Summary  map[string]int `json:"summary"`
}

// Service implements project lifecycle and deployment-facing operations.
type Service struct {
	cfg       *config.Config
	store     *database.Store
	docker    DockerAPI
	git       GitAPI
	paths     *PathGuard
	validator *Validator
	locks     *LockSet
	statsMu   sync.Mutex
	stats     map[string]docker.Stats
	statsAt   time.Time
	statsBusy bool
}

// NewService creates a project service.
func NewService(cfg *config.Config, store *database.Store, dockerAPI DockerAPI, gitAPI GitAPI, paths *PathGuard) *Service {
	service := &Service{cfg: cfg, store: store, docker: dockerAPI, git: gitAPI, paths: paths, locks: NewLockSet()}
	service.validator = NewValidator(cfg, paths, store, dockerAPI)
	service.maybeRefreshStats()
	return service
}

// Locks exposes the in-process lock set for job orchestration.
func (s *Service) Locks() *LockSet {
	return s.locks
}

// Paths exposes the resolved path guard for doctor and API suggestions.
func (s *Service) Paths() *PathGuard {
	return s.paths
}

// List returns project summaries aggregated with live Docker state.
func (s *Service) List(ctx context.Context, options ListOptions) (*ListResult, error) {
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	stats := s.statsSnapshot()
	containers, dockerErr := s.listContainers(ctx)

	// 先做不依赖 Docker 的过滤，避免无效 Inspect。
	query := strings.ToLower(strings.TrimSpace(options.Query))
	candidates := make([]*database.Project, 0, len(projects))
	for index := range projects {
		project := &projects[index]
		if options.Env != "" && project.Env != options.Env {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(project.Name), query) && !strings.Contains(strings.ToLower(project.ContainerName), query) {
			continue
		}
		candidates = append(candidates, project)
	}

	views := make([]View, len(candidates))
	for index, project := range candidates {
		views[index] = s.buildListView(project, containers[project.ContainerName], stats, dockerErr)
	}

	summary := map[string]int{}
	for _, view := range views {
		summary[view.Status]++
	}
	summary["total"] = len(views)

	filtered := make([]View, 0, len(views))
	for _, view := range views {
		if options.Status != "" && view.Status != options.Status {
			continue
		}
		filtered = append(filtered, view)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		left, right := statusPriority(filtered[i].Status), statusPriority(filtered[j].Status)
		if left != right {
			return left < right
		}
		return strings.ToLower(filtered[i].Name) < strings.ToLower(filtered[j].Name)
	})
	page, size := normalizePage(options.Page, options.PageSize)
	total := int64(len(filtered))
	start64 := int64(page-1) * int64(size)
	if start64 > int64(len(filtered)) {
		start64 = int64(len(filtered))
	}
	start := int(start64)
	end := start + size
	if end > len(filtered) {
		end = len(filtered)
	}
	return &ListResult{Items: filtered[start:end], Total: total, Page: page, PageSize: size, Summary: summary}, nil
}

func (s *Service) listContainers(ctx context.Context) (map[string]*docker.Container, error) {
	listCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	containers, err := s.docker.ListContainers(listCtx, true)
	if err != nil {
		return nil, err
	}
	result := make(map[string]*docker.Container, len(containers))
	for index := range containers {
		container := containers[index]
		result[container.Name] = &container
	}
	return result, nil
}

// Get returns one project with its secret values masked.
func (s *Service) Get(ctx context.Context, id uint64) (*View, error) {
	project, err := s.store.GetProjectByID(ctx, id)
	if err != nil {
		return nil, err
	}
	stats := s.statsSnapshot()
	view := s.buildView(ctx, project, stats, true)
	view.Project = MaskProject(project)
	busy, jobID, err := s.Busy(ctx, id)
	if err != nil {
		return nil, err
	}
	view.Busy = busy
	view.ActiveJobID = jobID
	return &view, nil
}

// EditProject returns the raw project for the admin-only edit form.
func (s *Service) EditProject(ctx context.Context, id uint64) (*database.Project, error) {
	return s.store.GetProjectByID(ctx, id)
}

// GetProject returns the raw project for internal callers.
func (s *Service) GetProject(ctx context.Context, id uint64) (*database.Project, error) {
	return s.store.GetProjectByID(ctx, id)
}

// Create validates and stores a new project.
func (s *Service) Create(ctx context.Context, project *database.Project) (*database.Project, error) {
	if err := prepareCreatedManagedFiles(project); err != nil {
		return nil, err
	}
	if err := s.validator.Validate(ctx, project); err != nil {
		return nil, err
	}
	if err := s.store.CreateProject(ctx, project); err != nil {
		return nil, err
	}
	return MaskProject(project), nil
}

// Update validates and stores a project using optimistic locking.
func (s *Service) Update(ctx context.Context, project *database.Project, expectedVersion uint32) (*database.Project, error) {
	managedFilesProvided := project.ManagedFiles != nil
	current, err := s.store.GetProjectByID(ctx, project.ID)
	if err != nil {
		return nil, err
	}
	if current.ContainerName != project.ContainerName {
		return nil, errors.New("容器名不能修改")
	}
	busy, _, err := s.Busy(ctx, project.ID)
	if err != nil {
		return nil, err
	}
	if busy {
		return nil, ErrBusy
	}
	files, err := s.managedFilesForUpdate(ctx, project, managedFilesProvided)
	if err != nil {
		return nil, err
	}
	project.ManagedFiles = files
	if err := s.validator.Validate(ctx, project); err != nil {
		return nil, err
	}
	if err := s.store.UpdateProject(ctx, project, expectedVersion); err != nil {
		return nil, err
	}
	return MaskProject(project), nil
}

// Delete removes a project, optionally deleting its platform-owned container.
func (s *Service) Delete(ctx context.Context, id uint64, deleteContainer bool) error {
	project, err := s.store.GetProjectByID(ctx, id)
	if err != nil {
		return err
	}
	busy, _, err := s.Busy(ctx, id)
	if err != nil {
		return err
	}
	if busy {
		return ErrBusy
	}
	if deleteContainer {
		if project.Mode == database.ModeObserved {
			return ErrObserved
		}
		if !s.locks.TryProject(id) {
			return ErrBusy
		}
		defer s.locks.ReleaseProject(id)
		container, err := s.docker.Inspect(ctx, project.ContainerName)
		if err == nil {
			labelID := container.Labels[docker.LabelProjectID]
			if labelID != strconv.FormatUint(project.ID, 10) {
				return ErrConflict
			}
			backups, err := s.backupContainers(ctx, project.ContainerName)
			if err != nil {
				return err
			}
			if len(backups) > 0 {
				return fmt.Errorf("%w: %s", ErrBackupsExist, strings.Join(backups, ", "))
			}
			if err := s.docker.Stop(ctx, project.ContainerName, s.cfg.ContainerStopTimeout); err != nil {
				return err
			}
			if err := s.docker.Remove(ctx, project.ContainerName, false); err != nil {
				return err
			}
		} else if !errors.Is(err, docker.ErrNotFound) {
			return err
		}
	}
	return s.store.DeleteProject(ctx, id)
}

// Start starts or recreates a managed container without syncing Git.
func (s *Service) Start(ctx context.Context, id uint64) error {
	project, err := s.store.GetProjectByID(ctx, id)
	if err != nil {
		return err
	}
	if !s.locks.TryProject(id) {
		return ErrBusy
	}
	defer s.locks.ReleaseProject(id)

	inspectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	container, inspectErr := s.docker.Inspect(inspectCtx, project.ContainerName)
	cancel()
	if inspectErr == nil {
		if project.Mode == database.ModeManaged && !containerOwned(container, project) {
			return ErrConflict
		}
		if container.State == "running" {
			return nil
		}
		if err := s.docker.Start(ctx, project.ContainerName); err != nil {
			return err
		}
		return s.waitStable(ctx, project.ContainerName, container.RestartCount)
	}
	if !errors.Is(inspectErr, docker.ErrNotFound) {
		return inspectErr
	}
	if project.Mode == database.ModeObserved {
		return fmt.Errorf("容器不存在（仅接管项目不会自动创建）: %w", docker.ErrNotFound)
	}
	if err := s.loadManagedFiles(ctx, project); err != nil {
		return err
	}
	if err := s.validator.Validate(ctx, project); err != nil {
		return err
	}
	if err := s.applyProjectResources(project, func(format string, args ...any) {}); err != nil {
		return err
	}
	if err := s.verifyVolumeSources(project); err != nil {
		return err
	}
	image := project.ImageReference()
	exists, err := s.docker.ImageExists(ctx, image)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("本地镜像 %s 不存在，请先更新部署", image)
	}
	if err := s.checkRuntimePortConflicts(ctx, project); err != nil {
		return err
	}
	spec, err := s.buildCreateSpec(project, "start")
	if err != nil {
		return err
	}
	if err := s.docker.CreateContainer(ctx, spec); err != nil {
		return err
	}
	if err := s.docker.Start(ctx, project.ContainerName); err != nil {
		removeErr := s.docker.Remove(context.Background(), project.ContainerName, true)
		if removeErr != nil {
			return errors.Join(err, fmt.Errorf("清理失败容器失败: %w", removeErr))
		}
		return err
	}
	if err := s.waitStable(ctx, project.ContainerName, 0); err != nil {
		removeErr := s.docker.Remove(context.Background(), project.ContainerName, true)
		if removeErr != nil {
			return errors.Join(err, fmt.Errorf("清理不稳定容器失败: %w", removeErr))
		}
		return err
	}
	return nil
}

// Stop stops a container. Missing or stopped containers are idempotent.
func (s *Service) Stop(ctx context.Context, id uint64) error {
	project, err := s.store.GetProjectByID(ctx, id)
	if err != nil {
		return err
	}
	if !s.locks.TryProject(id) {
		return ErrBusy
	}
	defer s.locks.ReleaseProject(id)
	container, err := s.docker.Inspect(ctx, project.ContainerName)
	if errors.Is(err, docker.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if project.Mode == database.ModeManaged && !containerOwned(container, project) {
		return ErrConflict
	}
	if container.State != "running" && container.State != "restarting" && container.State != "paused" {
		return nil
	}
	return s.docker.Stop(ctx, project.ContainerName, s.cfg.ContainerStopTimeout)
}

// Restart restarts an existing container.
func (s *Service) Restart(ctx context.Context, id uint64) error {
	project, err := s.store.GetProjectByID(ctx, id)
	if err != nil {
		return err
	}
	if !s.locks.TryProject(id) {
		return ErrBusy
	}
	defer s.locks.ReleaseProject(id)
	container, err := s.docker.Inspect(ctx, project.ContainerName)
	if errors.Is(err, docker.ErrNotFound) {
		return fmt.Errorf("容器不存在: %w", docker.ErrNotFound)
	}
	if err != nil {
		return err
	}
	if project.Mode == database.ModeManaged && !containerOwned(container, project) {
		return ErrConflict
	}
	if err := s.docker.Restart(ctx, project.ContainerName, s.cfg.ContainerStopTimeout); err != nil {
		return err
	}
	return s.waitStable(ctx, project.ContainerName, container.RestartCount)
}

// Batch runs start/stop/restart for many projects with a concurrency limit.
func (s *Service) Batch(ctx context.Context, ids []uint64, action string) []BatchResult {
	results := make([]BatchResult, len(ids))
	sem := make(chan struct{}, s.cfg.BatchConcurrency)
	var wg sync.WaitGroup
	for index, id := range ids {
		index, id := index, id
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			project, err := s.store.GetProjectByID(ctx, id)
			result := BatchResult{ProjectID: id, Status: "failed"}
			if err == nil {
				result.ProjectName = project.Name
				switch action {
				case "start":
					err = s.Start(ctx, id)
				case "stop":
					err = s.Stop(ctx, id)
				case "restart":
					err = s.Restart(ctx, id)
				default:
					err = errors.New("unsupported batch action")
				}
			}
			if err == nil {
				result.Status = "success"
			} else {
				result.Message = err.Error()
			}
			results[index] = result
		}()
	}
	wg.Wait()
	return results
}

// Busy reports lock state and the active job, if any.
func (s *Service) Busy(ctx context.Context, id uint64) (bool, *uint64, error) {
	if s.locks.ProjectBusy(id) {
		return true, nil, nil
	}
	job, err := s.store.FindActiveJob(ctx, id)
	if err != nil {
		return false, nil, err
	}
	if job != nil {
		return true, &job.ID, nil
	}
	return false, nil, nil
}

// Logs returns a bounded container log snapshot.
func (s *Service) Logs(ctx context.Context, id uint64, tail int, timestamps bool) (string, error) {
	project, err := s.store.GetProjectByID(ctx, id)
	if err != nil {
		return "", err
	}
	container, err := s.docker.Inspect(ctx, project.ContainerName)
	if err != nil {
		return "", err
	}
	if project.Mode == database.ModeManaged && !containerOwned(container, project) {
		return "", ErrConflict
	}
	return s.docker.Logs(ctx, project.ContainerName, tail, timestamps)
}

// PrepareDirs creates all configured directories and applies their modes.
func (s *Service) PrepareDirs(project *database.Project) error {
	return s.prepareDirs(project)
}

func (s *Service) prepareDirs(project *database.Project) error {
	for _, dir := range project.PrepareDirs {
		if _, err := s.paths.PrepareDir(project.WorkspacePath, project.CodePath, dir); err != nil {
			return fmt.Errorf("准备目录 %s:%s: %w", dir.Base, dir.Path, err)
		}
	}
	return nil
}

func (s *Service) applyProjectResources(project *database.Project, logf func(string, ...any)) error {
	if err := s.prepareDirs(project); err != nil {
		return err
	}
	return s.writeManagedFiles(project, logf)
}

func (s *Service) verifyVolumeSources(project *database.Project) error {
	for _, volume := range project.Volumes {
		if _, err := s.paths.ResolveVolumeSource(project.WorkspacePath, project.CodePath, volume, false); err != nil {
			return fmt.Errorf("挂载 %s: %w", volume.Source, err)
		}
	}
	return nil
}

func (s *Service) buildCreateSpec(project *database.Project, jobLabel string) (docker.CreateSpec, error) {
	mounts := make([]docker.CreateMount, 0, len(project.Volumes))
	for _, volume := range project.Volumes {
		source, err := s.paths.ResolveVolumeSource(project.WorkspacePath, project.CodePath, volume, false)
		if err != nil {
			return docker.CreateSpec{}, err
		}
		mountType := "bind"
		if normalizeVolumeSource(volume.SourceType) == database.VolumeSourceVolume {
			mountType = "volume"
		}
		mounts = append(mounts, docker.CreateMount{Type: mountType, Source: source, Target: volume.Target, ReadOnly: volume.ReadOnly})
	}
	ports := make([]docker.PortBinding, 0, len(project.Ports))
	for _, port := range project.Ports {
		ports = append(ports, docker.PortBinding{HostIP: port.HostIP, HostPort: port.Host, ContainerPort: port.Container, Protocol: port.Protocol})
	}
	labels := map[string]string{
		docker.LabelManaged:        "true",
		docker.LabelProjectID:      strconv.FormatUint(project.ID, 10),
		docker.LabelProjectVersion: strconv.FormatUint(uint64(project.Version), 10),
		docker.LabelJobID:          jobLabel,
	}
	return docker.CreateSpec{
		Name:          project.ContainerName,
		Image:         project.ImageReference(),
		RestartPolicy: project.RestartPolicy,
		Labels:        labels,
		Env:           project.EnvVars,
		Ports:         ports,
		Volumes:       mounts,
		WorkingDir:    project.WorkingDir,
	}, nil
}

func (s *Service) waitStable(ctx context.Context, name string, baselineRestarts int) error {
	timer := time.NewTimer(time.Duration(s.cfg.DeployStableSeconds) * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}
	container, err := s.docker.Inspect(ctx, name)
	if err != nil {
		return err
	}
	if container.State != "running" {
		return fmt.Errorf("容器启动后状态为 %s", container.State)
	}
	if container.RestartCount > baselineRestarts {
		return fmt.Errorf("容器启动期间重启了 %d 次", container.RestartCount-baselineRestarts)
	}
	if container.Health == "unhealthy" {
		return errors.New("容器健康检查未通过")
	}
	if container.Health == "starting" {
		deadline := time.Now().Add(s.cfg.DeployHealthTimeout)
		for time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
			container, err = s.docker.Inspect(ctx, name)
			if err != nil {
				return err
			}
			if container.Health == "healthy" || container.Health == "" {
				return nil
			}
			if container.Health == "unhealthy" || container.State != "running" {
				return errors.New("容器健康检查失败")
			}
		}
		return errors.New("容器健康检查在超时前未变为健康状态")
	}
	return nil
}

func (s *Service) buildView(ctx context.Context, project *database.Project, stats map[string]docker.Stats, detail bool) View {
	view := View{
		ID: project.ID, Name: project.Name, ContainerName: project.ContainerName, Env: project.Env,
		Mode: project.Mode, Runtime: project.Runtime, Image: project.ImageReference(), ImageMode: project.ImageMode,
		Version: project.Version, Status: StatusUnknown, CreatedAt: project.CreatedAt, UpdatedAt: project.UpdatedAt,
		Ports: projectPortBindings(project.Ports),
	}
	if s.locks.ProjectBusy(project.ID) {
		view.Busy = true
	}
	inspectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	container, err := s.docker.Inspect(inspectCtx, project.ContainerName)
	cancel()
	if err != nil {
		if errors.Is(err, docker.ErrNotFound) {
			view.Status = StatusMissing
			return view
		}
		view.Status = StatusUnknown
		view.Error = "Docker 状态读取失败"
		return view
	}
	view.ContainerID = container.ID
	if len(container.Ports) > 0 {
		view.Ports = container.Ports
	}
	view.RestartCount = container.RestartCount
	view.Health = container.Health
	if !container.StartedAt.IsZero() {
		startedAt := container.StartedAt
		view.StartedAt = &startedAt
	}
	if project.Mode == database.ModeManaged && !containerOwned(container, project) {
		view.Status = StatusConflict
		view.Drift = append(view.Drift, "container label does not match project")
		return view
	}
	view.Status = containerStatus(container)
	if stat, ok := stats[project.ContainerName]; ok {
		view.CPUPerc = stat.CPUPerc
		view.MemUsage = stat.MemUsage
	}
	if detail && project.Mode == database.ModeManaged {
		view.Drift = s.specDrift(ctx, project, container)
	}
	return view
}

// buildListView uses one docker ps snapshot for the whole list. It avoids one
// docker inspect per project, which was the main cause of slow refreshes.
func (s *Service) buildListView(project *database.Project, container *docker.Container, stats map[string]docker.Stats, dockerErr error) View {
	view := View{
		ID: project.ID, Name: project.Name, ContainerName: project.ContainerName, Env: project.Env,
		Mode: project.Mode, Runtime: project.Runtime, Image: project.ImageReference(), ImageMode: project.ImageMode,
		Version: project.Version, Status: StatusUnknown, CreatedAt: project.CreatedAt, UpdatedAt: project.UpdatedAt,
		Ports: projectPortBindings(project.Ports),
	}
	if s.locks.ProjectBusy(project.ID) {
		view.Busy = true
	}
	if dockerErr != nil {
		view.Error = "Docker 状态读取失败"
		return view
	}
	if container == nil {
		view.Status = StatusMissing
		return view
	}
	view.ContainerID = container.ID
	view.RestartCount = container.RestartCount
	view.RunningFor = container.RunningFor
	view.Health = container.Health
	if project.Mode == database.ModeManaged && !containerOwned(container, project) {
		view.Status = StatusConflict
		view.Drift = append(view.Drift, "container label does not match project")
		return view
	}
	view.Status = containerStatus(container)
	if stat, ok := stats[project.ContainerName]; ok {
		view.CPUPerc = stat.CPUPerc
		view.MemUsage = stat.MemUsage
	}
	return view
}

func projectPortBindings(ports []database.Port) []docker.PortBinding {
	result := make([]docker.PortBinding, 0, len(ports))
	for _, port := range ports {
		result = append(result, docker.PortBinding{
			HostIP: port.HostIP, HostPort: port.Host, ContainerPort: port.Container, Protocol: port.Protocol,
		})
	}
	return result
}

func containerStatus(container *docker.Container) string {
	switch container.State {
	case "running":
		if container.Health == "unhealthy" {
			return StatusError
		}
		return StatusRunning
	case "exited", "created", "paused", "removing":
		return StatusStopped
	case "restarting", "dead":
		return StatusError
	default:
		return StatusUnknown
	}
}

func statusPriority(status string) int {
	switch status {
	case StatusRunning:
		return 0
	case StatusStopped:
		return 1
	case StatusError:
		return 2
	case StatusMissing:
		return 3
	case StatusConflict:
		return 4
	default:
		return 5
	}
}

func containerOwned(container *docker.Container, project *database.Project) bool {
	return container.Labels[docker.LabelProjectID] == strconv.FormatUint(project.ID, 10)
}

func (s *Service) statsSnapshot() map[string]docker.Stats {
	s.maybeRefreshStats()
	s.statsMu.Lock()
	result := make(map[string]docker.Stats, len(s.stats))
	for key, value := range s.stats {
		result[key] = value
	}
	s.statsMu.Unlock()
	return result
}

func (s *Service) maybeRefreshStats() {
	s.statsMu.Lock()
	if s.statsBusy || time.Since(s.statsAt) < statsCacheTTL {
		s.statsMu.Unlock()
		return
	}
	s.statsBusy = true
	s.statsMu.Unlock()
	go s.refreshStats()
}

func (s *Service) refreshStats() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stats, err := s.docker.Stats(ctx)
	s.statsMu.Lock()
	defer s.statsMu.Unlock()
	s.statsBusy = false
	s.statsAt = time.Now()
	if err != nil {
		slog.Warn("refresh docker stats failed", "error", err)
		return
	}
	s.stats = make(map[string]docker.Stats, len(stats))
	for key, value := range stats {
		s.stats[strings.TrimPrefix(key, "/")] = value
	}
}

func (s *Service) specDrift(ctx context.Context, project *database.Project, container *docker.Container) []string {
	var drift []string
	imageRef := project.ImageReference()
	if imageRef != "" && container.Image != imageRef {
		drift = append(drift, "image drift: "+container.Image+" != "+imageRef)
	}
	expectedPorts := map[string]bool{}
	for _, port := range project.Ports {
		expectedPorts[portSpecKey(port.HostIP, port.Host, port.Container, port.Protocol)] = true
	}
	actualPorts := map[string]bool{}
	for _, port := range container.Ports {
		actualPorts[portSpecKey(port.HostIP, port.HostPort, port.ContainerPort, port.Protocol)] = true
	}
	if !sameStringSet(expectedPorts, actualPorts) {
		drift = append(drift, "port drift")
	}
	type mountSpec struct {
		source   string
		readOnly bool
	}
	expectedMounts := map[string]mountSpec{}
	for _, volume := range project.Volumes {
		source := volume.Source
		if normalizeVolumeSource(volume.SourceType) != database.VolumeSourceVolume {
			if resolved, err := s.paths.ResolveVolumeSource(project.WorkspacePath, project.CodePath, volume, false); err == nil {
				source = resolved
			}
		}
		expectedMounts[volume.Target] = mountSpec{source: source, readOnly: volume.ReadOnly}
	}
	actualMounts := map[string]mountSpec{}
	for _, mount := range container.Mounts {
		if mount.Type == "volume" {
			actualMounts[mount.Destination] = mountSpec{source: mount.Name, readOnly: !mount.ReadWrite}
		} else {
			actualMounts[mount.Destination] = mountSpec{source: mount.Source, readOnly: !mount.ReadWrite}
		}
		if mount.Type == "volume" && !namedVolumeDeclared(project, mount.Name) {
			drift = append(drift, "anonymous or undeclared volume at "+mount.Destination)
		}
	}
	for target, expected := range expectedMounts {
		actual, ok := actualMounts[target]
		if !ok || actual.source != expected.source {
			drift = append(drift, "mount drift at "+target)
			break
		}
		if actual.readOnly != expected.readOnly {
			drift = append(drift, "mount read-only drift at "+target)
			break
		}
	}
	for target := range actualMounts {
		if _, ok := expectedMounts[target]; !ok {
			drift = append(drift, "unexpected mount at "+target)
			break
		}
	}
	if project.WorkingDir != "" && container.WorkingDir != project.WorkingDir {
		drift = append(drift, "working_dir drift")
	}
	if project.RestartPolicy != "" && container.RestartPolicy != project.RestartPolicy {
		drift = append(drift, "restart policy drift")
	}
	env := parseEnv(container.Env)
	for key, value := range project.EnvVars {
		if env[key] != value {
			drift = append(drift, "environment drift: "+key)
			break
		}
	}
	labelVersion, err := strconv.ParseUint(container.Labels[docker.LabelProjectVersion], 10, 32)
	if err != nil {
		drift = append(drift, "project version label is missing or invalid")
	} else if uint32(labelVersion) < project.Version {
		drift = append(drift, "pending deploy")
	}
	return drift
}

func namedVolumeDeclared(project *database.Project, name string) bool {
	for _, volume := range project.Volumes {
		if normalizeVolumeSource(volume.SourceType) == database.VolumeSourceVolume && volume.Source == name {
			return true
		}
	}
	return false
}

func parseEnv(values []string) map[string]string {
	result := map[string]string{}
	for _, value := range values {
		key, item, ok := strings.Cut(value, "=")
		if ok {
			result[key] = item
		}
	}
	return result
}

func portKey(ip string, port int, protocol string) string {
	return fmt.Sprintf("%s|%d|%s", normalizePortHost(ip), port, protocol)
}

func portSpecKey(ip string, hostPort, containerPort int, protocol string) string {
	return fmt.Sprintf("%s|%d|%d|%s", normalizePortHost(ip), hostPort, containerPort, protocol)
}

func normalizePortHost(value string) string {
	if value == "0.0.0.0" || value == "::" {
		return ""
	}
	return value
}

func sameStringSet(left, right map[string]bool) bool {
	if len(left) != len(right) {
		return false
	}
	for key := range left {
		if !right[key] {
			return false
		}
	}
	return true
}

func (s *Service) checkRuntimePortConflicts(ctx context.Context, project *database.Project) error {
	if len(project.Ports) == 0 {
		return nil
	}
	containers, err := s.docker.ListContainers(ctx, true)
	if err != nil {
		return fmt.Errorf("读取容器列表失败: %w", err)
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	var mu sync.Mutex
	var firstErr error
	setErr := func(err error) {
		if err == nil {
			return
		}
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
	}
	for _, item := range containers {
		if item.Name == project.ContainerName || !containerHoldsPorts(item.State) {
			continue
		}
		item := item
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			container, err := s.docker.Inspect(ctx, item.Name)
			if err != nil {
				if errors.Is(err, docker.ErrNotFound) {
					return
				}
				setErr(fmt.Errorf("读取容器 %s 失败: %w", item.Name, err))
				return
			}
			for _, actual := range container.Ports {
				for _, desired := range project.Ports {
					if actual.HostPort == desired.Host && actual.Protocol == desired.Protocol && ipOverlap(actual.HostIP, desired.HostIP) {
						setErr(fmt.Errorf("宿主端口 %d 已被容器 %s 占用", desired.Host, item.Name))
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	return nil
}

func containerHoldsPorts(state string) bool {
	switch state {
	case "running", "restarting", "paused":
		return true
	default:
		return false
	}
}

func (s *Service) backupContainers(ctx context.Context, name string) ([]string, error) {
	containers, err := s.docker.ListContainers(ctx, true)
	if err != nil {
		return nil, err
	}
	prefix := name + "-bak-"
	var result []string
	for _, container := range containers {
		if strings.HasPrefix(container.Name, prefix) {
			result = append(result, container.Name)
		}
	}
	return result, nil
}

// DiskAvailable is used by preflight and doctor.
func DiskAvailable(path string) (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, err
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), nil
}

func normalizePage(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if page > 1_000_000 {
		page = 1_000_000
	}
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	return page, size
}
