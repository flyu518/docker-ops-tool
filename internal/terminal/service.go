package terminal

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"sync"
	"time"

	"docker-ops-tool/internal/config"
	"docker-ops-tool/internal/database"
	"docker-ops-tool/internal/docker"
	"docker-ops-tool/internal/projects"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"
)

const maxMessageBytes = 1 << 20

// AuditFunc records terminal lifecycle events.
type AuditFunc func(action, result, detail string)

// Service owns terminal session accounting and PTY bridging.
type Service struct {
	cfg      *config.Config
	projects *projects.Service
	docker   projects.DockerAPI
	mu       sync.Mutex
	sessions map[uint64]int
}

// NewService creates a terminal service.
func NewService(cfg *config.Config, projectService *projects.Service, dockerAPI projects.DockerAPI) *Service {
	return &Service{cfg: cfg, projects: projectService, docker: dockerAPI, sessions: map[uint64]int{}}
}

// TryAcquire reserves one terminal slot for a user.
func (s *Service) TryAcquire(userID uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions[userID] >= s.cfg.TerminalMaxSessions {
		return false
	}
	s.sessions[userID]++
	return true
}

// Release returns a terminal slot.
func (s *Service) Release(userID uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions[userID] > 0 {
		s.sessions[userID]--
	}
	if s.sessions[userID] == 0 {
		delete(s.sessions, userID)
	}
}

type clientMessage struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Cols uint16 `json:"cols,omitempty"`
	Rows uint16 `json:"rows,omitempty"`
}

type serverMessage struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Code int    `json:"code,omitempty"`
}

// Handle bridges one authenticated WebSocket connection to a container PTY.
func (s *Service) Handle(ctx context.Context, conn *websocket.Conn, project *database.Project, user *database.User, ip string, cols, rows uint16, audit AuditFunc) {
	reason := "client closed"
	defer func() {
		_ = conn.Close()
		if audit != nil {
			audit("terminal.close", "success", fmt.Sprintf("project=%s reason=%s", project.Name, reason))
		}
	}()
	if !s.TryAcquire(user.ID) {
		_ = conn.WriteJSON(serverMessage{Type: "exit", Code: 1, Data: base64.StdEncoding.EncodeToString([]byte("too many terminal sessions\n"))})
		reason = "session limit"
		return
	}
	defer s.Release(user.ID)
	if cols < 20 || cols > 500 {
		cols = 120
	}
	if rows < 5 || rows > 300 {
		rows = 32
	}
	container, err := s.docker.Inspect(ctx, project.ContainerName)
	if err != nil || container.State != "running" {
		_ = conn.WriteJSON(serverMessage{Type: "exit", Code: 1, Data: base64.StdEncoding.EncodeToString([]byte("container is not running\n"))})
		reason = "container not running"
		return
	}
	if project.Mode == database.ModeManaged && container.Labels[docker.LabelProjectID] != strconv.FormatUint(project.ID, 10) {
		_ = conn.WriteJSON(serverMessage{Type: "exit", Code: 1, Data: base64.StdEncoding.EncodeToString([]byte("container is not owned by this project\n"))})
		reason = "container ownership mismatch"
		return
	}
	shell, err := s.docker.DetectShell(ctx, project.ContainerName)
	if err != nil {
		_ = conn.WriteJSON(serverMessage{Type: "exit", Code: 1, Data: base64.StdEncoding.EncodeToString([]byte(err.Error() + "\n"))})
		reason = "shell unavailable"
		return
	}
	ptyCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := s.docker.ExecCommand(ptyCtx, project.ContainerName, shell, s.cfg.TerminalUser)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	file, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		_ = conn.WriteJSON(serverMessage{Type: "exit", Code: 1, Data: base64.StdEncoding.EncodeToString([]byte(err.Error() + "\n"))})
		reason = "pty start failed"
		return
	}
	defer func() {
		_ = file.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}()
	if audit != nil {
		audit("terminal.open", "success", fmt.Sprintf("project=%s shell=%s user=%s", project.Name, shell, user.Username))
	}

	writeMu := sync.Mutex{}
	writeJSON := func(message serverMessage) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteJSON(message)
	}
	var closeOnce sync.Once
	closeWithReason := func(value string, code int) {
		closeOnce.Do(func() {
			reason = value
			_ = writeJSON(serverMessage{Type: "exit", Code: code, Data: base64.StdEncoding.EncodeToString([]byte(value + "\n"))})
			_ = file.Close()
			_ = conn.Close()
		})
	}

	idle := time.NewTimer(s.cfg.TerminalIdleTimeout)
	defer idle.Stop()
	resetIdle := func() {
		if !idle.Stop() {
			select {
			case <-idle.C:
			default:
			}
		}
		idle.Reset(s.cfg.TerminalIdleTimeout)
	}
	go func() {
		select {
		case <-idle.C:
			closeWithReason("idle timeout", 0)
			cancel()
		case <-ptyCtx.Done():
		}
	}()

	outputDone := make(chan struct{})
	go func() {
		defer close(outputDone)
		buffer := make([]byte, 8192)
		for {
			n, readErr := file.Read(buffer)
			if n > 0 {
				resetIdle()
				payload := base64.StdEncoding.EncodeToString(buffer[:n])
				if err := writeJSON(serverMessage{Type: "output", Data: payload}); err != nil {
					closeWithReason("write failed", 1)
					return
				}
			}
			if readErr != nil {
				if errors.Is(readErr, io.EOF) {
					closeWithReason("shell exited", 0)
				} else {
					closeWithReason("shell closed", 1)
				}
				return
			}
		}
	}()

	conn.SetReadLimit(maxMessageBytes)
readLoop:
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			closeWithReason("client disconnected", 0)
			break
		}
		resetIdle()
		var message clientMessage
		if err := json.Unmarshal(data, &message); err != nil {
			closeWithReason("invalid terminal message", 1)
			break
		}
		switch message.Type {
		case "input":
			decoded, err := base64.StdEncoding.DecodeString(message.Data)
			if err != nil {
				closeWithReason("invalid input encoding", 1)
				break readLoop
			}
			if _, err := file.Write(decoded); err != nil {
				closeWithReason("terminal write failed", 1)
				break readLoop
			}
		case "resize":
			if message.Cols < 20 || message.Cols > 500 || message.Rows < 5 || message.Rows > 300 {
				continue
			}
			_ = pty.Setsize(file, &pty.Winsize{Cols: message.Cols, Rows: message.Rows})
		}
	}
	cancel()
	<-outputDone
}
