package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"docker-ops-tool/internal/auth"
	"docker-ops-tool/internal/database"

	"github.com/gin-gonic/gin"
)

func (s *Server) handleListJobs(c *gin.Context) {
	projectID, ok := queryUint(c, "projectId")
	if !ok {
		return
	}
	pageNumber, pageSize, ok := pageOptions(c, 20)
	if !ok {
		return
	}
	page, err := s.store.ListJobs(c.Request.Context(), database.ListOptions{
		Page: pageNumber, PageSize: pageSize,
		Status: c.Query("status"), Type: c.Query("type"), Query: c.Query("q"), Project: projectID,
	})
	if err != nil {
		abortAPI(c, http.StatusInternalServerError, "list_jobs_failed", "读取任务失败", nil)
		return
	}
	c.JSON(http.StatusOK, page)
}

func (s *Server) handleGetJob(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	job, err := s.store.GetJob(c.Request.Context(), id)
	if err != nil {
		abortAPI(c, http.StatusNotFound, "job_not_found", "任务不存在", nil)
		return
	}
	logText, truncated, err := s.jobs.LogSnapshot(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			abortAPI(c, http.StatusNotFound, "job_not_found", "任务不存在", nil)
			return
		}
		abortAPI(c, http.StatusInternalServerError, "job_log_failed", "读取任务日志失败", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"job": job, "log": logText, "logTruncated": truncated || job.LogTruncated})
}

func (s *Server) handleJobStream(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	if _, err := s.store.GetJob(c.Request.Context(), id); err != nil {
		abortAPI(c, http.StatusNotFound, "job_not_found", "任务不存在", nil)
		return
	}
	offset := 0
	if last := c.GetHeader("Last-Event-ID"); last != "" {
		parsed, parseErr := strconv.Atoi(last)
		if parseErr != nil || parsed < 0 {
			abortAPI(c, http.StatusBadRequest, "invalid_argument", "Last-Event-ID 参数无效", nil)
			return
		}
		offset = parsed
	} else if value := c.Query("offset"); value != "" {
		parsed, parseErr := strconv.Atoi(value)
		if parseErr != nil || parsed < 0 {
			abortAPI(c, http.StatusBadRequest, "invalid_argument", "offset 参数无效", nil)
			return
		}
		offset = parsed
	}
	sessionCookie, err := c.Cookie(auth.SessionCookieName)
	if err != nil || sessionCookie == "" {
		abortAPI(c, http.StatusUnauthorized, "unauthorized", "请先登录", nil)
		return
	}
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	go s.watchSession(ctx, cancel, sessionCookie, nil)
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	flusher, _ := c.Writer.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	writeEvent := func(event string, idValue int, payload any) error {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(c.Writer, "id: %d\nevent: %s\ndata: %s\n\n", idValue, event, data); err != nil {
			return err
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	}

	ticker := time.NewTicker(700 * time.Millisecond)
	heartbeat := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	defer heartbeat.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		logText, status, done, err := s.jobs.Snapshot(ctx, id)
		if err != nil {
			_ = writeEvent("error", offset, gin.H{"message": "读取任务日志失败"})
			return
		}
		if len(logText) < offset {
			offset = 0
		}
		if len(logText) > offset {
			chunk, nextOffset := nextJobLogChunk(logText, offset, 32<<10)
			offset = nextOffset
			if err := writeEvent("log", offset, gin.H{"text": chunk}); err != nil {
				return
			}
		}
		if done {
			_ = writeEvent("done", offset, gin.H{"status": status})
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-heartbeat.C:
			if _, err := fmt.Fprintf(c.Writer, ": heartbeat\n\n"); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

func nextJobLogChunk(logText string, offset, maxBytes int) (string, int) {
	if offset < 0 {
		offset = 0
	}
	if offset > len(logText) {
		offset = len(logText)
	}
	if maxBytes <= 0 {
		maxBytes = len(logText)
	}
	for offset > 0 && offset < len(logText) && !utf8.RuneStart(logText[offset]) {
		offset--
	}
	end := offset + maxBytes
	if end >= len(logText) {
		return logText[offset:], len(logText)
	}
	for end < len(logText) && !utf8.RuneStart(logText[end]) {
		end++
	}
	return logText[offset:end], end
}
