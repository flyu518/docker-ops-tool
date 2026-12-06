package auth

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestValidatePassword(t *testing.T) {
	if err := ValidatePassword("short"); err == nil {
		t.Fatal("expected short password to fail")
	}
	if err := ValidatePassword(strings.Repeat("x", 73)); err == nil {
		t.Fatal("expected long password to fail")
	}
	if err := ValidatePassword("correct-horse-battery"); err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}
}

func TestValidUsername(t *testing.T) {
	for _, value := range []string{"admin", "ops.user", "a-1_2"} {
		if !ValidUsername(value) {
			t.Fatalf("expected valid username %q", value)
		}
	}
	for _, value := range []string{"ab", "has space", "中文", strings.Repeat("a", 33)} {
		if ValidUsername(value) {
			t.Fatalf("expected invalid username %q", value)
		}
	}
}

func TestValidateOrigin(t *testing.T) {
	req := httptest.NewRequest("POST", "http://127.0.0.1:8090/api/auth/login", nil)
	req.Host = "127.0.0.1:8090"
	req.Header.Set("Origin", "http://127.0.0.1:8090")
	if !ValidateOrigin(req) {
		t.Fatal("same origin should pass")
	}
	req.Header.Set("Origin", "http://127.0.0.1:8091")
	if ValidateOrigin(req) {
		t.Fatal("different port should fail")
	}
	req.Header.Set("Origin", "https://127.0.0.1:8090")
	if ValidateOrigin(req) {
		t.Fatal("different scheme should fail")
	}
	req.Header.Set("Origin", "http://evil.example")
	if ValidateOrigin(req) {
		t.Fatal("cross origin should fail")
	}
	req.Header.Set("Origin", "null")
	if ValidateOrigin(req) {
		t.Fatal("null origin should fail")
	}
}

func TestValidateOriginUsesDefaultPorts(t *testing.T) {
	req := httptest.NewRequest("POST", "http://example.test/api/auth/login", nil)
	req.Host = "example.test"
	req.Header.Set("Origin", "http://EXAMPLE.test:80")
	if !ValidateOrigin(req) {
		t.Fatal("default HTTP ports should match")
	}

	req = httptest.NewRequest("POST", "https://example.test/api/auth/login", nil)
	req.Host = "example.test"
	req.Header.Set("Origin", "https://EXAMPLE.test:443")
	if !ValidateOrigin(req) {
		t.Fatal("default HTTPS ports should match")
	}
}

func TestLoginLimiter(t *testing.T) {
	limiter := newLoginLimiter(3, time.Minute)
	key := "ip|user"
	for i := 0; i < 3; i++ {
		if !limiter.Allow(key) {
			t.Fatal("unexpected lock before threshold")
		}
		limiter.Failure(key)
	}
	if limiter.Allow(key) {
		t.Fatal("expected limiter to lock")
	}
	limiter.Success(key)
	if !limiter.Allow(key) {
		t.Fatal("expected success to clear limiter")
	}
}
