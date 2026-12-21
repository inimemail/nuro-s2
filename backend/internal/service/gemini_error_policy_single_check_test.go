//go:build unit

package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// Gemini 三条转发路径对每个上游错误响应只检查一次错误策略：
//   - 重试循环内已检查的最终响应，循环外的错误处理复用该结果；
//   - 账号级 401 规则首次命中只临时不可调度，账号上已有 401 暂停记录时才升级为 error；
//   - 循环内未检查的最终响应（如 Claude 兼容层的非签名 400）在循环外检查。
// ---------------------------------------------------------------------------

type geminiSingleCheckRepoStub struct {
	errorPolicyRepoStub
	tempReason string
}

func (r *geminiSingleCheckRepoStub) SetTempUnschedulable(_ context.Context, _ int64, _ time.Time, reason string) error {
	r.tempCalls++
	r.tempReason = reason
	return nil
}

func (r *geminiSingleCheckRepoStub) GetByID(_ context.Context, id int64) (*Account, error) {
	return &Account{ID: id, TempUnschedulableReason: r.tempReason}, nil
}

type geminiSequenceUpstreamResponse struct {
	status  int
	body    string
	readErr error
}

type geminiSequenceUpstreamStub struct {
	responses []geminiSequenceUpstreamResponse
	calls     int
}

func (s *geminiSequenceUpstreamStub) Do(*http.Request, string, int64, int) (*http.Response, error) {
	r := s.responses[min(s.calls, len(s.responses)-1)]
	s.calls++
	var body io.Reader = strings.NewReader(r.body)
	if r.readErr != nil {
		body = io.MultiReader(body, iotest.ErrReader(r.readErr))
	}
	return &http.Response{
		StatusCode: r.status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(body),
	}, nil
}

func (s *geminiSequenceUpstreamStub) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return s.Do(req, proxyURL, accountID, concurrency)
}

func newGeminiSingleCheckService(responses ...geminiSequenceUpstreamResponse) (*GeminiMessagesCompatService, *geminiSequenceUpstreamStub, *geminiSingleCheckRepoStub) {
	repo := &geminiSingleCheckRepoStub{}
	rateLimit := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	upstream := &geminiSequenceUpstreamStub{responses: responses}
	svc := &GeminiMessagesCompatService{
		accountRepo:      repo,
		httpUpstream:     upstream,
		rateLimitService: rateLimit,
		cfg:              &config.Config{},
	}
	return svc, upstream, repo
}

func geminiAPIKeyAccountWithTempRule(rule map[string]any) *Account {
	return &Account{
		ID:       830,
		Platform: PlatformGemini,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":                    "test-key",
			"temp_unschedulable_enabled": true,
			"temp_unschedulable_rules":   []any{rule},
		},
	}
}

const geminiSingleCheck401Body = `{"error":{"code":401,"message":"API key expired. Please renew the API key.","status":"UNAUTHENTICATED"}}`

func geminiAccountScoped401Rule() map[string]any {
	return map[string]any{
		"error_code":       float64(401),
		"keywords":         []any{"expired"},
		"duration_minutes": float64(30),
		"scope":            "account",
	}
}

// geminiSingleCheckForwarders 以三条转发路径各发一次请求，返回转发错误与 gin.Context。
var geminiSingleCheckForwarders = []struct {
	name    string
	forward func(t *testing.T, svc *GeminiMessagesCompatService, account *Account) (error, *gin.Context)
}{
	{
		name: "native",
		forward: func(t *testing.T, svc *GeminiMessagesCompatService, account *Account) (error, *gin.Context) {
			c, _ := newGeminiNativeTestContext(t)
			_, err := svc.ForwardNative(context.Background(), c, account, "gemini-2.5-flash", "generateContent", false,
				[]byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
			return err, c
		},
	},
	{
		name: "claude_compat",
		forward: func(t *testing.T, svc *GeminiMessagesCompatService, account *Account) (error, *gin.Context) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			body := []byte(`{"model":"gemini-2.5-flash","max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))
			_, err := svc.Forward(context.Background(), c, account, body)
			return err, c
		},
	},
	{
		name: "chat_completions_compat",
		forward: func(t *testing.T, svc *GeminiMessagesCompatService, account *Account) (error, *gin.Context) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			body := []byte(`{"model":"gemini-2.5-flash","messages":[{"role":"user","content":"hi"}]}`)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
			_, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body)
			return err, c
		},
	},
}

func TestGeminiForward_First401RuleHitOnlyTempUnschedules(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, fw := range geminiSingleCheckForwarders {
		t.Run(fw.name, func(t *testing.T) {
			svc, upstream, repo := newGeminiSingleCheckService(geminiSequenceUpstreamResponse{status: http.StatusUnauthorized, body: geminiSingleCheck401Body})

			err, _ := fw.forward(t, svc, geminiAPIKeyAccountWithTempRule(geminiAccountScoped401Rule()))

			var failoverErr *UpstreamFailoverError
			require.True(t, errors.As(err, &failoverErr), "规则命中应换号，got %T: %v", err, err)
			require.Equal(t, http.StatusUnauthorized, failoverErr.StatusCode)
			require.Equal(t, 1, upstream.calls)
			require.Equal(t, 1, repo.tempCalls, "首次 401 命中规则应临时不可调度")
			require.Zero(t, repo.setErrCalls, "首次 401 命中规则不应升级为 error")
		})
	}
}

func TestGeminiForward_Repeated401RuleHitEscalatesToError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, fw := range geminiSingleCheckForwarders {
		t.Run(fw.name, func(t *testing.T) {
			svc, _, repo := newGeminiSingleCheckService(geminiSequenceUpstreamResponse{status: http.StatusUnauthorized, body: geminiSingleCheck401Body})
			repo.tempReason = `{"until_unix":1,"triggered_at_unix":1,"status_code":401,"matched_keyword":"expired","rule_index":0,"scope":"account"}`

			_, _ = fw.forward(t, svc, geminiAPIKeyAccountWithTempRule(geminiAccountScoped401Rule()))

			require.Zero(t, repo.tempCalls, "已有 401 暂停记录时直接升级，不临时不可调度")
			require.Equal(t, 1, repo.setErrCalls, "已有 401 暂停记录时应升级为 error")
			require.Contains(t, repo.lastErrorMsg, "Authentication failed (401)")
		})
	}
}

func TestGeminiForward_UncheckedFinalResponseIsCheckedAfterLoop(t *testing.T) {
	gin.SetMode(gin.TestMode)
	if testing.Short() {
		t.Skip("包含一次 1s 的重试退避")
	}
	// 第一次 503 在循环内检查后重试；第二次非签名 400 走 Claude 兼容层的签名分支，循环内不检查。
	svc, upstream, repo := newGeminiSingleCheckService(
		geminiSequenceUpstreamResponse{status: http.StatusServiceUnavailable, body: `{"error":{"code":503,"message":"backend busy","status":"UNAVAILABLE"}}`},
		geminiSequenceUpstreamResponse{status: http.StatusBadRequest, body: `{"error":{"code":400,"message":"quota project misconfigured","status":"FAILED_PRECONDITION"}}`},
	)
	account := geminiAPIKeyAccountWithTempRule(map[string]any{
		"error_code":       float64(400),
		"keywords":         []any{"misconfigured"},
		"duration_minutes": float64(30),
		"scope":            "account",
	})
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	body := []byte(`{"model":"gemini-2.5-flash","max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))

	_, err := svc.Forward(context.Background(), c, account, body)

	var failoverErr *UpstreamFailoverError
	require.True(t, errors.As(err, &failoverErr), "400 规则命中应换号，got %T: %v", err, err)
	require.Equal(t, 2, upstream.calls)
	require.Equal(t, 1, repo.tempCalls, "循环内未检查的最终响应应在循环外检查")
}

func TestInteractionDoesNotReplayUncertainResult(t *testing.T) {
	for _, status := range []int{408, 500, 502, 503, 504, 529, 429} {
		body := `{"error":{"message":"private.example"}}`
		if status == 429 || status == 502 {
			body = `{"error":{"message":"private.example"},"usage":{"total_input_tokens":19}}`
		}
		svc, upstream, _ := newGeminiSingleCheckService(geminiSequenceUpstreamResponse{status: status, body: body})
		c, w := newGeminiNativeTestContext(t)
		result, err := svc.ForwardInteractions(context.Background(), c, geminiAPIKeyAccountWithTempRule(geminiAccountScoped401Rule()), "gemini-2.5-flash", false, []byte(`{"model":"gemini-2.5-flash","input":"hi"}`))
		require.NoError(t, err)
		require.Equal(t, 1, upstream.calls)
		require.True(t, result.FailedOutcome)
		require.NotContains(t, w.Body.String(), "private.example")
		require.Empty(t, c.GetString(GeminiInteractionIDKey))
		if status == 429 || status == 502 {
			require.Equal(t, 19, result.Usage.InputTokens)
		}
		if status == 429 {
			require.Equal(t, 429, w.Code)
		} else {
			require.Equal(t, 502, w.Code)
		}
	}
}

func TestReview031InteractionStreamAccounting(t *testing.T) {
	body := strings.Join([]string{
		"event: interaction.start\ndata: " + `{"interaction":{"id":"ix","model":"gemini-nano-banana-3","usage":{"total_input_tokens":22}}}`,
		"event: step.stop\ndata: " + `{"id":"step","status":"completed","model":"other"}`,
		"event: step.delta\ndata: " + `{"index":1,"id":"a","delta":{"type":"image","mime_type":"image/svg+xml","data":"vector"}}`,
		"event: step.delta\ndata: " + `{"index":1,"id":"b","delta":{"type":"image","mime_type":"image/png","data":"preview"}}`,
		"event: step.delta\ndata: " + `{"index":2,"id":"c","delta":{"type":"image","mime_type":"image/png","data":"layer"}}`,
		"event: step.delta\ndata: " + `{"index":2,"id":"c","delta":{"type":"image","mime_type":"image/png","data":"layer"}}`,
		"event: step.delta\ndata: " + `{"index":4,"id":"d","delta":{"type":"image","mime_type":"image/svg+xml","data":"layer2"}}`,
		"event: step.delta\ndata: " + `{"index":5,"id":"e","delta":{"type":"image","mime_type":"image/svg+xml","data":"layer3"}}`,
		"event: interaction.completed\ndata: " + `{"usageMetadata":{"cachedContentTokenCount":2},"interaction":{"model":"gemini-nano-banana-3","usage":{"total_output_tokens":15,"total_input_tokens":20,"output_tokens_by_modality":[{"modality":"image","tokens":13}]}}}`,
	}, "\n\n")
	svc, upstream, _ := newGeminiSingleCheckService(geminiSequenceUpstreamResponse{status: 200, body: body})
	c, w := newGeminiNativeTestContext(t)
	result, err := svc.ForwardInteractions(t.Context(), c, geminiAPIKeyAccountWithTempRule(geminiAccountScoped401Rule()), "gemini-nano-banana-3", true, []byte(`{"model":"gemini-nano-banana-3","input":"layers","stream":true,"generation_config":{"image_config":{"resolution":"8K"}}}`))
	require.NoError(t, err)
	require.Equal(t, 1, upstream.calls)
	require.False(t, result.FailedOutcome)
	require.Equal(t, "ix", c.GetString(GeminiInteractionIDKey))
	require.Equal(t, "gemini-nano-banana-3", result.UpstreamResponseModel)
	require.False(t, result.UpstreamResponseModelConflict)
	require.Equal(t, 18, result.Usage.InputTokens)
	require.Equal(t, 15, result.Usage.OutputTokens)
	require.Equal(t, 13, result.Usage.ImageOutputTokens)
	require.Equal(t, "8K", result.ImageSize)
	require.Equal(t, 4, result.ImageCount)
	require.Contains(t, w.Body.String(), "interaction.completed")
}

func TestReview031InteractionRejection(t *testing.T) {
	const rejection = `{"error":{"message":"rate limited"}}`
	for _, tc := range []struct {
		name, body  string
		readErr     error
		failover    bool
		inputTokens int
	}{
		{"complete", rejection, nil, true, 0},
		{"flat rejection", `{"code":429,"message":"quota exceeded"}`, nil, true, 0},
		{"created interaction ID", `{"id":"ix_123","error":{"message":"limited"}}`, nil, false, 0},
		{"empty response", `{}`, nil, false, 0},
		{"accepted interaction", `{"interaction":{"id":"ix_123","status":"in_progress"},"error":{"message":"limited"}}`, nil, false, 0},
		{"completed before error", `{"object":"interaction","id":"ix_123","status":"completed","outputs":[{"type":"text","text":"ok"}]}`, nil, false, 0},
		{"no rejection object", `null`, nil, false, 0},
		{"exact limit", rejection + strings.Repeat(" ", (2<<20)-len(rejection)), nil, true, 0},
		{"truncated counter", `{"usage":{"total_input_tokens":19`, nil, false, 0},
		{"usage before failure", `{"usage":{"total_input_tokens":19},"error":`, io.ErrUnexpectedEOF, false, 19},
		{"unrecognized usage", `{"usage":{"total_tokens":30},"error":{"message":"limited"}}`, nil, false, 0},
		{"broken stream", rejection, io.ErrUnexpectedEOF, false, 0},
		{"partial json", `{"error":{"message":"rate limited"},"usage":`, nil, false, 0},
		{"over limit", rejection + strings.Repeat(" ", 2<<20), nil, false, 0},
		{"usage after limit", `{"error":{"message":"` + strings.Repeat("x", 2<<20) + `"},"usage":{"total_input_tokens":9}}`, nil, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, upstream, _ := newGeminiSingleCheckService(geminiSequenceUpstreamResponse{status: 429, body: tc.body, readErr: tc.readErr})
			c, w := newGeminiNativeTestContext(t)
			result, err := svc.ForwardInteractions(t.Context(), c, geminiAPIKeyAccountWithTempRule(geminiAccountScoped401Rule()), "gemini-2.5-flash", false, []byte(`{"model":"gemini-2.5-flash","input":"hi"}`))
			require.Equal(t, 1, upstream.calls)
			if tc.failover {
				var failover *UpstreamFailoverError
				require.ErrorAs(t, err, &failover)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, result)
			require.True(t, result.FailedOutcome)
			require.Equal(t, http.StatusTooManyRequests, w.Code)
			require.Equal(t, tc.inputTokens, result.Usage.InputTokens)
		})
	}
}
