package service

import (
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestOpenAIWSMessageLimitUsesRecentOAuthHandshakeAndConfigCap(t *testing.T) {
	now := time.Now()
	account := &Account{ID: 9, Type: AccountTypeOAuth, Platform: PlatformOpenAI, UpdatedAt: now}
	var limits openAIWSMessageLimits
	headers := make(http.Header)
	headers.Set(OpenAIWSMaxMessageBytesHeader, "134217728")
	limits.record(account, headers, now)
	require.Equal(t, int64(134217728), limits.get(account, now.Add(time.Minute)))
	require.Zero(t, limits.get(account, now.Add(2*time.Hour)))
	require.Zero(t, limits.get(&Account{ID: 9, Type: AccountTypeOAuth, Platform: PlatformOpenAI, UpdatedAt: now.Add(time.Second)}, now))
	headers.Set(OpenAIWSMaxMessageBytesHeader, "999999999999999999999")
	limits.record(account, headers, now)
	require.Zero(t, limits.get(account, now))

	service := &OpenAIGatewayService{cfg: &config.Config{}}
	headers.Set(OpenAIWSMaxMessageBytesHeader, "134217728")
	service.getOpenAIWSConnPool().messageLimits.record(account, headers, now)
	threshold, source := service.openAIWSHTTPBridgeThreshold(account)
	require.Equal(t, openAIWSHTTPBridgeThresholdBytesDefault, threshold)
	require.Equal(t, "default", source)

	service.cfg.Gateway.OpenAIWS.HTTPBridgeThresholdBytes = 32 << 20
	threshold, source = service.openAIWSHTTPBridgeThreshold(account)
	require.Equal(t, int64(32<<20), threshold)
	require.Equal(t, "config", source)

	headers.Set(OpenAIWSMaxMessageBytesHeader, "8388608")
	service.getOpenAIWSConnPool().messageLimits.record(account, headers, now)
	threshold, source = service.openAIWSHTTPBridgeThreshold(account)
	require.Equal(t, int64(7<<20), threshold)
	require.Equal(t, "upstream", source)

	service.cfg.Gateway.OpenAIWS.HTTPBridgeThresholdBytes = 0
	threshold, source = service.openAIWSHTTPBridgeThreshold(account)
	require.Equal(t, int64(7<<20), threshold)
	require.Equal(t, "upstream", source)
	service.getOpenAIWSConnPool().messageLimits.record(account, headers, now.Add(-2*time.Hour))
	threshold, source = service.openAIWSHTTPBridgeThreshold(account)
	require.Equal(t, openAIWSHTTPBridgeThresholdBytesDefault, threshold)
	require.Equal(t, "default", source)
	threshold, source = service.openAIWSHTTPBridgeThreshold(nil)
	require.Equal(t, openAIWSHTTPBridgeThresholdBytesDefault, threshold)
	require.Equal(t, "default", source)
}
