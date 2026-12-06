package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const jobColumns = `id, project_id, project_name, project_version, operator_user_id, operator_username, type, status, summary,
	input, log, log_truncated, result, operator_ip, queued_at, started_at, finished_at, duration_ms`

func scanJob(scanner interface{ Scan(...any) error }) (*Job, error) {
	var job Job
	var input, result []byte
	var logValue sql.NullString
	var started, finished sql.NullTime
	err := scanner.Scan(&job.ID, &job.ProjectID, &job.ProjectName, &job.ProjectVersion, &job.OperatorUserID, &job.OperatorUsername,
		&job.Type, &job.Status, &job.Summary, &input, &logValue, &job.LogTruncated, &result, &job.OperatorIP,
		&job.QueuedAt, &started, &finished, &job.DurationMS)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	job.Input = append(json.RawMessage(nil), input...)
	job.Result = append(json.RawMessage(nil), result...)
	job.Log = logValue.String
	if started.Valid {
		value := started.Time
		job.StartedAt = &value
	}
	if finished.Valid {
		value := finished.Time
		job.FinishedAt = &value
	}
	return &job, nil
}

// CreateJob inserts a queued job.
func (s *Store) CreateJob(ctx context.Context, job *Job) error {
	var input any
	if len(job.Input) > 0 && string(job.Input) != "null" {
		input = []byte(job.Input)
	}
	result, err := s.DB.ExecContext(ctx, `INSERT INTO jobs
		(project_id, project_name, project_version, operator_user_id, operator_username, type, status, summary, input, operator_ip)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		job.ProjectID, job.ProjectName, job.ProjectVersion, job.OperatorUserID, job.OperatorUsername, job.Type, job.Status, job.Summary, input, job.OperatorIP)
	if err != nil {
		return err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return err
	}
	job.ID = uint64(id)
	job.QueuedAt = time.Now()
	return nil
}

// StartJob transitions a queued job to running.
func (s *Store) StartJob(ctx context.Context, id uint64, startedAt time.Time) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE jobs SET status = ?, started_at = ? WHERE id = ? AND status = ?", JobRunning, startedAt, id, JobQueued)
	return err
}

// SaveJobLog writes the current log snapshot.
func (s *Store) SaveJobLog(ctx context.Context, id uint64, log string, truncated bool) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE jobs SET log = ?, log_truncated = ? WHERE id = ?", log, truncated, id)
	return err
}

// FinishJob stores the final state.
func (s *Store) FinishJob(ctx context.Context, id uint64, status, summary string, result json.RawMessage, finishedAt time.Time) error {
	var resultValue any
	if len(result) > 0 && string(result) != "null" {
		resultValue = []byte(result)
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET status = ?, summary = ?, result = ?, finished_at = ?,
		duration_ms = GREATEST(0, TIMESTAMPDIFF(MICROSECOND, COALESCE(started_at, queued_at), ?) DIV 1000) WHERE id = ?`,
		status, summary, resultValue, finishedAt, finishedAt, id)
	return err
}

// GetJob loads a job.
func (s *Store) GetJob(ctx context.Context, id uint64) (*Job, error) {
	return scanJob(s.DB.QueryRowContext(ctx, "SELECT "+jobColumns+" FROM jobs WHERE id = ?", id))
}

// ListJobs returns paginated jobs.
func (s *Store) ListJobs(ctx context.Context, options ListOptions) (*Page[Job], error) {
	page, size := normalizePage(options)
	where := []string{"1=1"}
	args := []any{}
	if options.Status != "" {
		where = append(where, "status = ?")
		args = append(args, options.Status)
	}
	if options.Type != "" {
		where = append(where, "type = ?")
		args = append(args, options.Type)
	}
	if options.Project != 0 {
		where = append(where, "project_id = ?")
		args = append(args, options.Project)
	}
	if options.Query != "" {
		where = append(where, "(project_name LIKE ? OR operator_username LIKE ?)")
		like := "%" + options.Query + "%"
		args = append(args, like, like)
	}
	clause := strings.Join(where, " AND ")
	var total int64
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM jobs WHERE "+clause, args...).Scan(&total); err != nil {
		return nil, err
	}
	offset := int64(page-1) * int64(size)
	queryArgs := append(append([]any{}, args...), size, offset)
	rows, err := s.DB.QueryContext(ctx, "SELECT "+jobColumns+" FROM jobs WHERE "+clause+" ORDER BY id DESC LIMIT ? OFFSET ?", queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Job, 0)
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *job)
	}
	return &Page[Job]{Items: items, Total: total, Page: page, PageSize: size}, rows.Err()
}

// FindActiveJob returns a queued/running job for a project.
func (s *Store) FindActiveJob(ctx context.Context, projectID uint64) (*Job, error) {
	job, err := scanJob(s.DB.QueryRowContext(ctx, "SELECT "+jobColumns+" FROM jobs WHERE project_id = ? AND status IN (?, ?) ORDER BY id DESC LIMIT 1", projectID, JobQueued, JobRunning))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return job, err
}

// MarkActiveJobsInterrupted is called at startup and shutdown.
func (s *Store) MarkActiveJobsInterrupted(ctx context.Context) (int64, error) {
	result, err := s.DB.ExecContext(ctx, `UPDATE jobs SET status = ?, summary = CONCAT(summary, IF(summary = '', '', '; '), 'process interrupted'),
		finished_at = NOW(3), duration_ms = GREATEST(0, TIMESTAMPDIFF(MICROSECOND, COALESCE(started_at, queued_at), NOW(3)) DIV 1000)
		WHERE status IN (?, ?)`, JobInterrupted, JobQueued, JobRunning)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func normalizePage(options ListOptions) (int, int) {
	page := options.Page
	if page < 1 {
		page = 1
	}
	if page > maxPageNumber {
		page = maxPageNumber
	}
	size := options.PageSize
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	return page, size
}

const maxPageNumber = 1_000_000

// JobLogPage is a small helper for SSE replay.
func (s *Store) JobLogPage(ctx context.Context, id uint64) (string, bool, error) {
	var logValue sql.NullString
	var truncated bool
	if err := s.DB.QueryRowContext(ctx, "SELECT log, log_truncated FROM jobs WHERE id = ?", id).Scan(&logValue, &truncated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, ErrNotFound
		}
		return "", false, err
	}
	return logValue.String, truncated, nil
}
