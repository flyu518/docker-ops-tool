package jobs

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFinalJobSummary(t *testing.T) {
	if got := finalJobSummary("更新部署 demo", nil); got != "更新部署 demo" {
		t.Fatalf("success summary = %q", got)
	}
	if got := finalJobSummary("更新部署 demo", errors.New("deploy failed")); got != "deploy failed" {
		t.Fatalf("failure summary = %q", got)
	}
}

func TestTruncateUTF8BytesKeepsRuneBoundary(t *testing.T) {
	got := truncateUTF8Bytes("你好世界", 4)
	if got != "你" {
		t.Fatalf("truncateUTF8Bytes() = %q, want 你", got)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("truncateUTF8Bytes() returned invalid UTF-8: %q", got)
	}
	if got := truncateUTF8Bytes("abc", 3); got != "abc" {
		t.Fatalf("truncateUTF8Bytes() = %q, want abc", got)
	}
}

func TestJobLogTruncationKeepsValidUTF8AndMarker(t *testing.T) {
	state := &jobState{}
	state.append(strings.Repeat("中文日志", 20), 48)
	if !state.truncated {
		t.Fatal("expected log to be truncated")
	}
	if !utf8.ValidString(state.log) {
		t.Fatalf("truncated log is not valid UTF-8: %q", state.log)
	}
	if !strings.Contains(state.log, "[log truncated]") {
		t.Fatalf("truncated log missing marker: %q", state.log)
	}
	if len(state.log) > 48 {
		t.Fatalf("truncated log length = %d, want <= 48", len(state.log))
	}
}
