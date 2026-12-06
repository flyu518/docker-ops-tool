package api

import (
	"errors"
	"net/http"
	"strings"

	"docker-ops-tool/internal/auth"
	"docker-ops-tool/internal/database"

	"github.com/gin-gonic/gin"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(c *gin.Context) {
	if !auth.ValidateOrigin(c.Request) {
		abortAPI(c, http.StatusForbidden, "origin_mismatch", "请求来源校验失败", nil)
		return
	}
	var request loginRequest
	if !bindJSON(c, &request) {
		return
	}
	request.Username = strings.TrimSpace(request.Username)
	if request.Username == "" || request.Password == "" {
		abortAPI(c, http.StatusBadRequest, "invalid_argument", "用户名和密码不能为空", nil)
		return
	}
	ip := auth.ClientIP(c.Request)
	userAgent := c.Request.UserAgent()
	result, err := s.auth.Login(c.Request.Context(), request.Username, request.Password, ip, userAgent)
	if err != nil {
		action := "auth.login"
		if auditErr := s.writeAudit(c.Request.Context(), nil, ip, action, "failed", "username="+request.Username, nil, "", nil); auditErr != nil {
			abortAPI(c, http.StatusInternalServerError, "audit_failed", "审计写入失败，登录已拒绝", nil)
			return
		}
		switch {
		case errors.Is(err, auth.ErrRateLimited):
			abortAPI(c, http.StatusTooManyRequests, "rate_limited", "登录尝试过于频繁，请稍后再试", nil)
		case errors.Is(err, auth.ErrInvalidCredentials):
			abortAPI(c, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误", nil)
		default:
			abortAPI(c, http.StatusInternalServerError, "login_failed", "登录失败", nil)
		}
		return
	}
	if err := s.writeAudit(c.Request.Context(), result.User, ip, "auth.login", "success", "", nil, "", nil); err != nil {
		_ = s.auth.RevokeRawToken(c.Request.Context(), result.Token)
		abortAPI(c, http.StatusInternalServerError, "audit_failed", "审计写入失败，登录已拒绝", nil)
		return
	}
	s.auth.SetSessionCookie(c.Writer, result.Token, result.ExpiresAt)
	c.JSON(http.StatusOK, gin.H{
		"user":        result.User,
		"csrfToken":   result.CSRFToken,
		"expiresAt":   result.ExpiresAt,
		"permissions": s.permissions(result.User),
	})
}

func (s *Server) handleMe(c *gin.Context) {
	user := currentUser(c)
	if user == nil {
		abortAPI(c, http.StatusUnauthorized, "unauthorized", "请先登录", nil)
		return
	}
	csrfValue, ok := c.Get(ctxCSRFKey)
	csrf, valid := csrfValue.(string)
	if !ok || !valid || csrf == "" {
		abortAPI(c, http.StatusInternalServerError, "csrf_missing", "CSRF 状态缺失，请重新登录", nil)
		return
	}
	response := gin.H{
		"user":        user,
		"csrfToken":   csrf,
		"permissions": s.permissions(user),
	}
	c.JSON(http.StatusOK, response)
}

func (s *Server) handleLogout(c *gin.Context) {
	session := currentSession(c)
	if session != nil {
		_ = s.auth.Logout(c.Request.Context(), session.TokenHash)
	}
	s.auth.ClearSessionCookie(c.Writer)
	auditResult(c, s, nil, "", "auth.logout", "success", "", nil)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

type changePasswordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

func (s *Server) handleChangePassword(c *gin.Context) {
	var request changePasswordRequest
	if !bindJSON(c, &request) {
		return
	}
	user := currentUser(c)
	if err := s.auth.ChangePassword(c.Request.Context(), user, request.CurrentPassword, request.NewPassword); err != nil {
		result := "failed"
		auditResult(c, s, nil, "", "auth.change_password", result, "", nil)
		switch {
		case errors.Is(err, auth.ErrInvalidCredentials):
			abortAPI(c, http.StatusBadRequest, "invalid_password", "当前密码不正确", nil)
		case errors.Is(err, auth.ErrPasswordPolicy):
			abortAPI(c, http.StatusBadRequest, "password_policy", err.Error(), nil)
		default:
			abortAPI(c, http.StatusInternalServerError, "change_failed", "修改密码失败", nil)
		}
		return
	}
	session := currentSession(c)
	if session != nil {
		_ = s.auth.Logout(c.Request.Context(), session.TokenHash)
	}
	s.auth.ClearSessionCookie(c.Writer)
	auditResult(c, s, nil, "", "auth.change_password", "success", "", nil)
	c.JSON(http.StatusOK, gin.H{"ok": true, "message": "密码已修改，请重新登录"})
}

func (s *Server) permissions(user *database.User) gin.H {
	return gin.H{
		"canDeploy":   user != nil && (user.Role == database.RoleAdmin || s.cfg.OperatorCanDeploy),
		"canTerminal": user != nil && (user.Role == database.RoleAdmin || s.cfg.OperatorCanTerminal),
		"isAdmin":     user != nil && user.Role == database.RoleAdmin,
	}
}
