package handler

import (
	"context"
	"errors"
	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type stubModelAvailabilityDiagnoser struct {
	result service.ModelAvailabilityDiagnosis
}

func (s stubModelAvailabilityDiagnoser) DiagnoseModelAvailabilityForPlatform(
	context.Context,
	*int64,
	string,
	string,
) service.ModelAvailabilityDiagnosis {
	return s.result
}

func TestClassifyNoAccountError_ModelUnsupportedByGroupDoesNotLookLikeUpstreamModelNotFound(t *testing.T) {
	groupID := int64(12)
	cls := classifyNoAccountError(
		context.Background(),
		stubModelAvailabilityDiagnoser{
			result: service.ModelAvailabilityDiagnosis{
				HasAccountsInPool: true,
				HasModelSupport:   false,
			},
		},
		&service.APIKey{GroupID: &groupID},
		"gpt-5.4-mini",
		"gpt-5.4-mini",
		service.PlatformOpenAI,
	)

	require.Equal(t, http.StatusBadRequest, cls.Status)
	require.Equal(t, "invalid_request_error", cls.ErrType)
	require.NotContains(t, cls.ErrType, "model_not_found")
	require.NotContains(t, cls.Message, "gpt-5.4-mini")
	require.NotContains(t, cls.Message, "model")
	require.NotContains(t, cls.Message, "not routable")
	require.NotContains(t, cls.Message, "not supported by any configured account")
	require.True(t, cls.ModelNotFound)
}

type compositeErrorRepo032 struct {
	service.ErrorPassthroughRepository
	code int
}

func (r compositeErrorRepo032) List(context.Context) ([]*model.ErrorPassthroughRule, error) {
	msg := "Try again later"
	return []*model.ErrorPassthroughRule{{Enabled: true, Keywords: []string{"composite_no_available_accounts"}, CustomMessage: &msg, ResponseCode: &r.code}}, nil
}
func TestCompositeErrorBoundary032(t *testing.T) {
	group := int64(1)
	for _, tc := range []struct {
		code             int
		platform         string
		err              error
		missing, written bool
		status           int
		header           string
	}{
		{429, service.PlatformComposite, nil, false, false, 429, "12"},
		{502, service.PlatformComposite, service.ErrNoAvailableAccounts, false, false, 502, ""},
		{529, service.PlatformComposite, service.ErrNoAvailableAccounts, false, true, 529, ""},
		{502, service.PlatformComposite, service.ErrNoAvailableAccounts, true, false, 400, ""},
		{502, service.PlatformOpenAI, service.ErrNoAvailableAccounts, false, false, 503, "12"},
		{502, service.PlatformComposite, errors.New("internal"), false, false, 503, "12"},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
		if tc.written {
			c.Writer.WriteHeaderNow()
		}
		service.BindErrorPassthroughService(c, service.NewErrorPassthroughService(compositeErrorRepo032{code: tc.code}, nil))
		key := &service.APIKey{GroupID: &group, Group: &service.Group{ID: group, Platform: tc.platform}}
		diag := stubModelAvailabilityDiagnoser{result: service.ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: !tc.missing, RetryAfterSeconds: 12}}
		result := classifyOpenAICompatibleNoAccountErrorFromGin(c, diag, key, "test", "test", tc.err)
		require.Equal(t, tc.status, result.Status)
		require.Equal(t, tc.header, c.Writer.Header().Get("Retry-After"))
		require.NotContains(t, result.Message, "internal")
		require.NotContains(t, result.Message, "composite_no_available_accounts")
	}
}
