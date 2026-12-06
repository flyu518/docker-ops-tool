package database

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"

	ModeManaged  = "managed"
	ModeObserved = "observed"

	ImageModePull  = "pull"
	ImageModeBuild = "build"
	ImageModeLocal = "local"

	JobQueued      = "queued"
	JobRunning     = "running"
	JobSuccess     = "success"
	JobFailed      = "failed"
	JobInterrupted = "interrupted"

	ResourceBaseWorkspace = "workspace"
	ResourceBaseCode      = "code"
	ResourceBaseHost      = "host"

	VolumeSourceWorkspace = "workspace"
	VolumeSourceCode      = "code"
	VolumeSourceHost      = "host"
	VolumeSourceVolume    = "volume"
)

// User is a platform account. Password hashes and session tokens are never
// exposed through the JSON representation.
type User struct {
	ID                 uint64     `json:"id"`
	Username           string     `json:"username"`
	PasswordHash       string     `json:"-"`
	Role               string     `json:"role"`
	MustChangePassword bool       `json:"mustChangePassword"`
	Disabled           bool       `json:"disabled"`
	SessionVersion     uint32     `json:"-"`
	LastLoginAt        *time.Time `json:"lastLoginAt,omitempty"`
	LastLoginIP        string     `json:"lastLoginIp,omitempty"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
}

// SessionWithUser is the authenticated session view used by middleware.
type SessionWithUser struct {
	SessionID      uint64
	TokenHash      string
	CSRFTokenHash  string
	SessionVersion uint32
	IP             string
	UserAgent      string
	ExpiresAt      time.Time
	User           User
}

// Port is a single host-to-container port mapping.
type Port struct {
	Host      int    `json:"host"`
	Container int    `json:"container"`
	Protocol  string `json:"protocol"`
	HostIP    string `json:"hostIp,omitempty"`
}

// Volume is a structured Docker mount. SourceType is workspace, code, host or volume.
type Volume struct {
	Source     string `json:"source"`
	SourceType string `json:"sourceType"`
	Target     string `json:"target"`
	ReadOnly   bool   `json:"readOnly"`
}

// PrepareDir is a directory created or chmod-ed before a deploy. Path is
// relative to Base for workspace/code and absolute for host.
type PrepareDir struct {
	Base      string `json:"base"`
	Path      string `json:"path"`
	Mode      string `json:"mode,omitempty"`
	Recursive bool   `json:"recursive"`
	DirMode   string `json:"dirMode,omitempty"`
	FileMode  string `json:"fileMode,omitempty"`
}

// ManagedFile is a complete file supplied outside Git and written before deploy.
type ManagedFile struct {
	Base       string    `json:"base,omitempty"`
	Path       string    `json:"path"`
	Content    string    `json:"content,omitempty"`
	Mode       string    `json:"mode,omitempty"`
	HasContent bool      `json:"hasContent,omitempty"`
	Size       int       `json:"size,omitempty"`
	UpdatedAt  time.Time `json:"updatedAt,omitempty"`
}

// Project is the generic single-container specification.
type Project struct {
	ID            uint64            `json:"id"`
	Name          string            `json:"name"`
	ContainerName string            `json:"containerName"`
	Env           string            `json:"env"`
	Mode          string            `json:"mode"`
	Runtime       string            `json:"runtime"`
	ImageMode     string            `json:"imageMode"`
	ImageRepo     string            `json:"imageRepo"`
	ImageTag      string            `json:"imageTag"`
	BuildContext  string            `json:"buildContext"`
	Dockerfile    string            `json:"dockerfile"`
	GitEnabled    bool              `json:"gitEnabled"`
	GitURL        string            `json:"gitUrl"`
	GitRemote     string            `json:"gitRemote"`
	GitBranch     string            `json:"gitBranch"`
	GitSubmodules bool              `json:"gitSubmodules"`
	WorkspacePath string            `json:"workspacePath"`
	CodePath      string            `json:"codePath"`
	WorkingDir    string            `json:"workingDir"`
	Ports         []Port            `json:"ports"`
	EnvVars       map[string]string `json:"envVars"`
	SecretEnvKeys []string          `json:"secretEnvKeys"`
	Volumes       []Volume          `json:"volumes"`
	PrepareDirs   []PrepareDir      `json:"prepareDirs"`
	ManagedFiles  []ManagedFile     `json:"managedFiles,omitempty"`
	RestartPolicy string            `json:"restartPolicy"`
	Notes         string            `json:"notes"`
	Version       uint32            `json:"version"`
	CreatedAt     time.Time         `json:"createdAt"`
	UpdatedAt     time.Time         `json:"updatedAt"`
}

// ImageReference returns the persisted image reference.
func (p *Project) ImageReference() string {
	if p.ImageRepo == "" {
		return ""
	}
	if p.ImageTag == "" || imageRepoContainsTag(p.ImageRepo) {
		return p.ImageRepo
	}
	return p.ImageRepo + ":" + p.ImageTag
}

func imageRepoContainsTag(value string) bool {
	if strings.Contains(value, "@") {
		return true
	}
	return strings.LastIndex(value, ":") > strings.LastIndex(value, "/")
}

// ImageRepoContainsTag reports whether an image repository already carries a
// tag or digest, in which case ImageTag must not be appended.
func ImageRepoContainsTag(value string) bool {
	return imageRepoContainsTag(strings.TrimSpace(value))
}

// JSONValue marshals a project field into the representation stored in MySQL.
func JSONValue(value any) ([]byte, error) {
	if value == nil {
		return []byte("null"), nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("marshal json: %w", err)
	}
	return data, nil
}

// Job records an asynchronous operation.
type Job struct {
	ID               uint64          `json:"id"`
	ProjectID        *uint64         `json:"projectId,omitempty"`
	ProjectName      string          `json:"projectName"`
	ProjectVersion   *uint32         `json:"projectVersion,omitempty"`
	OperatorUserID   *uint64         `json:"operatorUserId,omitempty"`
	OperatorUsername string          `json:"operatorUsername"`
	Type             string          `json:"type"`
	Status           string          `json:"status"`
	Summary          string          `json:"summary"`
	Input            json.RawMessage `json:"input,omitempty"`
	Log              string          `json:"-"`
	LogTruncated     bool            `json:"logTruncated"`
	Result           json.RawMessage `json:"result,omitempty"`
	OperatorIP       string          `json:"operatorIp"`
	QueuedAt         time.Time       `json:"queuedAt"`
	StartedAt        *time.Time      `json:"startedAt,omitempty"`
	FinishedAt       *time.Time      `json:"finishedAt,omitempty"`
	DurationMS       uint64          `json:"durationMs"`
}

// AuditLog records an authenticated action.
type AuditLog struct {
	ID               uint64    `json:"id"`
	ProjectID        *uint64   `json:"projectId,omitempty"`
	ProjectName      string    `json:"projectName"`
	OperatorUserID   *uint64   `json:"operatorUserId,omitempty"`
	OperatorUsername string    `json:"operatorUsername"`
	JobID            *uint64   `json:"jobId,omitempty"`
	Action           string    `json:"action"`
	Result           string    `json:"result"`
	Detail           string    `json:"detail"`
	OperatorIP       string    `json:"operatorIp"`
	CreatedAt        time.Time `json:"createdAt"`
}

// ListOptions controls paginated list queries.
type ListOptions struct {
	Page     int
	PageSize int
	Query    string
	Status   string
	Type     string
	Action   string
	Result   string
	Project  uint64
}

// Page is a generic paginated response.
type Page[T any] struct {
	Items    []T   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"pageSize"`
}
