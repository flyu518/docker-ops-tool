package database

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// CreateSession stores only hashes of the session and CSRF tokens.
func (s *Store) CreateSession(ctx context.Context, tokenHash, csrfHash string, userID uint64, sessionVersion uint32, ip, userAgent string, expiresAt time.Time) error {
	_, err := s.DB.ExecContext(ctx,
		"INSERT INTO sessions (token_hash, csrf_token_hash, user_id, session_version, ip, user_agent, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
		tokenHash, csrfHash, userID, sessionVersion, truncate(ip, 64), truncate(userAgent, 512), expiresAt)
	return err
}

const sessionSelect = `SELECT s.id, s.token_hash, s.csrf_token_hash, s.session_version, s.ip, s.user_agent, s.expires_at,
	u.id, u.username, u.password_hash, u.role, u.must_change_password, u.disabled, u.session_version,
	u.last_login_at, u.last_login_ip, u.created_at, u.updated_at
	FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ?`

// GetSessionByTokenHash loads a session and its user.
func (s *Store) GetSessionByTokenHash(ctx context.Context, tokenHash string) (*SessionWithUser, error) {
	var session SessionWithUser
	var lastLogin sql.NullTime
	err := s.DB.QueryRowContext(ctx, sessionSelect, tokenHash).Scan(
		&session.SessionID, &session.TokenHash, &session.CSRFTokenHash, &session.SessionVersion, &session.IP, &session.UserAgent, &session.ExpiresAt,
		&session.User.ID, &session.User.Username, &session.User.PasswordHash, &session.User.Role, &session.User.MustChangePassword, &session.User.Disabled, &session.User.SessionVersion,
		&lastLogin, &session.User.LastLoginIP, &session.User.CreatedAt, &session.User.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if lastLogin.Valid {
		value := lastLogin.Time
		session.User.LastLoginAt = &value
	}
	return &session, nil
}

// TouchSession updates last seen time.
func (s *Store) TouchSession(ctx context.Context, tokenHash string, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE sessions SET last_seen_at = ? WHERE token_hash = ?", at, tokenHash)
	return err
}

// DeleteSession removes one session.
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", tokenHash)
	return err
}

// DeleteExpiredSessions removes expired sessions.
func (s *Store) DeleteExpiredSessions(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at < NOW(3)")
	return err
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}
