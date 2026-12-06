package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"docker-ops-tool/internal/auth"
	"docker-ops-tool/internal/database"

	"github.com/gin-gonic/gin"
)

func (s *Server) handleListUsers(c *gin.Context) {
	users, err := s.store.ListUsers(c.Request.Context())
	if err != nil {
		abortAPI(c, http.StatusInternalServerError, "list_users_failed", "读取用户失败", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": users})
}

type createUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleCreateUser(c *gin.Context) {
	var request createUserRequest
	if !bindJSON(c, &request) {
		return
	}
	request.Username = strings.ToLower(strings.TrimSpace(request.Username))
	if !auth.ValidUsername(request.Username) {
		abortAPI(c, http.StatusBadRequest, "invalid_username", "用户名必须为 3-32 位小写字母、数字、点、下划线或短横线", nil)
		return
	}
	hash, err := auth.HashPassword(request.Password)
	if err != nil {
		abortAPI(c, http.StatusBadRequest, "password_policy", err.Error(), nil)
		return
	}
	if !auditEntry(c, s, nil, "", "user.create", "username="+request.Username) {
		return
	}
	user, err := s.store.CreateUser(c.Request.Context(), request.Username, hash, database.RoleOperator, true)
	if err != nil {
		auditResult(c, s, nil, "", "user.create", "failed", err.Error(), nil)
		if errors.Is(err, database.ErrDuplicate) {
			abortAPI(c, http.StatusConflict, "duplicate_username", "用户名已存在", nil)
			return
		}
		abortAPI(c, http.StatusInternalServerError, "create_user_failed", "创建用户失败", nil)
		return
	}
	auditResult(c, s, nil, "", "user.create", "success", "username="+user.Username, nil)
	c.JSON(http.StatusCreated, gin.H{"user": user})
}

type userStatusRequest struct {
	Disabled bool `json:"disabled"`
}

func (s *Server) handleUserStatus(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	var request userStatusRequest
	if !bindJSON(c, &request) {
		return
	}
	target, err := s.store.GetUserByID(c.Request.Context(), id)
	if err != nil {
		abortAPI(c, http.StatusNotFound, "user_not_found", "用户不存在", nil)
		return
	}
	actor := currentUser(c)
	if target.ID == actor.ID {
		abortAPI(c, http.StatusBadRequest, "invalid_target", "不能禁用自己", nil)
		return
	}
	if target.Role == database.RoleAdmin {
		abortAPI(c, http.StatusForbidden, "forbidden", "不能修改管理员状态", nil)
		return
	}
	if !auditEntry(c, s, nil, "", "user.status", "username="+target.Username+" disabled="+strconv.FormatBool(request.Disabled)) {
		return
	}
	if err := s.store.SetUserDisabled(c.Request.Context(), id, request.Disabled); err != nil {
		auditResult(c, s, nil, "", "user.status", "failed", err.Error(), nil)
		abortAPI(c, http.StatusInternalServerError, "update_user_failed", "更新用户状态失败", nil)
		return
	}
	auditResult(c, s, nil, "", "user.status", "success", "username="+target.Username+" disabled="+strconv.FormatBool(request.Disabled), nil)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

type resetPasswordRequest struct {
	Password string `json:"password"`
}

func (s *Server) handleResetPassword(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	var request resetPasswordRequest
	if !bindJSON(c, &request) {
		return
	}
	target, err := s.store.GetUserByID(c.Request.Context(), id)
	if err != nil {
		abortAPI(c, http.StatusNotFound, "user_not_found", "用户不存在", nil)
		return
	}
	if target.Role == database.RoleAdmin {
		abortAPI(c, http.StatusForbidden, "forbidden", "管理员密码只能通过命令行重置", nil)
		return
	}
	hash, err := auth.HashPassword(request.Password)
	if err != nil {
		abortAPI(c, http.StatusBadRequest, "password_policy", err.Error(), nil)
		return
	}
	if !auditEntry(c, s, nil, "", "user.reset_password", "username="+target.Username) {
		return
	}
	if err := s.store.ResetUserPassword(c.Request.Context(), id, hash); err != nil {
		auditResult(c, s, nil, "", "user.reset_password", "failed", err.Error(), nil)
		abortAPI(c, http.StatusInternalServerError, "reset_password_failed", "重置密码失败", nil)
		return
	}
	auditResult(c, s, nil, "", "user.reset_password", "success", "username="+target.Username, nil)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
