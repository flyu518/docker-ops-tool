package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"docker-ops-tool/internal/auth"
	"docker-ops-tool/internal/config"
	"docker-ops-tool/internal/database"
	"docker-ops-tool/internal/docker"
	"docker-ops-tool/internal/jobs"
	"docker-ops-tool/internal/metrics"
	"docker-ops-tool/internal/projects"
	"docker-ops-tool/internal/terminal"
	webassets "docker-ops-tool/web"

	"github.com/gin-gonic/gin"
)

const (
	ctxUserKey    = "ops.user"
	ctxSessionKey = "ops.session"
	ctxCSRFKey    = "ops.csrf"

	defaultMaxRequestBodyBytes int64 = 1 << 20
	projectMaxRequestBodyBytes int64 = 16 << 20
)

// ReadyFunc is the application readiness probe.
type ReadyFunc func(context.Context) error

// Server owns the Gin router and all HTTP handlers.
type Server struct {
	cfg      *config.Config
	store    *database.Store
	auth     *auth.Service
	projects *projects.Service
	jobs     *jobs.Manager
	metrics  *metrics.Collector
	terminal *terminal.Service
	docker   *docker.Client
	ready    ReadyFunc
	router   *gin.Engine
	static   fs.FS
}

// NewServer constructs the HTTP server.
func NewServer(cfg *config.Config, store *database.Store, authSvc *auth.Service, projectSvc *projects.Service, jobMgr *jobs.Manager, collector *metrics.Collector, terminalSvc *terminal.Service, dockerClient *docker.Client, ready ReadyFunc) (*Server, error) {
	staticFS, err := fs.Sub(webassets.FS, "static")
	if err != nil {
		return nil, fmt.Errorf("static assets: %w", err)
	}
	server := &Server{
		cfg: cfg, store: store, auth: authSvc, projects: projectSvc, jobs: jobMgr,
		metrics: collector, terminal: terminalSvc, docker: dockerClient, ready: ready, static: staticFS,
	}
	server.router = server.buildRouter()
	return server, nil
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	return s.router
}

func (s *Server) buildRouter() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.Use(gin.Recovery())
	router.Use(s.securityHeaders())
	router.Use(s.requestBodyLimit())

	router.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	router.GET("/readyz", s.handleReady)
	router.GET("/", s.serveIndex)
	router.GET("/index.html", s.serveIndex)
	router.GET("/app.js", s.serveStaticFile("app.js"))
	router.GET("/style.css", s.serveStaticFile("style.css"))
	router.GET("/vendor/*filepath", s.serveVendor)

	router.POST("/api/auth/login", s.handleLogin)

	protected := router.Group("/api")
	protected.Use(s.requireAuth())
	{
		protected.GET("/auth/me", s.handleMe)
		protected.POST("/auth/logout", s.requireCSRF(), s.handleLogout)
		protected.POST("/auth/change-password", s.requireCSRF(), s.handleChangePassword)

		afterPassword := protected.Group("")
		afterPassword.Use(s.requirePasswordChanged())
		{
			afterPassword.GET("/projects", s.handleListProjects)
			afterPassword.GET("/projects/:id", s.handleGetProject)
			afterPassword.GET("/projects/:id/edit", s.adminOnly(), s.handleEditProject)
			afterPassword.GET("/projects/:id/copy-preview", s.adminOnly(), s.handleProjectCopyPreview)
			afterPassword.GET("/projects/:id/managed-files", s.adminOnly(), s.handleProjectManagedFiles)
			afterPassword.POST("/projects", s.adminOnly(), s.requireCSRF(), s.handleCreateProject)
			afterPassword.PUT("/projects/:id", s.adminOnly(), s.requireCSRF(), s.handleUpdateProject)
			afterPassword.DELETE("/projects/:id", s.adminOnly(), s.requireCSRF(), s.handleDeleteProject)
			afterPassword.POST("/projects/batch", s.requireCSRF(), s.handleBatch)
			afterPassword.POST("/projects/:id/start", s.requireCSRF(), s.handleStartProject)
			afterPassword.POST("/projects/:id/stop", s.requireCSRF(), s.handleStopProject)
			afterPassword.POST("/projects/:id/restart", s.requireCSRF(), s.handleRestartProject)
			afterPassword.POST("/projects/:id/deploy", s.requireCSRF(), s.handleDeployProject)
			afterPassword.GET("/projects/:id/logs", s.handleProjectLogs)
			afterPassword.GET("/projects/:id/terminal", s.handleTerminal)

			afterPassword.GET("/containers/discover", s.adminOnly(), s.handleDiscoverContainers)
			afterPassword.POST("/containers/:name/adopt", s.adminOnly(), s.requireCSRF(), s.handleAdoptContainer)

			afterPassword.GET("/jobs", s.handleListJobs)
			afterPassword.GET("/jobs/:id", s.handleGetJob)
			afterPassword.GET("/jobs/:id/stream", s.handleJobStream)

			afterPassword.GET("/system", s.handleSystem)
			afterPassword.GET("/system/disk", s.handleSystemDisk)

			admin := afterPassword.Group("")
			admin.Use(s.adminOnly())
			{
				admin.GET("/users", s.handleListUsers)
				admin.POST("/users", s.requireCSRF(), s.handleCreateUser)
				admin.PATCH("/users/:id/status", s.requireCSRF(), s.handleUserStatus)
				admin.POST("/users/:id/reset-password", s.requireCSRF(), s.handleResetPassword)
				admin.GET("/audit", s.handleListAudit)
			}
		}
	}
	router.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			abortAPI(c, http.StatusNotFound, "not_found", "接口不存在", nil)
			return
		}
		s.serveIndex(c)
	})
	return router
}

func (s *Server) securityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.Header("Cache-Control", "no-store")
		}
		c.Next()
	}
}

// requestBodyLimitFor 返回指定路由允许的最大写请求体字节数。
func requestBodyLimitFor(method, routePath string) int64 {
	if (method == http.MethodPost && routePath == "/api/projects") || (method == http.MethodPut && routePath == "/api/projects/:id") {
		return projectMaxRequestBodyBytes
	}
	return defaultMaxRequestBodyBytes
}

// requestBodyLimit 为写请求设置基于路由的请求体上限。
func (s *Server) requestBodyLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if c.Request.Body != nil {
				c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, requestBodyLimitFor(c.Request.Method, c.FullPath()))
			}
		}
		c.Next()
	}
}

func (s *Server) requireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		cookie, err := c.Cookie(auth.SessionCookieName)
		if err != nil || cookie == "" {
			abortAPI(c, http.StatusUnauthorized, "unauthorized", "请先登录", nil)
			c.Abort()
			return
		}
		session, csrf, err := s.auth.Authenticate(c.Request.Context(), cookie)
		if err != nil {
			s.auth.ClearSessionCookie(c.Writer)
			abortAPI(c, http.StatusUnauthorized, "unauthorized", "登录已失效，请重新登录", nil)
			c.Abort()
			return
		}
		c.Set(ctxUserKey, &session.User)
		c.Set(ctxSessionKey, session)
		c.Set(ctxCSRFKey, csrf)
		c.Next()
	}
}

func (s *Server) requirePasswordChanged() gin.HandlerFunc {
	return func(c *gin.Context) {
		user := currentUser(c)
		if user == nil {
			abortAPI(c, http.StatusUnauthorized, "unauthorized", "请先登录", nil)
			c.Abort()
			return
		}
		if user.MustChangePassword {
			abortAPI(c, http.StatusForbidden, "password_change_required", "首次登录必须修改密码", nil)
			c.Abort()
			return
		}
		c.Next()
	}
}

func (s *Server) requireCSRF() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !auth.ValidateOrigin(c.Request) {
			abortAPI(c, http.StatusForbidden, "origin_mismatch", "请求来源校验失败", nil)
			c.Abort()
			return
		}
		expectedValue, ok := c.Get(ctxCSRFKey)
		expected, valid := expectedValue.(string)
		if !ok || !valid || expected == "" {
			abortAPI(c, http.StatusForbidden, "csrf_failed", "CSRF 校验失败", nil)
			c.Abort()
			return
		}
		provided := c.GetHeader("X-CSRF-Token")
		if provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
			abortAPI(c, http.StatusForbidden, "csrf_failed", "CSRF 校验失败", nil)
			c.Abort()
			return
		}
		c.Next()
	}
}

func (s *Server) adminOnly() gin.HandlerFunc {
	return func(c *gin.Context) {
		user := currentUser(c)
		if user == nil || user.Role != database.RoleAdmin {
			abortAPI(c, http.StatusForbidden, "forbidden", "没有权限执行此操作", nil)
			c.Abort()
			return
		}
		c.Next()
	}
}

func currentUser(c *gin.Context) *database.User {
	value, ok := c.Get(ctxUserKey)
	if !ok {
		return nil
	}
	user, _ := value.(*database.User)
	if user == nil {
		return nil
	}
	return user
}

func currentSession(c *gin.Context) *database.SessionWithUser {
	value, ok := c.Get(ctxSessionKey)
	if !ok {
		return nil
	}
	session, _ := value.(*database.SessionWithUser)
	if session == nil {
		return nil
	}
	return session
}

func (s *Server) handleReady(c *gin.Context) {
	if s.ready == nil {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if err := s.ready(ctx); err != nil {
		abortAPI(c, http.StatusServiceUnavailable, "not_ready", "服务尚未就绪", gin.H{"reason": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ready"})
}

func (s *Server) serveIndex(c *gin.Context) {
	data, err := fs.ReadFile(s.static, "index.html")
	if err != nil {
		abortAPI(c, http.StatusInternalServerError, "static_error", "前端资源缺失", nil)
		return
	}
	setNoStore(c)
	c.Data(http.StatusOK, "text/html; charset=utf-8", data)
}

func (s *Server) serveStaticFile(name string) gin.HandlerFunc {
	return func(c *gin.Context) {
		s.serveStaticAsset(c, name, false)
	}
}

func (s *Server) serveVendor(c *gin.Context) {
	path := strings.TrimPrefix(c.Param("filepath"), "/")
	if path == "" || strings.Contains(path, "..") {
		abortAPI(c, http.StatusNotFound, "not_found", "资源不存在", nil)
		return
	}
	// 只有显式带版本参数时才允许长期缓存；否则浏览器必须重新校验。
	s.serveStaticAsset(c, "vendor/"+path, c.Query("v") != "")
}

func (s *Server) serveStaticAsset(c *gin.Context, name string, immutable bool) {
	data, err := fs.ReadFile(s.static, name)
	if err != nil {
		abortAPI(c, http.StatusNotFound, "not_found", "资源不存在", nil)
		return
	}
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256(data))
	c.Header("ETag", etag)
	if immutable {
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		c.Header("Cache-Control", "public, max-age=0, must-revalidate")
	}
	if etagMatches(c.GetHeader("If-None-Match"), etag) {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, contentTypeFor(name), data)
}

func etagMatches(header, etag string) bool {
	for _, value := range strings.Split(header, ",") {
		value = strings.TrimSpace(value)
		if value == "*" || value == etag || value == "W/"+etag {
			return true
		}
	}
	return false
}

func setNoStore(c *gin.Context) {
	c.Header("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")
}

func contentTypeFor(name string) string {
	switch {
	case strings.HasSuffix(name, ".js"):
		return "application/javascript; charset=utf-8"
	case strings.HasSuffix(name, ".css"):
		return "text/css; charset=utf-8"
	case strings.HasSuffix(name, ".html"):
		return "text/html; charset=utf-8"
	case strings.HasSuffix(name, ".json"):
		return "application/json; charset=utf-8"
	case strings.HasSuffix(name, ".svg"):
		return "image/svg+xml"
	case strings.HasSuffix(name, ".png"):
		return "image/png"
	case strings.HasSuffix(name, ".woff2"):
		return "font/woff2"
	default:
		return "application/octet-stream"
	}
}

func parseUintParam(c *gin.Context, name string) (uint64, bool) {
	value, err := strconv.ParseUint(c.Param(name), 10, 64)
	if err != nil {
		abortAPI(c, http.StatusBadRequest, "invalid_argument", name+" 参数无效", nil)
		return 0, false
	}
	return value, true
}

func clientIP(c *gin.Context) string {
	return auth.ClientIP(c.Request)
}

func (s *Server) writeAudit(ctx context.Context, user *database.User, ip, action, result, detail string, projectID *uint64, projectName string, jobID *uint64) error {
	audit := &database.AuditLog{
		ProjectID: projectID, ProjectName: projectName, OperatorUsername: "", Action: action,
		Result: result, Detail: detail, OperatorIP: ip, JobID: jobID,
	}
	if user != nil {
		audit.OperatorUserID = &user.ID
		audit.OperatorUsername = user.Username
	}
	return s.store.InsertAudit(ctx, audit)
}

func auditEntry(c *gin.Context, s *Server, projectID *uint64, projectName, action, detail string) bool {
	if err := s.writeAudit(c.Request.Context(), currentUser(c), clientIP(c), action, "requested", detail, projectID, projectName, nil); err != nil {
		abortAPI(c, http.StatusInternalServerError, "audit_failed", "审计写入失败，操作已拒绝", nil)
		return false
	}
	return true
}

func auditResult(c *gin.Context, s *Server, projectID *uint64, projectName, action, result, detail string, jobID *uint64) {
	if err := s.writeAudit(c.Request.Context(), currentUser(c), clientIP(c), action, result, detail, projectID, projectName, jobID); err != nil {
		slog.Error("write audit result failed", "action", action, "result", result, "project_id", projectID, "job_id", jobID, "error", err)
	}
}
