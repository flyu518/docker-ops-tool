package projects

import (
	"encoding/json"
	"time"

	"docker-ops-tool/internal/database"
	"docker-ops-tool/internal/docker"
)

const (
	StatusRunning  = "running"
	StatusStopped  = "stopped"
	StatusError    = "error"
	StatusMissing  = "missing"
	StatusConflict = "conflict"
	StatusUnknown  = "unknown"
)

// View is the API-facing project summary/detail.
type View struct {
	ID            uint64               `json:"id"`
	Name          string               `json:"name"`
	ContainerName string               `json:"containerName"`
	Env           string               `json:"env"`
	Mode          string               `json:"mode"`
	Runtime       string               `json:"runtime"`
	Image         string               `json:"image"`
	ImageMode     string               `json:"imageMode"`
	Version       uint32               `json:"version"`
	Status        string               `json:"status"`
	RunningFor    string               `json:"runningFor,omitempty"`
	Health        string               `json:"health,omitempty"`
	ContainerID   string               `json:"containerId,omitempty"`
	Ports         []docker.PortBinding `json:"ports,omitempty"`
	CPUPerc       string               `json:"cpuPerc,omitempty"`
	MemUsage      string               `json:"memUsage,omitempty"`
	RestartCount  int                  `json:"restartCount"`
	Drift         []string             `json:"drift,omitempty"`
	Error         string               `json:"error,omitempty"`
	Busy          bool                 `json:"busy"`
	ActiveJobID   *uint64              `json:"activeJobId,omitempty"`
	CreatedAt     time.Time            `json:"createdAt,omitempty"`
	UpdatedAt     time.Time            `json:"updatedAt,omitempty"`
	StartedAt     *time.Time           `json:"startedAt,omitempty"`
	Project       *database.Project    `json:"project,omitempty"`
}

// DeployRequest is the deploy API body.
type DeployRequest struct {
	Version          uint32 `json:"version"`
	ConfirmReset     bool   `json:"confirmReset"`
	ConfirmSpecDrift bool   `json:"confirmSpecDrift"`
	ClaimExisting    bool   `json:"claimExisting"`
}

// DeploySnapshot is the immutable input persisted in jobs.input (masked).
type DeploySnapshot struct {
	Project          database.Project `json:"project"`
	ConfirmReset     bool             `json:"confirmReset"`
	ConfirmSpecDrift bool             `json:"confirmSpecDrift"`
	ClaimExisting    bool             `json:"claimExisting"`
	RequestedBy      string           `json:"requestedBy"`
	RequestedIP      string           `json:"requestedIp"`
}

// DeployResult is written to jobs.result.
type DeployResult struct {
	Commit       string `json:"commit,omitempty"`
	ImageID      string `json:"imageId,omitempty"`
	ContainerID  string `json:"containerId,omitempty"`
	RolledBack   bool   `json:"rolledBack"`
	RollbackNote string `json:"rollbackNote,omitempty"`
}

// BatchResult is one item in a batch response.
type BatchResult struct {
	ProjectID   uint64 `json:"projectId"`
	ProjectName string `json:"projectName"`
	Status      string `json:"status"`
	Message     string `json:"message"`
}

// MarshalDeployInput makes a redacted snapshot for job persistence.
func MarshalDeployInput(snapshot DeploySnapshot, secretKeys []string) (json.RawMessage, error) {
	copyProject := snapshot.Project
	copyProject.EnvVars = MaskEnv(copyProject.EnvVars, copyProject.SecretEnvKeys)
	copyProject.ManagedFiles = MaskManagedFiles(copyProject.ManagedFiles)
	snapshot.Project = copyProject
	return json.Marshal(snapshot)
}

// MaskEnv replaces secret values with a fixed marker.
func MaskEnv(values map[string]string, keys []string) map[string]string {
	secret := make(map[string]bool, len(keys))
	for _, key := range keys {
		secret[key] = true
	}
	result := make(map[string]string, len(values))
	for key, value := range values {
		if secret[key] {
			result[key] = "********"
		} else {
			result[key] = value
		}
	}
	return result
}

// MaskProject returns a copy safe for API responses: secret environment
// values are replaced and managed file contents are removed.
func MaskProject(project *database.Project) *database.Project {
	copyProject := *project
	copyProject.EnvVars = MaskEnv(project.EnvVars, project.SecretEnvKeys)
	copyProject.ManagedFiles = MaskManagedFiles(project.ManagedFiles)
	return &copyProject
}

// MaskManagedFiles returns metadata only and never includes saved file contents.
func MaskManagedFiles(files []database.ManagedFile) []database.ManagedFile {
	if files == nil {
		return nil
	}
	result := make([]database.ManagedFile, len(files))
	for index, file := range files {
		file.Content = ""
		result[index] = file
	}
	return result
}
