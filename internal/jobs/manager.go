package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"docker-ops-tool/internal/config"
	"docker-ops-tool/internal/database"
)

var (
	ErrQueueFull = errors.New("job queue is full")
	ErrStopped   = errors.New("job manager is stopped")
)

// Task is one queued unit of work. Release must be safe to call exactly once.
type Task struct {
	Job     *database.Job
	Run     func(context.Context, *database.Job, func(string, ...any)) ([]byte, error)
	Release func()
}

type jobState struct {
	mu        sync.Mutex
	log       string
	truncated bool
	status    string
	done      bool
}

func (s *jobState) append(line string, maxBytes uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return
	}
	if maxBytes == 0 {
		return
	}
	if uint64(len(s.log))+uint64(len(line)) <= maxBytes {
		s.log += line
		return
	}
	if s.truncated {
		return
	}

	s.truncated = true
	const marker = "\n[log truncated]\n"
	limit := maxBytes
	if limit > uint64(len(marker)) {
		limit -= uint64(len(marker))
	} else {
		limit = 0
	}
	s.log = truncateUTF8Bytes(s.log+line, int(limit))
	if uint64(len(marker)) <= maxBytes {
		s.log += marker
	} else {
		s.log += truncateUTF8Bytes(marker, int(maxBytes))
	}
}

func truncateUTF8Bytes(value string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(value) <= maxBytes {
		return value
	}
	for maxBytes > 0 && !utf8.RuneStart(value[maxBytes]) {
		maxBytes--
	}
	return value[:maxBytes]
}

func (s *jobState) setStatus(status string) {
	s.mu.Lock()
	s.status = status
	s.mu.Unlock()
}

func (s *jobState) finish(status string) {
	s.mu.Lock()
	s.status = status
	s.done = true
	s.mu.Unlock()
}

func (s *jobState) snapshot() (string, string, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.log, s.status, s.done, s.truncated
}

// Manager runs a bounded worker pool and keeps in-memory job logs.
type Manager struct {
	store     *database.Store
	cfg       *config.Config
	queue     chan *Task
	mu        sync.RWMutex
	enqueueMu sync.Mutex
	states    map[uint64]*jobState
	wg        sync.WaitGroup
	ctx       context.Context
	cancel    context.CancelFunc
	stopped   atomic.Bool
}

// NewManager creates a manager with the configured queue size.
func NewManager(store *database.Store, cfg *config.Config) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		store: store, cfg: cfg, queue: make(chan *Task, cfg.JobQueueSize),
		states: map[uint64]*jobState{}, ctx: ctx, cancel: cancel,
	}
}

// Start launches workers.
func (m *Manager) Start() {
	for i := 0; i < m.cfg.JobWorkers; i++ {
		m.wg.Add(1)
		go m.worker(i)
	}
}

// Enqueue accepts a task or returns ErrQueueFull.
func (m *Manager) Enqueue(task *Task) error {
	m.enqueueMu.Lock()
	defer m.enqueueMu.Unlock()
	if m.stopped.Load() {
		releaseTask(task)
		return ErrStopped
	}
	if task == nil || task.Job == nil || task.Run == nil {
		releaseTask(task)
		return errors.New("invalid job task")
	}
	state := &jobState{status: database.JobQueued}
	m.mu.Lock()
	m.states[task.Job.ID] = state
	m.mu.Unlock()
	select {
	case m.queue <- task:
		return nil
	default:
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := m.store.FinishJob(ctx, task.Job.ID, database.JobFailed, "job queue is full", nil, time.Now()); err != nil {
			slog.Error("mark queued job failed", "job_id", task.Job.ID, "error", err)
		}
		cancel()
		if task.Release != nil {
			task.Release()
		}
		state.finish(database.JobFailed)
		return ErrQueueFull
	}
}

func releaseTask(task *Task) {
	if task != nil && task.Release != nil {
		task.Release()
	}
}

func (m *Manager) worker(index int) {
	defer m.wg.Done()
	for {
		select {
		case <-m.ctx.Done():
			return
		case task, ok := <-m.queue:
			if !ok {
				return
			}
			m.runTask(task)
		}
	}
}

func (m *Manager) runTask(task *Task) {
	state := m.stateFor(task.Job.ID)
	if state == nil {
		releaseTask(task)
		return
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			m.finishTask(task, database.JobFailed, nil, fmt.Errorf("job panic: %v", recovered))
		}
	}()
	if err := m.store.StartJob(m.ctx, task.Job.ID, time.Now()); err != nil {
		m.finishTask(task, database.JobFailed, nil, err)
		return
	}
	state.setStatus(database.JobRunning)
	logf := func(format string, args ...any) {
		line := time.Now().Format("15:04:05") + " " + fmt.Sprintf(format, args...) + "\n"
		state.append(line, m.cfg.JobLogMaxBytes)
	}
	flushDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				m.flush(task.Job.ID, state)
			case <-flushDone:
				return
			}
		}
	}()
	result, err := task.Run(m.ctx, task.Job, logf)
	close(flushDone)
	if err != nil {
		m.finishTask(task, database.JobFailed, result, err)
		return
	}
	m.finishTask(task, database.JobSuccess, result, nil)
}

func (m *Manager) finishTask(task *Task, status string, result []byte, runErr error) {
	defer func() {
		if task.Release != nil {
			task.Release()
		}
	}()
	state := m.stateFor(task.Job.ID)
	summary := finalJobSummary(task.Job.Summary, runErr)
	if runErr != nil {
		if errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded) {
			status = database.JobInterrupted
		}
	}
	if state != nil {
		state.finish(status)
	}
	if m.store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if state != nil {
			logValue, _, done, truncated := state.snapshot()
			if done {
				if err := m.store.SaveJobLog(ctx, task.Job.ID, logValue, truncated); err != nil {
					slog.Error("save final job log failed", "job_id", task.Job.ID, "error", err)
				}
			}
		}
		if err := m.store.FinishJob(ctx, task.Job.ID, status, summary, result, time.Now()); err != nil {
			slog.Error("finish job record failed", "job_id", task.Job.ID, "status", status, "error", err)
		}
	}
}

func finalJobSummary(initial string, runErr error) string {
	if runErr != nil {
		return runErr.Error()
	}
	return initial
}

func (m *Manager) flush(jobID uint64, state *jobState) {
	logValue, _, done, truncated := state.snapshot()
	if done {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.store.SaveJobLog(ctx, jobID, logValue, truncated); err != nil {
		slog.Error("flush job log failed", "job_id", jobID, "error", err)
	}
}

func (m *Manager) stateFor(id uint64) *jobState {
	m.mu.RLock()
	state := m.states[id]
	m.mu.RUnlock()
	return state
}

// Snapshot returns the current log and terminal status for SSE.
func (m *Manager) Snapshot(ctx context.Context, jobID uint64) (string, string, bool, error) {
	if state := m.stateFor(jobID); state != nil {
		logValue, status, done, _ := state.snapshot()
		return logValue, status, done, nil
	}
	job, err := m.store.GetJob(ctx, jobID)
	if err != nil {
		return "", "", false, err
	}
	done := job.Status == database.JobSuccess || job.Status == database.JobFailed || job.Status == database.JobInterrupted
	return job.Log, job.Status, done, nil
}

// LogSnapshot returns a job log snapshot.
func (m *Manager) LogSnapshot(ctx context.Context, jobID uint64) (string, bool, error) {
	if state := m.stateFor(jobID); state != nil {
		logValue, _, _, truncated := state.snapshot()
		return logValue, truncated, nil
	}
	return m.store.JobLogPage(ctx, jobID)
}

// Shutdown stops accepting jobs and interrupts queued/running tasks.
func (m *Manager) Shutdown(ctx context.Context) {
	if !m.stopped.CompareAndSwap(false, true) {
		return
	}
	m.cancel()
	m.enqueueMu.Lock()
	draining := true
	for draining {
		select {
		case task := <-m.queue:
			m.finishTask(task, database.JobInterrupted, nil, errors.New("service shutting down"))
		default:
			draining = false
		}
	}
	m.enqueueMu.Unlock()
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := m.store.MarkActiveJobsInterrupted(cleanupCtx); err != nil {
		slog.Error("mark active jobs interrupted failed", "error", err)
	}
}

// CleanupLogs removes very old in-memory states.
func (m *Manager) CleanupLogs() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, state := range m.states {
		_, _, done, _ := state.snapshot()
		if done {
			delete(m.states, id)
		}
	}
}
