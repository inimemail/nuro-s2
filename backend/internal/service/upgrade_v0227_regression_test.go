//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestV0227CodexStringInputMatchesHTTP(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{`{"input":"hello"}`, `{"input":[{"type":"message","role":"user","content":"hello"}]}`},
		{`{"input":"  "}`, `{"input":[]}`},
	} {
		payload, changed, err := normalizeCodexWSStringInput([]byte(test.input))
		require.NoError(t, err)
		require.True(t, changed)
		require.JSONEq(t, test.want, string(payload))
	}
}

func TestV0227RetryAfterIsBoundedAndCapacityNeutral(t *testing.T) {
	for _, test := range []struct{ name, header, body, want string }{
		{"ceiling", "", `{"error":{"headers":{"retry-after-ms":1250}}}`, "2"},
		{"cap", "1000000000000000", "", "300"},
		{"invalid", "NaN", "", ""},
		{"capacity", "120", `{"error":{"code":"server_is_overloaded"}}`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			SetClientRetryAfter(c, http.StatusTooManyRequests, http.Header{"Retry-After": {test.header}}, []byte(test.body), nil)
			require.Equal(t, test.want, c.Writer.Header().Get("Retry-After"))
		})
	}
}

func TestV0227ManualResetUsesEarliestCompleteCredit(t *testing.T) {
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	credits, err := parseOpenAIRateLimitResetCreditDetails([]byte(`{"credits":[
		{"id":"late","expires_at":"2027-01-10T00:00:00Z","status":"available"},
		{"id":"used","expires_at":"2026-12-04T00:00:00Z","status":"used"},
		{"id":"early","expires_at":"2026-12-07T00:00:00Z","status":"available"}
	]}`))
	require.NoError(t, err)
	require.Equal(t, "early", earliestOpenAIManualResetCredit(credits, 2, now))
	require.Empty(t, earliestOpenAIManualResetCredit(credits, 3, now))
	credits = append(credits, credits[0])
	require.Empty(t, earliestOpenAIManualResetCredit(credits, 3, now))
}

func TestV0227WSReplayBudgetReturnsBytesOnRelease(t *testing.T) {
	var budget wsReplayBudget
	before := wsReplayBytes.Load()
	require.True(t, budget.retain(1024))
	require.False(t, budget.retain(wsReplayConnectionLimit+1))
	require.EqualValues(t, before+1024, wsReplayBytes.Load())
	require.True(t, budget.retain(0))
	require.Equal(t, before, wsReplayBytes.Load())
}

func TestV0227WSReplayRejectsOverBudgetBeforeReturningPartialHistory(t *testing.T) {
	var budgets [8]wsReplayBudget
	defer func() {
		for i := range budgets {
			budgets[i].retain(0)
		}
	}()
	history := []json.RawMessage{json.RawMessage(`{"type":"function_call","call_id":"call_1"}`)}
	require.True(t, budgets[0].retain(replayBytes(history)))
	for i := 1; i < len(budgets); i++ {
		require.True(t, budgets[i].retain(wsReplayConnectionLimit))
	}
	var remainder wsReplayBudget
	defer remainder.retain(0)
	var attemptBudget wsReplayBudget
	defer attemptBudget.retain(0)
	require.True(t, remainder.retain(wsReplayConnectionLimit-budgets[0].used-1))
	payload := []byte(`{"input":[{"type":"function_call_output","call_id":"call_1","output":"ok"}]}`)
	items, exists, err := buildOpenAIWSReplayInputSequence(history, true, payload, true, &attemptBudget)
	require.ErrorIs(t, err, errWSReplayLimit)
	require.False(t, exists)
	require.Nil(t, items)
	require.Equal(t, replayBytes(history), budgets[0].used)
	require.Zero(t, attemptBudget.used)

	remainder.retain(0)
	items, exists, err = buildOpenAIWSReplayInputSequence(history, true, payload, true, &attemptBudget)
	require.NoError(t, err)
	require.True(t, exists)
	require.Len(t, items, 2)
	items, retained := budgets[0].mergeToolOutput(items, &openAIWSToolCallReplayCollector{overflow: true})
	require.False(t, retained)
	require.Nil(t, items)
}

func TestV0227WSReplayCanReplaceAttemptInputAtProcessLimit(t *testing.T) {
	history := []json.RawMessage{json.RawMessage(`{"type":"message","role":"user","content":"first turn"}`)}
	var historyBudget, attemptBudget wsReplayBudget
	defer historyBudget.retain(0)
	defer attemptBudget.retain(0)
	require.True(t, historyBudget.retain(replayBytes(history)))
	payload := []byte(`{"input":[{"type":"message","role":"user","content":"next turn"}]}`)
	items, _, err := buildOpenAIWSReplayInputSequence(history, true, payload, true, &attemptBudget)
	require.NoError(t, err)
	require.Len(t, items, 2)

	var other [8]wsReplayBudget
	defer func() {
		for i := range other {
			other[i].retain(0)
		}
	}()
	for i := range other {
		require.True(t, other[i].retain(min(int64(wsReplayConnectionLimit), wsReplayProcessLimit-wsReplayBytes.Load())))
	}
	require.EqualValues(t, wsReplayProcessLimit, wsReplayBytes.Load())

	items = nil
	attemptBudget.retain(0)
	items, _, err = buildOpenAIWSReplayInputSequence(history, true, payload, true, &attemptBudget)
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, replayBytes(history), historyBudget.used)
	historyBudget.take(&attemptBudget)
	items, retained := historyBudget.mergeToolOutput(items, &openAIWSToolCallReplayCollector{})
	require.True(t, retained)
	require.Len(t, items, 2)
	require.EqualValues(t, wsReplayProcessLimit, wsReplayBytes.Load())
}

func TestV0227WSReplayTransfersToolReservationAtProcessLimit(t *testing.T) {
	var historyBudget wsReplayBudget
	defer historyBudget.retain(0)
	history := []json.RawMessage{json.RawMessage(`{"type":"message","role":"user"}`)}
	require.True(t, historyBudget.retain(replayBytes(history)))

	var collector openAIWSToolCallReplayCollector
	defer collector.reset()
	collector.AddEvent("response.output_item.done", []byte(`{"item":{"type":"function_call","id":"fc_1","call_id":"call_1"}}`))
	outputSize := replayBytes(collector.items)
	require.Positive(t, outputSize)

	var other [8]wsReplayBudget
	defer func() {
		for i := range other {
			other[i].retain(0)
		}
	}()
	for i := 0; i < len(other)-1; i++ {
		require.True(t, other[i].retain(wsReplayConnectionLimit))
	}
	require.True(t, other[len(other)-1].retain(wsReplayProcessLimit-wsReplayBytes.Load()))

	items, retained := historyBudget.mergeToolOutput(history, &collector)
	require.True(t, retained)
	require.Len(t, items, 2)
	require.Equal(t, "call_1", gjson.GetBytes(items[1], "call_id").String())
	require.Zero(t, collector.budget.used)
	require.Empty(t, collector.items)
	require.Equal(t, replayBytes(history)+outputSize, historyBudget.used)
}

func TestV0227CodexMetadataETagRequiresCurrentProjection(t *testing.T) {
	group := &Group{ID: 227, ModelsListConfig: GroupModelsListConfig{Enabled: true, Models: []string{"gpt-5.6"}}}
	apiKey := &APIKey{ID: 228, Group: group}
	account := &Account{ID: 229, UpdatedAt: time.Now()}
	manifest := &CodexModelsManifest{ETag: `"projected"`, upstreamETag: `W/"upstream"`}
	RecordCodexClientETag(apiKey, account, codexModelsManifestForClient(manifest, manifest.ETag))
	defer RecordCodexClientETag(apiKey, account, &CodexModelsManifest{})
	frame := []byte(`{"type":"codex.response.metadata","headers":{"X-Models-ETag":"upstream","extra":"value"}}`)
	rewrite := func(key *APIKey, selected *Account, payload []byte) []byte {
		scope, ok := newCodexClientETagScope(key, selected)
		require.True(t, ok)
		return rewriteCodexClientMetadata(context.WithValue(context.Background(), codexClientETagContextKey{}, scope), payload)
	}
	require.Equal(t, manifest.ETag, gjson.GetBytes(rewrite(apiKey, account, frame), "headers.X-Models-ETag").String())
	single := []byte(`{"type":"codex.response.metadata","headers":{"X-Models-ETag":["upstream"],"extra":"value"}}`)
	updated := gjson.GetBytes(rewrite(apiKey, account, single), "headers")
	require.Equal(t, manifest.ETag, updated.Get("X-Models-ETag.0").String())
	require.Equal(t, "value", updated.Get("extra").String())
	multiple := []byte(`{"type":"codex.response.metadata","headers":{"X-Models-ETag":["upstream","other"]}}`)
	require.Equal(t, multiple, rewrite(apiKey, account, multiple))
	require.Equal(t, frame, rewrite(&APIKey{ID: 230, Group: group}, account, frame))
	newAccount := *account
	newAccount.UpdatedAt = newAccount.UpdatedAt.Add(time.Second)
	require.Equal(t, frame, rewrite(apiKey, &newAccount, frame))
	newGroup := *group
	newGroup.CodexModelsManifestConfig.KeepHiddenAutoModes = true
	require.Equal(t, frame, rewrite(&APIKey{ID: apiKey.ID, Group: &newGroup}, account, frame))
}

type catalogBenchmarkUpstream struct {
	HTTPUpstream
	calls atomic.Int64
}

func (u *catalogBenchmarkUpstream) DoWithTLS(*http.Request, string, int64, int, *tlsfingerprint.Profile) (*http.Response, error) {
	u.calls.Add(1)
	body := `{"data":[{"id":"gpt-5.6","supported_endpoints":["/v1/responses"]}]}`
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

type catalogBenchmarkRepo struct {
	AccountRepository
	written chan struct{}
}

func (r *catalogBenchmarkRepo) UpdateAdditionalProviderUsage(ctx context.Context, _ *Account, data map[string]any) (bool, error) {
	if _, ok := data["command_code_model_protocols"]; !ok {
		return false, errors.New("catalog missing")
	}
	select {
	case r.written <- struct{}{}:
		return true, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func BenchmarkV0227CommandCodeCatalogRefresh(b *testing.B) {
	for _, scenario := range []string{"fresh", "backoff", "expired"} {
		b.Run(scenario, func(b *testing.B) {
			upstream := &catalogBenchmarkUpstream{}
			repo := &catalogBenchmarkRepo{written: make(chan struct{}, 1)}
			svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream, accountRepo: repo}
			account := &Account{ID: 12300227, Platform: PlatformCommandCode, Type: AccountTypeAPIKey,
				Credentials: map[string]any{"api_protocol": "adaptive", "base_url": "https://api.commandcode.ai/v1", "api_key": "benchmark"},
			}
			clearBackoff := func() {
				commandCodeCatalogRefresh.Lock()
				clear(commandCodeCatalogRefresh.next)
				commandCodeCatalogRefresh.Unlock()
			}
			waitRefresh := func() {
				select {
				case <-repo.written:
				case <-time.After(time.Second):
					b.Fatal("catalog refresh did not reach repository")
				}
				for len(commandCodeCatalogRefresh.slots) != 0 {
					runtime.Gosched()
				}
			}
			clearBackoff()
			b.Cleanup(clearBackoff)
			if scenario == "fresh" {
				account.Extra = map[string]any{"command_code_catalog_updated_at": time.Now().UTC().Format(time.RFC3339Nano)}
			}
			if scenario == "backoff" {
				svc.refreshCommandCodeModelCatalog(account)
				waitRefresh()
			}
			before := upstream.calls.Load()
			var samples []time.Duration
			b.ReportAllocs()
			for b.Loop() {
				start := time.Now()
				svc.refreshCommandCodeModelCatalog(account)
				if len(samples) < 20_000 {
					samples = append(samples, time.Since(start))
				}
				if scenario == "expired" {
					b.StopTimer()
					waitRefresh()
					clearBackoff()
					b.StartTimer()
				}
			}
			slices.Sort(samples)
			b.ReportMetric(float64(samples[(len(samples)-1)*99/100].Nanoseconds()), "p99-ns")
			b.ReportMetric(float64(upstream.calls.Load()-before)/float64(b.N), "refresh/op")
		})
	}
}
