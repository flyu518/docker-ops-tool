package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"

	"docker-ops-tool/internal/database"
	"docker-ops-tool/internal/docker"
)

// TestRequestBodyLimitFor 验证项目写接口使用独立请求体上限。
func TestRequestBodyLimitFor(t *testing.T) {
	tests := []struct {
		name      string
		method    string
		routePath string
		expected  int64
	}{
		{name: "create project", method: http.MethodPost, routePath: "/api/projects", expected: projectMaxRequestBodyBytes},
		{name: "update project", method: http.MethodPut, routePath: "/api/projects/:id", expected: projectMaxRequestBodyBytes},
		{name: "login", method: http.MethodPost, routePath: "/api/auth/login", expected: defaultMaxRequestBodyBytes},
		{name: "deploy project", method: http.MethodPost, routePath: "/api/projects/:id/deploy", expected: defaultMaxRequestBodyBytes},
		{name: "read project", method: http.MethodGet, routePath: "/api/projects/:id", expected: defaultMaxRequestBodyBytes},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual := requestBodyLimitFor(test.method, test.routePath)
			if actual != test.expected {
				t.Fatalf("requestBodyLimitFor(%q, %q) = %d, want %d", test.method, test.routePath, actual, test.expected)
			}
		})
	}
}

func TestStaticAssetETagAndCachePolicy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := &Server{static: fstest.MapFS{
		"app.js":            {Data: []byte("console.log('ok');")},
		"vendor/vue.min.js": {Data: []byte("window.Vue = {};")},
	}}
	router := gin.New()
	router.GET("/app.js", server.serveStaticFile("app.js"))
	router.GET("/vendor/*filepath", server.serveVendor)

	first := httptest.NewRecorder()
	router.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/app.js", nil))
	if first.Code != http.StatusOK {
		t.Fatalf("app.js status = %d", first.Code)
	}
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}
	if got := first.Header().Get("Cache-Control"); !strings.Contains(got, "must-revalidate") {
		t.Fatalf("app.js Cache-Control = %q", got)
	}

	secondRequest := httptest.NewRequest(http.MethodGet, "/app.js", nil)
	secondRequest.Header.Set("If-None-Match", etag)
	second := httptest.NewRecorder()
	router.ServeHTTP(second, secondRequest)
	if second.Code != http.StatusNotModified {
		t.Fatalf("conditional app.js status = %d, want 304", second.Code)
	}

	vendor := httptest.NewRecorder()
	router.ServeHTTP(vendor, httptest.NewRequest(http.MethodGet, "/vendor/vue.min.js", nil))
	if vendor.Code != http.StatusOK {
		t.Fatalf("vendor status = %d", vendor.Code)
	}
	if got := vendor.Header().Get("Cache-Control"); !strings.Contains(got, "must-revalidate") {
		t.Fatalf("unversioned vendor Cache-Control = %q", got)
	}

	versionedVendor := httptest.NewRecorder()
	router.ServeHTTP(versionedVendor, httptest.NewRequest(http.MethodGet, "/vendor/vue.min.js?v=2.14.9", nil))
	if versionedVendor.Code != http.StatusOK {
		t.Fatalf("versioned vendor status = %d", versionedVendor.Code)
	}
	if got := versionedVendor.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Fatalf("versioned vendor Cache-Control = %q", got)
	}
}

func TestAPIResponsesAreNoStore(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := &Server{}
	router := gin.New()
	router.Use(server.securityHeaders())
	router.GET("/api/projects", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/projects", nil))
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
}

// TestServerRequestBodyLimit 验证路由级请求体限制的读取行为。
func TestServerRequestBodyLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := &Server{}
	router := gin.New()
	router.Use(server.requestBodyLimit())
	handleBody := func(c *gin.Context) {
		if _, err := io.Copy(io.Discard, c.Request.Body); err != nil {
			c.Status(http.StatusRequestEntityTooLarge)
			return
		}
		c.Status(http.StatusNoContent)
	}
	router.POST("/api/projects", handleBody)
	router.POST("/api/auth/login", handleBody)

	body := strings.Repeat("x", int(defaultMaxRequestBodyBytes)+1)
	tests := []struct {
		name      string
		routePath string
		expected  int
	}{
		{name: "project", routePath: "/api/projects", expected: http.StatusNoContent},
		{name: "login", routePath: "/api/auth/login", expected: http.StatusRequestEntityTooLarge},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, test.routePath, strings.NewReader(body))
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != test.expected {
				t.Fatalf("status = %d, want %d", response.Code, test.expected)
			}
		})
	}
}

func TestWriteProjectErrorMissingContainer(t *testing.T) {
	gin.SetMode(gin.TestMode)
	response := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(response)

	writeProjectError(context, docker.ErrNotFound)

	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
	}
	if !strings.Contains(response.Body.String(), "容器不存在") {
		t.Fatalf("response body = %q, want missing-container message", response.Body.String())
	}
}

func TestEnvKeysMarksAdoptedVariablesSensitive(t *testing.T) {
	keys := envKeys(map[string]string{"PATH": "/usr/bin", "DB_PASSWORD": "secret"})
	if len(keys) != 2 || keys[0] != "DB_PASSWORD" || keys[1] != "PATH" {
		t.Fatalf("envKeys() = %#v, want sorted DB_PASSWORD and PATH", keys)
	}
}

func TestAdminOnlyRejectsOperator(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := &Server{}
	router := gin.New()
	router.GET("/admin", func(c *gin.Context) {
		c.Set(ctxUserKey, &database.User{Role: database.RoleOperator})
		c.Next()
	}, server.adminOnly(), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/admin", nil))
	if response.Code != http.StatusForbidden {
		t.Fatalf("operator status = %d, want %d", response.Code, http.StatusForbidden)
	}
}

func TestNextJobLogChunkKeepsUTF8Boundary(t *testing.T) {
	text := "a你b好c"
	chunk, next := nextJobLogChunk(text, 0, 2)
	if chunk != "a你" || next != 4 {
		t.Fatalf("first chunk = %q, next = %d, want a你 and 4", chunk, next)
	}
	chunk, next = nextJobLogChunk(text, 2, 3)
	if chunk != "你" || next != 4 {
		t.Fatalf("snapped chunk = %q, next = %d, want 你 and 4", chunk, next)
	}
	if chunk, next := nextJobLogChunk(text, len(text), 10); chunk != "" || next != len(text) {
		t.Fatalf("tail chunk = %q, next = %d", chunk, next)
	}
}

func TestCountProjectContainers(t *testing.T) {
	projects := []database.Project{{ContainerName: "demo-a"}, {ContainerName: "demo-b"}}
	containers := []docker.Container{{Name: "demo-a"}, {Name: "other"}, {Name: "demo-b"}}
	if got := countProjectContainers(projects, containers); got != 2 {
		t.Fatalf("countProjectContainers() = %d, want 2", got)
	}
	if got := countProjectContainers(nil, containers); got != 0 {
		t.Fatalf("empty project count = %d, want 0", got)
	}
}
