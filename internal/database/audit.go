package database

import (
	"context"
	"strings"
)

// InsertAudit stores an audit row. Callers decide whether a failure is fatal.
func (s *Store) InsertAudit(ctx context.Context, audit *AuditLog) error {
	result, err := s.DB.ExecContext(ctx, `INSERT INTO audit_logs
		(project_id, project_name, operator_user_id, operator_username, job_id, action, result, detail, operator_ip)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		audit.ProjectID, audit.ProjectName, audit.OperatorUserID, audit.OperatorUsername, audit.JobID, audit.Action, audit.Result, truncate(audit.Detail, 2000), truncate(audit.OperatorIP, 64))
	if err != nil {
		return err
	}
	id, err := result.LastInsertId()
	if err == nil {
		audit.ID = uint64(id)
	}
	return err
}

// ListAudit returns paginated audit records.
func (s *Store) ListAudit(ctx context.Context, options ListOptions) (*Page[AuditLog], error) {
	page, size := normalizePage(options)
	where := []string{"1=1"}
	args := []any{}
	if options.Action != "" {
		where = append(where, "action = ?")
		args = append(args, options.Action)
	}
	if options.Result != "" {
		where = append(where, "result = ?")
		args = append(args, options.Result)
	}
	if options.Query != "" {
		where = append(where, "(operator_username LIKE ? OR project_name LIKE ? OR detail LIKE ?)")
		like := "%" + options.Query + "%"
		args = append(args, like, like, like)
	}
	clause := strings.Join(where, " AND ")
	var total int64
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_logs WHERE "+clause, args...).Scan(&total); err != nil {
		return nil, err
	}
	offset := int64(page-1) * int64(size)
	queryArgs := append(append([]any{}, args...), size, offset)
	rows, err := s.DB.QueryContext(ctx, `SELECT id, project_id, project_name, operator_user_id, operator_username, job_id, action, result, detail, operator_ip, created_at
		FROM audit_logs WHERE `+clause+` ORDER BY id DESC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]AuditLog, 0)
	for rows.Next() {
		var item AuditLog
		if err := rows.Scan(&item.ID, &item.ProjectID, &item.ProjectName, &item.OperatorUserID, &item.OperatorUsername, &item.JobID, &item.Action, &item.Result, &item.Detail, &item.OperatorIP, &item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return &Page[AuditLog]{Items: items, Total: total, Page: page, PageSize: size}, rows.Err()
}
