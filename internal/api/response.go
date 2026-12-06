package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

func abortAPI(c *gin.Context, status int, code, message string, details any) {
	c.AbortWithStatusJSON(status, apiError{Code: code, Message: message, Details: details})
}

func bindJSON(c *gin.Context, target any) bool {
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			abortAPI(c, http.StatusBadRequest, "invalid_json", "请求体不能为空", nil)
			return false
		}
		abortAPI(c, http.StatusBadRequest, "invalid_json", "请求体格式错误", gin.H{"reason": err.Error()})
		return false
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		abortAPI(c, http.StatusBadRequest, "invalid_json", "请求体只能包含一个 JSON 对象", nil)
		return false
	}
	return true
}

func queryInt(c *gin.Context, key string, fallback int) int {
	value := c.Query(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}

// queryPageInt validates a positive page/pageSize value instead of silently
// falling back to a default. The upper bound keeps OFFSET calculations safe.
func queryPageInt(c *gin.Context, key string, fallback, min, max int) (int, bool) {
	value := strings.TrimSpace(c.Query(key))
	if value == "" {
		return fallback, true
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < int64(min) || parsed > int64(max) {
		abortAPI(c, http.StatusBadRequest, "invalid_argument", key+" 参数无效", nil)
		return 0, false
	}
	return int(parsed), true
}

func pageOptions(c *gin.Context, defaultSize int) (int, int, bool) {
	page, ok := queryPageInt(c, "page", 1, 1, 1_000_000)
	if !ok {
		return 0, 0, false
	}
	size, ok := queryPageInt(c, "pageSize", defaultSize, 1, 100)
	if !ok {
		return 0, 0, false
	}
	return page, size, true
}

func queryUint(c *gin.Context, key string) (uint64, bool) {
	value := strings.TrimSpace(c.Query(key))
	if value == "" {
		return 0, true
	}
	parsed, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		abortAPI(c, http.StatusBadRequest, "invalid_argument", key+" 参数无效", nil)
		return 0, false
	}
	return parsed, true
}

func queryBool(c *gin.Context, key string) bool {
	value := c.Query(key)
	return value == "1" || value == "true" || value == "yes"
}
