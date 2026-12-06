package api

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"docker-ops-tool/internal/auth"
	"docker-ops-tool/internal/database"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func (s *Server) handleTerminal(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	user := currentUser(c)
	if user == nil {
		abortAPI(c, http.StatusUnauthorized, "unauthorized", "请先登录", nil)
		return
	}
	if user.Role == database.RoleOperator && !s.cfg.OperatorCanTerminal {
		abortAPI(c, http.StatusForbidden, "forbidden", "当前配置不允许普通用户进入容器终端", nil)
		return
	}
	project, err := s.projects.GetProject(c.Request.Context(), id)
	if err != nil {
		abortAPI(c, http.StatusNotFound, "project_not_found", "项目不存在", nil)
		return
	}
	upgrader := websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin: func(r *http.Request) bool {
			origin := r.Header.Get("Origin")
			return origin != "" && auth.ValidateOrigin(r)
		},
	}
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	sessionCookie, err := c.Cookie(auth.SessionCookieName)
	if err != nil || sessionCookie == "" {
		_ = conn.Close()
		return
	}
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	go s.watchSession(ctx, cancel, sessionCookie, func() {
		_ = conn.Close()
	})
	cols := parseWSNumber(c.Query("cols"), 120)
	rows := parseWSNumber(c.Query("rows"), 32)
	ip := clientIP(c)
	audit := func(action, result, detail string) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.writeAudit(ctx, user, ip, action, result, detail, &project.ID, project.Name, nil); err != nil {
			slog.Error("write terminal audit failed", "action", action, "result", result, "project_id", project.ID, "error", err)
		}
	}
	s.terminal.Handle(ctx, conn, project, user, ip, uint16(cols), uint16(rows), audit)
}

func (s *Server) watchSession(ctx context.Context, cancel context.CancelFunc, cookie string, closeFn func()) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			checkCtx, checkCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, _, err := s.auth.Authenticate(checkCtx, cookie)
			checkCancel()
			if err != nil {
				if closeFn != nil {
					closeFn()
				}
				cancel()
				return
			}
		}
	}
}

func parseWSNumber(value string, fallback int) int {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}
