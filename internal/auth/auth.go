package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"docker-ops-tool/internal/config"
	"docker-ops-tool/internal/database"

	"golang.org/x/crypto/bcrypt"
)

var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrRateLimited        = errors.New("too many login attempts")
	ErrPasswordPolicy     = errors.New("password does not meet policy")
	ErrInvalidUser        = errors.New("invalid username")
	ErrSessionInvalid     = errors.New("session is invalid")
)

const (
	SessionCookieName = "ops_session"
	bcryptCost        = 12
	minPasswordBytes  = 12
	maxPasswordBytes  = 72
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9._-]{3,32}$`)

// Service implements password authentication, server-side sessions, CSRF and
// the small in-memory login limiter.
type Service struct {
	store     *database.Store
	cfg       *config.Config
	dummyHash []byte
	limiter   *loginLimiter
}

// NewService creates the authentication service.
func NewService(store *database.Store, cfg *config.Config) (*Service, error) {
	dummy, err := bcrypt.GenerateFromPassword([]byte("dummy-password-not-used"), bcryptCost)
	if err != nil {
		return nil, err
	}
	return &Service{
		store:     store,
		cfg:       cfg,
		dummyHash: dummy,
		limiter:   newLoginLimiter(5, 5*time.Minute),
	}, nil
}

// LoginResult contains the raw cookie/session values. The cookie is set by the
// HTTP layer; only the CSRF token is returned to the browser.
type LoginResult struct {
	User      *database.User
	CSRFToken string
	Token     string
	ExpiresAt time.Time
}

// EnsureInitialAdmin creates the first admin when the users table is empty.
func (s *Service) EnsureInitialAdmin(ctx context.Context) error {
	count, err := s.store.CountUsers(ctx)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	username := strings.ToLower(strings.TrimSpace(s.cfg.InitialAdminUsername))
	password := s.cfg.InitialAdminPassword
	if !ValidUsername(username) {
		return fmt.Errorf("initial admin username is invalid: %q", username)
	}
	if err := ValidatePassword(password); err != nil {
		return fmt.Errorf("initial admin password: %w", err)
	}
	lower := strings.ToLower(password)
	if strings.Contains(lower, "change-me") || strings.Contains(lower, "changeme") || strings.Contains(lower, "example") {
		return errors.New("refusing to initialize admin with the example password")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return err
	}
	_, err = s.store.CreateUser(ctx, username, string(hash), database.RoleAdmin, true)
	if errors.Is(err, database.ErrDuplicate) {
		return nil
	}
	return err
}

// Login verifies credentials, applies the limiter, and creates a session.
func (s *Service) Login(ctx context.Context, username, password, ip, userAgent string) (*LoginResult, error) {
	normalized := strings.ToLower(strings.TrimSpace(username))
	key := ip + "|" + normalized
	if !s.limiter.Allow(key) {
		return nil, ErrRateLimited
	}

	user, err := s.store.GetUserByUsername(ctx, normalized)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			_ = bcrypt.CompareHashAndPassword(s.dummyHash, []byte(password))
			s.limiter.Failure(key)
			return nil, ErrInvalidCredentials
		}
		return nil, err
	}
	if user.Disabled {
		_ = bcrypt.CompareHashAndPassword(s.dummyHash, []byte(password))
		s.limiter.Failure(key)
		return nil, ErrInvalidCredentials
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		s.limiter.Failure(key)
		return nil, ErrInvalidCredentials
	}
	s.limiter.Success(key)

	token, tokenHash, err := newSessionToken()
	if err != nil {
		return nil, err
	}
	csrfToken := s.CSRFToken(tokenHash)
	csrfHash := sha256Hex(csrfToken)
	now := time.Now()
	expiresAt := now.Add(s.cfg.SessionTTL)
	if err := s.store.CreateSession(ctx, tokenHash, csrfHash, user.ID, user.SessionVersion, ip, userAgent, expiresAt); err != nil {
		return nil, err
	}
	if err := s.store.RecordLogin(ctx, user.ID, ip, now); err != nil {
		// The session is still valid; login metadata is best effort.
	}
	return &LoginResult{User: user, CSRFToken: csrfToken, Token: token, ExpiresAt: expiresAt}, nil
}

// Authenticate validates a raw cookie token and returns the session.
func (s *Service) Authenticate(ctx context.Context, rawToken string) (*database.SessionWithUser, string, error) {
	token, ok := s.VerifyCookieValue(rawToken)
	if !ok {
		return nil, "", ErrSessionInvalid
	}
	tokenHash := sha256Hex(token)
	session, err := s.store.GetSessionByTokenHash(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return nil, "", ErrSessionInvalid
		}
		return nil, "", err
	}
	now := time.Now()
	if !session.ExpiresAt.After(now) || session.User.Disabled || session.SessionVersion != session.User.SessionVersion {
		_ = s.store.DeleteSession(ctx, tokenHash)
		return nil, "", ErrSessionInvalid
	}
	csrfToken := s.CSRFToken(tokenHash)
	if subtle.ConstantTimeCompare([]byte(sha256Hex(csrfToken)), []byte(session.CSRFTokenHash)) != 1 {
		_ = s.store.DeleteSession(ctx, tokenHash)
		return nil, "", ErrSessionInvalid
	}
	_ = s.store.TouchSession(ctx, tokenHash, now)
	return session, csrfToken, nil
}

// CookieValue signs the token before it is sent to the browser.
func (s *Service) CookieValue(token string) string {
	return token + "." + s.sign(token)
}

// VerifyCookieValue checks the HMAC and returns the raw token.
func (s *Service) VerifyCookieValue(value string) (string, bool) {
	token, signature, ok := strings.Cut(value, ".")
	if !ok || token == "" || signature == "" {
		return "", false
	}
	expected := s.sign(token)
	if subtle.ConstantTimeCompare([]byte(signature), []byte(expected)) != 1 {
		return "", false
	}
	return token, true
}

func (s *Service) sign(token string) string {
	mac := hmac.New(sha256.New, []byte(s.cfg.SessionSecret))
	_, _ = mac.Write([]byte(token))
	return hex.EncodeToString(mac.Sum(nil))
}

// CSRFToken derives the CSRF token from the stored token hash.
func (s *Service) CSRFToken(tokenHash string) string {
	mac := hmac.New(sha256.New, []byte(s.cfg.SessionSecret))
	_, _ = mac.Write([]byte("csrf:" + tokenHash))
	return hex.EncodeToString(mac.Sum(nil))
}

// SetSessionCookie writes the session cookie.
func (s *Service) SetSessionCookie(w http.ResponseWriter, token string, expiresAt time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    s.CookieValue(token),
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(time.Until(expiresAt).Seconds()),
	})
}

// ClearSessionCookie expires the cookie.
func (s *Service) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

// Logout deletes the current session.
func (s *Service) Logout(ctx context.Context, tokenHash string) error {
	return s.store.DeleteSession(ctx, tokenHash)
}

// RevokeRawToken deletes a session from the raw token returned by Login.
func (s *Service) RevokeRawToken(ctx context.Context, token string) error {
	return s.store.DeleteSession(ctx, sha256Hex(token))
}

// ChangePassword validates the old password and then updates the hash.
func (s *Service) ChangePassword(ctx context.Context, user *database.User, currentPassword, newPassword string) error {
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(currentPassword)) != nil {
		return ErrInvalidCredentials
	}
	if err := ValidatePassword(newPassword); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcryptCost)
	if err != nil {
		return err
	}
	return s.store.ChangePassword(ctx, user.ID, string(hash))
}

// HashPassword hashes a new password.
func HashPassword(password string) (string, error) {
	if err := ValidatePassword(password); err != nil {
		return "", err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

// ValidatePassword enforces 12-72 bytes.
func ValidatePassword(password string) error {
	if len([]byte(password)) < minPasswordBytes {
		return fmt.Errorf("%w: minimum %d bytes", ErrPasswordPolicy, minPasswordBytes)
	}
	if len([]byte(password)) > maxPasswordBytes {
		return fmt.Errorf("%w: maximum %d bytes", ErrPasswordPolicy, maxPasswordBytes)
	}
	return nil
}

// ValidUsername checks the normalized username format.
func ValidUsername(username string) bool {
	return usernamePattern.MatchString(strings.ToLower(username))
}

// ValidateOrigin rejects cross-origin mutation requests. An empty Origin is
// accepted for non-browser clients because CSRF still requires a token.
func ValidateOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil {
		return false
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return false
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}

	requestScheme := strings.ToLower(r.URL.Scheme)
	if requestScheme == "" {
		if r.TLS != nil {
			requestScheme = "https"
		} else {
			requestScheme = "http"
		}
	}
	if strings.ToLower(parsed.Scheme) != requestScheme {
		return false
	}

	originHost, originPort, err := splitURLHostPort(parsed)
	if err != nil {
		return false
	}
	requestHost, requestPort, err := splitRequestHostPort(r.Host, requestScheme)
	if err != nil {
		return false
	}
	return strings.EqualFold(originHost, requestHost) && originPort == requestPort
}

func splitURLHostPort(value *url.URL) (string, string, error) {
	host := strings.ToLower(value.Hostname())
	if host == "" {
		return "", "", errors.New("origin host is empty")
	}
	port := value.Port()
	if port == "" {
		port = defaultPortForScheme(value.Scheme)
	}
	if port == "" {
		return "", "", errors.New("origin port is empty")
	}
	return strings.TrimSuffix(host, "."), port, nil
}

func splitRequestHostPort(value, scheme string) (string, string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "", errors.New("request host is empty")
	}
	host, port, err := net.SplitHostPort(value)
	if err != nil {
		host = value
		port = ""
	}
	host = strings.Trim(strings.ToLower(host), "[]")
	if host == "" {
		return "", "", errors.New("request host is empty")
	}
	if port == "" {
		port = defaultPortForScheme(scheme)
	}
	if port == "" {
		return "", "", errors.New("request port is empty")
	}
	return strings.TrimSuffix(host, "."), port, nil
}

func defaultPortForScheme(scheme string) string {
	switch strings.ToLower(scheme) {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return ""
	}
}

func newSessionToken() (string, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token := hex.EncodeToString(raw)
	return token, sha256Hex(token), nil
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

type loginLimiter struct {
	mu      sync.Mutex
	max     int
	window  time.Duration
	entries map[string]*limiterEntry
}

type limiterEntry struct {
	failures    int
	lockedUntil time.Time
	lastSeen    time.Time
}

func newLoginLimiter(max int, window time.Duration) *loginLimiter {
	return &loginLimiter{max: max, window: window, entries: map[string]*limiterEntry{}}
}

func (l *loginLimiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	entry := l.entries[key]
	if entry == nil {
		return true
	}
	if entry.lockedUntil.After(now) {
		return false
	}
	if now.Sub(entry.lastSeen) > l.window {
		delete(l.entries, key)
	}
	return true
}

func (l *loginLimiter) Failure(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	entry := l.entries[key]
	if entry == nil || now.Sub(entry.lastSeen) > l.window {
		entry = &limiterEntry{}
		l.entries[key] = entry
	}
	entry.failures++
	entry.lastSeen = now
	if entry.failures >= l.max {
		entry.lockedUntil = now.Add(l.window)
		entry.failures = 0
	}
	if len(l.entries) > 10000 {
		for existingKey, existing := range l.entries {
			if now.Sub(existing.lastSeen) > l.window*2 {
				delete(l.entries, existingKey)
			}
		}
	}
}

func (l *loginLimiter) Success(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

// ClientIP returns the TCP peer address without trusting proxy headers.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}
