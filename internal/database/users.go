package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

var (
	ErrNotFound        = errors.New("not found")
	ErrVersionConflict = errors.New("version conflict")
	ErrDuplicate       = errors.New("duplicate")
)

const userColumns = "id, username, password_hash, role, must_change_password, disabled, session_version, last_login_at, last_login_ip, created_at, updated_at"

func scanUser(scanner interface{ Scan(...any) error }) (*User, error) {
	var user User
	var lastLogin sql.NullTime
	if err := scanner.Scan(&user.ID, &user.Username, &user.PasswordHash, &user.Role, &user.MustChangePassword, &user.Disabled, &user.SessionVersion, &lastLogin, &user.LastLoginIP, &user.CreatedAt, &user.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if lastLogin.Valid {
		value := lastLogin.Time
		user.LastLoginAt = &value
	}
	return &user, nil
}

// CountUsers returns the number of platform accounts.
func (s *Store) CountUsers(ctx context.Context) (int64, error) {
	var count int64
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// GetUserByUsername performs a case-insensitive lookup after normalizing input.
func (s *Store) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	return scanUser(s.DB.QueryRowContext(ctx, "SELECT "+userColumns+" FROM users WHERE username = ?", username))
}

// GetUserByID loads a user by primary key.
func (s *Store) GetUserByID(ctx context.Context, id uint64) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, "SELECT "+userColumns+" FROM users WHERE id = ?", id))
}

// ListUsers returns all accounts ordered by creation time.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+userColumns+" FROM users ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var users []User
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, *user)
	}
	return users, rows.Err()
}

// CreateUser inserts an account and returns it with its generated id.
func (s *Store) CreateUser(ctx context.Context, username, passwordHash, role string, mustChange bool) (*User, error) {
	result, err := s.DB.ExecContext(ctx,
		"INSERT INTO users (username, password_hash, role, must_change_password) VALUES (?, ?, ?, ?)",
		strings.ToLower(strings.TrimSpace(username)), passwordHash, role, mustChange)
	if err != nil {
		if isDuplicateError(err) {
			return nil, ErrDuplicate
		}
		return nil, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetUserByID(ctx, uint64(id))
}

// SetUserDisabled updates status and invalidates all of the user's sessions.
func (s *Store) SetUserDisabled(ctx context.Context, id uint64, disabled bool) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx,
		"UPDATE users SET disabled = ?, session_version = session_version + 1 WHERE id = ?", disabled, id)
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
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

// ResetUserPassword sets a temporary password and invalidates existing sessions.
func (s *Store) ResetUserPassword(ctx context.Context, id uint64, passwordHash string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx,
		"UPDATE users SET password_hash = ?, must_change_password = 1, session_version = session_version + 1 WHERE id = ?", passwordHash, id)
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
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

// ChangePassword sets a permanent password and invalidates existing sessions.
func (s *Store) ChangePassword(ctx context.Context, id uint64, passwordHash string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx,
		"UPDATE users SET password_hash = ?, must_change_password = 0, session_version = session_version + 1 WHERE id = ?", passwordHash, id)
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
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordLogin updates login metadata without changing session version.
func (s *Store) RecordLogin(ctx context.Context, id uint64, ip string, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE users SET last_login_at = ?, last_login_ip = ? WHERE id = ?", at, ip, id)
	return err
}

func isDuplicateError(err error) bool {
	return strings.Contains(strings.ToLower(err.Error()), "duplicate")
}

// Store bundles a database handle and repository helpers.
type Store struct {
	DB *sql.DB
}

// NewStore wraps a database handle.
func NewStore(db *sql.DB) *Store {
	return &Store{DB: db}
}

// Ping checks the database connection.
func (s *Store) Ping(ctx context.Context) error {
	return s.DB.PingContext(ctx)
}
