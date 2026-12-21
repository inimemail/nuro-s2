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

func TestUpgrade031RelayGrant(t *testing.T) {
	const key = service.CodexVideoReadBridgeExtraKey
	a := service.Account{Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://relay.example", "api_key": "test"}}
	for _, v := range []any{nil, "true", false, true} {
		a.Extra = map[string]any{key: v, service.PlatformOpenAI: map[string]any{key: true}}
		compact := buildSchedulerMetadataAccount(a)
		discardLegacyRelayGrant(&compact)
		if compact.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityCodexVideoRead) != (v == true) {
			t.Fatalf("incorrect eligibility for %v", v)
		}
	}
	compact := buildSchedulerMetadataAccount(a)
	delete(compact.Credentials, "api_key")
	if !compact.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityCodexVideoRead) {
		t.Fatal("redacting a valid compact grant lost video capability")
	}
	for _, keyValue := range []any{nil, "", "  ", false} {
		a.Credentials["api_key"] = keyValue
		invalid := buildSchedulerMetadataAccount(a)
		if invalid.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityCodexVideoRead) {
			t.Fatal("invalid credential published a video grant")
		}
	}
	a.Credentials["api_key"] = "test"
	legacy := a
	legacy.Extra = map[string]any{key: true}
	discardLegacyRelayGrant(&legacy)
	if legacy.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityCodexVideoRead) {
		t.Fatal("legacy snapshot granted relay")
	}
}
