package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const defaultEnvFile = ".env"

// Config is the complete runtime configuration loaded from the environment.
// Environment variables always take precedence over values from the env file.
type Config struct {
	Addr             string
	ProjectsRoots    []string
	AllowedHostPaths []string
	DiskPaths        []string
	MinFreeDisk      uint64
	LogDir           string
	InstanceLock     string

	DBDSN         string
	DBMaxOpen     int
	DBMaxIdle     int
	DBAutoMigrate bool

	SessionSecret string
	SessionTTL    time.Duration
	CookieSecure  bool

	InitialAdminUsername string
	InitialAdminPassword string

	DockerUseSudo bool
	DockerBin     string
	DockerTimeout time.Duration

	GitBin           string
	GitSSHKey        string
	GitSSHKnownHosts string
	GitTimeout       time.Duration

	DeployStableSeconds  int
	DeployHealthTimeout  time.Duration
	ContainerStopTimeout time.Duration
	ShutdownTimeout      time.Duration

	OperatorCanDeploy   bool
	OperatorCanTerminal bool
	TerminalIdleTimeout time.Duration
	TerminalMaxSessions int
	TerminalUser        string

	JobWorkers         int
	BatchConcurrency   int
	JobLogMaxBytes     uint64
	JobQueueSize       int
	JobRetentionDays   int
	AuditRetentionDays int
}

// EnvFile is the path used to load the optional dotenv file.
func EnvFile(args []string) string {
	if value := os.Getenv("OPS_ENV_FILE"); value != "" {
		return value
	}
	for i := 0; i < len(args); i++ {
		if args[i] == "--env" && i+1 < len(args) {
			return args[i+1]
		}
		if strings.HasPrefix(args[i], "--env=") {
			return strings.TrimPrefix(args[i], "--env=")
		}
	}
	return defaultEnvFile
}

// Load reads the env file and overlays process environment values.
func Load(envFile string) (*Config, error) {
	values := map[string]string{}
	if envFile == "" {
		envFile = defaultEnvFile
	}
	if data, err := os.ReadFile(envFile); err == nil {
		parsed, parseErr := parseEnv(string(data))
		if parseErr != nil {
			return nil, fmt.Errorf("parse %s: %w", envFile, parseErr)
		}
		values = parsed
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", envFile, err)
	}
	for _, item := range os.Environ() {
		key, value, ok := strings.Cut(item, "=")
		if ok && strings.HasPrefix(key, "OPS_") {
			values[key] = value
		}
	}

	cfg := &Config{
		Addr:                 get(values, "OPS_ADDR", "0.0.0.0:8090"),
		ProjectsRoots:        getList(values, "OPS_PROJECTS_ROOTS"),
		AllowedHostPaths:     getList(values, "OPS_ALLOWED_HOST_PATHS"),
		DiskPaths:            getList(values, "OPS_DISK_PATHS"),
		MinFreeDisk:          5 << 30,
		LogDir:               get(values, "OPS_LOG_DIR", ""),
		InstanceLock:         get(values, "OPS_INSTANCE_LOCK", ""),
		DBDSN:                get(values, "OPS_DB_DSN", ""),
		DBMaxOpen:            10,
		DBMaxIdle:            5,
		DBAutoMigrate:        false,
		SessionSecret:        get(values, "OPS_SESSION_SECRET", ""),
		SessionTTL:           12 * time.Hour,
		CookieSecure:         false,
		InitialAdminUsername: get(values, "OPS_INITIAL_ADMIN_USERNAME", "admin"),
		InitialAdminPassword: get(values, "OPS_INITIAL_ADMIN_PASSWORD", ""),
		DockerUseSudo:        false,
		DockerBin:            get(values, "OPS_DOCKER_BIN", "docker"),
		DockerTimeout:        10 * time.Minute,
		GitBin:               get(values, "OPS_GIT_BIN", "git"),
		GitSSHKey:            get(values, "OPS_GIT_SSH_KEY", ""),
		GitSSHKnownHosts:     get(values, "OPS_GIT_SSH_KNOWN_HOSTS", ""),
		GitTimeout:           120 * time.Second,
		DeployStableSeconds:  5,
		DeployHealthTimeout:  30 * time.Second,
		ContainerStopTimeout: 10 * time.Second,
		ShutdownTimeout:      30 * time.Second,
		OperatorCanDeploy:    true,
		OperatorCanTerminal:  true,
		TerminalIdleTimeout:  15 * time.Minute,
		TerminalMaxSessions:  3,
		TerminalUser:         get(values, "OPS_TERMINAL_USER", ""),
		JobWorkers:           2,
		BatchConcurrency:     3,
		JobLogMaxBytes:       8 << 20,
		JobQueueSize:         50,
		JobRetentionDays:     30,
		AuditRetentionDays:   90,
	}

	var err error
	if cfg.MinFreeDisk, err = getBytes(values, "OPS_MIN_FREE_DISK", cfg.MinFreeDisk); err != nil {
		return nil, err
	}
	if cfg.DBMaxOpen, err = getInt(values, "OPS_DB_MAX_OPEN", cfg.DBMaxOpen); err != nil {
		return nil, err
	}
	if cfg.DBMaxIdle, err = getInt(values, "OPS_DB_MAX_IDLE", cfg.DBMaxIdle); err != nil {
		return nil, err
	}
	if cfg.DBAutoMigrate, err = getBool(values, "OPS_DB_AUTO_MIGRATE", cfg.DBAutoMigrate); err != nil {
		return nil, err
	}
	if cfg.SessionTTL, err = getDuration(values, "OPS_SESSION_TTL", cfg.SessionTTL); err != nil {
		return nil, err
	}
	if cfg.CookieSecure, err = getBool(values, "OPS_COOKIE_SECURE", cfg.CookieSecure); err != nil {
		return nil, err
	}
	if cfg.DockerUseSudo, err = getBool(values, "OPS_DOCKER_USE_SUDO", cfg.DockerUseSudo); err != nil {
		return nil, err
	}
	if cfg.DockerTimeout, err = getDuration(values, "OPS_DOCKER_TIMEOUT", cfg.DockerTimeout); err != nil {
		return nil, err
	}
	if cfg.GitTimeout, err = getDuration(values, "OPS_GIT_TIMEOUT", cfg.GitTimeout); err != nil {
		return nil, err
	}
	if cfg.DeployStableSeconds, err = getInt(values, "OPS_DEPLOY_STABLE_SECONDS", cfg.DeployStableSeconds); err != nil {
		return nil, err
	}
	if cfg.DeployHealthTimeout, err = getDuration(values, "OPS_DEPLOY_HEALTH_TIMEOUT", cfg.DeployHealthTimeout); err != nil {
		return nil, err
	}
	if cfg.ContainerStopTimeout, err = getDuration(values, "OPS_CONTAINER_STOP_TIMEOUT", cfg.ContainerStopTimeout); err != nil {
		return nil, err
	}
	if cfg.ShutdownTimeout, err = getDuration(values, "OPS_SHUTDOWN_TIMEOUT", cfg.ShutdownTimeout); err != nil {
		return nil, err
	}
	if cfg.OperatorCanDeploy, err = getBool(values, "OPS_OPERATOR_CAN_DEPLOY", cfg.OperatorCanDeploy); err != nil {
		return nil, err
	}
	if cfg.OperatorCanTerminal, err = getBool(values, "OPS_OPERATOR_CAN_TERMINAL", cfg.OperatorCanTerminal); err != nil {
		return nil, err
	}
	if cfg.TerminalIdleTimeout, err = getDuration(values, "OPS_TERMINAL_IDLE_TIMEOUT", cfg.TerminalIdleTimeout); err != nil {
		return nil, err
	}
	if cfg.TerminalMaxSessions, err = getInt(values, "OPS_TERMINAL_MAX_SESSIONS", cfg.TerminalMaxSessions); err != nil {
		return nil, err
	}
	if cfg.JobWorkers, err = getInt(values, "OPS_JOB_WORKERS", cfg.JobWorkers); err != nil {
		return nil, err
	}
	if cfg.BatchConcurrency, err = getInt(values, "OPS_BATCH_CONCURRENCY", cfg.BatchConcurrency); err != nil {
		return nil, err
	}
	if cfg.JobLogMaxBytes, err = getBytes(values, "OPS_JOB_LOG_MAX_BYTES", cfg.JobLogMaxBytes); err != nil {
		return nil, err
	}
	if cfg.JobQueueSize, err = getInt(values, "OPS_JOB_QUEUE_SIZE", cfg.JobQueueSize); err != nil {
		return nil, err
	}
	if cfg.JobRetentionDays, err = getInt(values, "OPS_JOB_RETENTION_DAYS", cfg.JobRetentionDays); err != nil {
		return nil, err
	}
	if cfg.AuditRetentionDays, err = getInt(values, "OPS_AUDIT_RETENTION_DAYS", cfg.AuditRetentionDays); err != nil {
		return nil, err
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) Validate() error {
	var problems []string
	if len(c.ProjectsRoots) == 0 {
		problems = append(problems, "OPS_PROJECTS_ROOTS is required")
	}
	for _, item := range append(append([]string{}, c.ProjectsRoots...), c.AllowedHostPaths...) {
		if !filepath.IsAbs(item) {
			problems = append(problems, fmt.Sprintf("path must be absolute: %s", item))
		}
	}
	for _, item := range c.DiskPaths {
		if !filepath.IsAbs(item) {
			problems = append(problems, fmt.Sprintf("disk path must be absolute: %s", item))
		}
	}
	if c.DBDSN == "" {
		problems = append(problems, "OPS_DB_DSN is required")
	}
	if len(c.SessionSecret) < 32 {
		problems = append(problems, "OPS_SESSION_SECRET must be at least 32 bytes")
	}
	if c.LogDir == "" || !filepath.IsAbs(c.LogDir) {
		problems = append(problems, "OPS_LOG_DIR must be an absolute path")
	}
	if c.InstanceLock == "" || !filepath.IsAbs(c.InstanceLock) {
		problems = append(problems, "OPS_INSTANCE_LOCK must be an absolute path")
	}
	if c.DockerBin == "" {
		problems = append(problems, "OPS_DOCKER_BIN is required")
	}
	if c.GitBin == "" {
		problems = append(problems, "OPS_GIT_BIN is required")
	}
	if c.DBMaxOpen < 1 || c.DBMaxIdle < 0 || c.DBMaxIdle > c.DBMaxOpen {
		problems = append(problems, "database pool sizes are invalid")
	}
	if c.SessionTTL <= 0 || c.DockerTimeout <= 0 || c.GitTimeout <= 0 || c.DeployHealthTimeout <= 0 || c.ContainerStopTimeout <= 0 || c.ShutdownTimeout <= 0 || c.TerminalIdleTimeout <= 0 {
		problems = append(problems, "durations must be positive")
	}
	if c.DeployStableSeconds < 1 || c.DeployStableSeconds > 600 {
		problems = append(problems, "OPS_DEPLOY_STABLE_SECONDS must be between 1 and 600")
	}
	if c.TerminalMaxSessions < 1 || c.TerminalMaxSessions > 100 {
		problems = append(problems, "OPS_TERMINAL_MAX_SESSIONS must be between 1 and 100")
	}
	if c.JobWorkers < 1 || c.JobWorkers > 32 {
		problems = append(problems, "OPS_JOB_WORKERS must be between 1 and 32")
	}
	if c.BatchConcurrency < 1 || c.BatchConcurrency > 64 {
		problems = append(problems, "OPS_BATCH_CONCURRENCY must be between 1 and 64")
	}
	if c.JobLogMaxBytes < 1024 || c.JobLogMaxBytes > 16<<20 {
		problems = append(problems, "OPS_JOB_LOG_MAX_BYTES must be between 1KB and 16MB")
	}
	if c.JobQueueSize < 1 || c.JobRetentionDays < 1 || c.AuditRetentionDays < 1 {
		problems = append(problems, "job queue and retention settings must be positive")
	}
	if c.TerminalUser != "" && !validTerminalUser(c.TerminalUser) {
		problems = append(problems, "OPS_TERMINAL_USER contains invalid characters")
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

func validTerminalUser(value string) bool {
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' || r == ':' {
			continue
		}
		return false
	}
	return true
}

func parseEnv(data string) (map[string]string, error) {
	result := map[string]string{}
	scanner := bufio.NewScanner(strings.NewReader(data))
	scanner.Buffer(make([]byte, 1024), 1<<20)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, raw, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("line %d: missing '='", lineNo)
		}
		key = strings.TrimSpace(key)
		if !validEnvKey(key) {
			return nil, fmt.Errorf("line %d: invalid key %q", lineNo, key)
		}
		value, err := parseEnvValue(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNo, err)
		}
		result[key] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func validEnvKey(key string) bool {
	if key == "" {
		return false
	}
	for i, r := range key {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '_' || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

func parseEnvValue(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	switch raw[0] {
	case '\'':
		var b strings.Builder
		escaped := false
		for i := 1; i < len(raw); i++ {
			ch := raw[i]
			if escaped {
				b.WriteByte(ch)
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '\'' {
				return b.String(), nil
			}
			b.WriteByte(ch)
		}
		return "", errors.New("unterminated single-quoted value")
	case '"':
		var b strings.Builder
		escaped := false
		for i := 1; i < len(raw); i++ {
			ch := raw[i]
			if escaped {
				switch ch {
				case 'n':
					b.WriteByte('\n')
				case 'r':
					b.WriteByte('\r')
				case 't':
					b.WriteByte('\t')
				default:
					b.WriteByte(ch)
				}
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				return b.String(), nil
			}
			b.WriteByte(ch)
		}
		return "", errors.New("unterminated double-quoted value")
	default:
		value := raw
		if index := strings.Index(value, " #"); index >= 0 {
			value = value[:index]
		}
		return strings.TrimSpace(value), nil
	}
}

func get(values map[string]string, key, fallback string) string {
	if value, ok := values[key]; ok {
		return value
	}
	return fallback
}

func getList(values map[string]string, key string) []string {
	value := get(values, key, "")
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			result = append(result, part)
		}
	}
	return result
}

func getBool(values map[string]string, key string, fallback bool) (bool, error) {
	value, ok := values[key]
	if !ok || strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1", "yes", "on":
		return true, nil
	case "false", "0", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be true or false", key)
	}
}

func getInt(values map[string]string, key string, fallback int) (int, error) {
	value, ok := values[key]
	if !ok || strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", key, err)
	}
	return parsed, nil
}

func getDuration(values map[string]string, key string, fallback time.Duration) (time.Duration, error) {
	value, ok := values[key]
	if !ok || strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("%s must be a duration: %w", key, err)
	}
	return parsed, nil
}

func getBytes(values map[string]string, key string, fallback uint64) (uint64, error) {
	value, ok := values[key]
	if !ok || strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	parsed, err := ParseBytes(value)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return parsed, nil
}

// ParseBytes accepts raw bytes or B/KB/MB/GB/TB suffixes.
func ParseBytes(value string) (uint64, error) {
	value = strings.TrimSpace(strings.ToUpper(value))
	if value == "" {
		return 0, errors.New("empty size")
	}
	multiplier := uint64(1)
	for _, suffix := range []struct {
		name string
		size uint64
	}{
		{"TB", 1 << 40},
		{"GB", 1 << 30},
		{"MB", 1 << 20},
		{"KB", 1 << 10},
		{"B", 1},
	} {
		if strings.HasSuffix(value, suffix.name) {
			multiplier = suffix.size
			value = strings.TrimSpace(strings.TrimSuffix(value, suffix.name))
			break
		}
	}
	number, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid size %q", value)
	}
	if number > ^uint64(0)/multiplier {
		return 0, errors.New("size overflows uint64")
	}
	return number * multiplier, nil
}
