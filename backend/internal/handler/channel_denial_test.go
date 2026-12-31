package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestChannelDenialRequiresEvidence(t *testing.T) {
	key := &service.APIKey{Group: &service.Group{Platform: service.PlatformOpenAI}}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/", nil)
	err := fmt.Errorf("select: %w", service.ErrChannelModelRestricted)
	require.ErrorIs(t, err, service.ErrNoAvailableAccounts)
	cls := classifyOpenAICompatibleNoAccountErrorFromGin(c, nil, key, "429", "429", err)
	require.Equal(t, 404, cls.Status)
	require.Equal(t, "model_not_found", cls.ErrType)
	require.Empty(t, c.Writer.Header().Get("Retry-After"))
	require.False(t, channelDenied(key, errors.New("channel pricing restriction")))
	key.Group.Platform = service.PlatformComposite
	require.False(t, channelDenied(key, err))
	require.True(t, isOpenAIWSClientEarlyDisconnect(websocket.CloseError{Code: websocket.StatusNormalClosure}))
	require.False(t, isOpenAIWSClientEarlyDisconnect(websocket.CloseError{Code: websocket.StatusProtocolError}))
	require.False(t, isOpenAIWSClientEarlyDisconnect(context.DeadlineExceeded))
}

func TestChannelDenialRateLimitRequiresAllCandidates(t *testing.T) {
	g := int64(2)
	key := &service.APIKey{GroupID: &g, Group: &service.Group{Platform: service.PlatformOpenAI}}
	for _, limited := range []bool{false, true} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/", nil)
		diag := stubModelAvailabilityDiagnoser{result: service.ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: true, AllRateLimited: limited, RetryAfterSeconds: 8}}
		c.Header("Retry-After", "3")
		res := classifyOpenAICompatibleNoAccountErrorFromGin(c, diag, key, "429", "429", service.ErrNoAvailableAccounts)
		require.Equal(t, limited, res.Status == 429)
		require.Equal(t, "3", c.Writer.Header().Get("Retry-After"))
	}
}

func TestChannelDenialDoesNotMisclassifySelectionFailure(t *testing.T) {
	groupID := int64(2)
	key := &service.APIKey{GroupID: &groupID, Group: &service.Group{Platform: service.PlatformOpenAI}}
	diag := stubModelAvailabilityDiagnoser{result: service.ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: true, AllRateLimited: true, RetryAfterSeconds: 8}}
	for _, err := range []error{errors.New("internal"), context.Canceled, errors.Join(service.ErrNoAvailableAccounts, context.DeadlineExceeded)} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/", nil)
		require.Equal(t, 503, classifyOpenAICompatibleNoAccountErrorFromGin(c, diag, key, "m", "m", err).Status)
		require.Equal(t, 503, classifyNoAccountErrorFromGin(c, diag, key, "m", "m", service.PlatformOpenAI, err).Status)
	}
}

func TestWebSocketCloseLogNoPeerText(t *testing.T) {
	status, reason := summarizeWSCloseErrorForLog(websocket.CloseError{Code: websocket.StatusProtocolError, Reason: "private diagnostic"})
	require.Contains(t, status, "1002")
	require.NotContains(t, reason, "private")
}
