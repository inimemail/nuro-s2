package repository

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
	"testing"
)

func TestCodexVideoReadSnapshotOverride(t *testing.T) {
	const key = service.CodexVideoReadBridgeExtraKey
	legacy := map[string]any{service.PlatformOpenAI: map[string]any{key: true, "other": "omit"}}
	if filtered := filterSchedulerExtra(legacy); len(filtered) != 1 || filtered[key] != true {
		t.Fatalf("legacy override lost or excessive data: %v", filtered)
	}
	legacy[key] = false
	if filtered := filterSchedulerExtra(legacy); filtered[key] != false {
		t.Fatalf("explicit disable lost: %v", filtered)
	}
	legacy[key] = nil
	if filtered := filterSchedulerExtra(legacy); len(filtered) != 0 {
		t.Fatalf("cleared override revived: %v", filtered)
	}
}
