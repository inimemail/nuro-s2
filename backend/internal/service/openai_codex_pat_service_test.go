package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestVerifyCodexPAT(t *testing.T) {
	const token = "at-fixture-token"
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		if req.URL.Path == "/redirect" {
			http.Redirect(w, req, "/must-not-follow", http.StatusTemporaryRedirect)
			return
		}
		require.Equal(t, "/whoami", req.URL.Path)
		require.Equal(t, http.MethodGet, req.Method)
		require.Equal(t, "Bearer "+token, req.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"email":"person@example.test","chatgpt_account_id":"workspace","chatgpt_user_id":"user","chatgpt_plan_type":"pro"}`))
	}))
	defer upstream.Close()
	original := openAICodexPATWhoamiURL
	t.Cleanup(func() { openAICodexPATWhoamiURL = original })

	openAICodexPATWhoamiURL = upstream.URL + "/whoami"
	_, err := verifyOpenAICodexPAT(context.Background(), "invalid", "")
	require.Equal(t, "OPENAI_CODEX_PAT_INVALID", infraerrors.Reason(err))
	require.Zero(t, calls.Load())
	identity, err := verifyOpenAICodexPAT(context.Background(), token, "")
	require.NoError(t, err)
	require.Equal(t, "workspace", identity.ChatGPTAccountID)
	require.Equal(t, "pro", identity.PlanType)

	openAICodexPATWhoamiURL = upstream.URL + "/redirect"
	_, err = verifyOpenAICodexPAT(context.Background(), token, "")
	require.Equal(t, "OPENAI_CODEX_PAT_VERIFY_FAILED", infraerrors.Reason(err))
	require.NotContains(t, err.Error(), token)
	require.Equal(t, int32(2), calls.Load())
}
