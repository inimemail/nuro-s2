package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// Mock
// ---------------------------------------------------------------------------

// mockTempUnscheduler 记录 TempUnscheduleRetryableError 的调用信息。
type mockTempUnscheduler struct {
	calls []tempUnscheduleCall
}

type tempUnscheduleCall struct {
	accountID   int64
	failoverErr *service.UpstreamFailoverError
}

func (m *mockTempUnscheduler) TempUnscheduleRetryableError(_ context.Context, accountID int64, failoverErr *service.UpstreamFailoverError) {
	m.calls = append(m.calls, tempUnscheduleCall{accountID: accountID, failoverErr: failoverErr})
}

// ---------------------------------------------------------------------------
// Helper
// ---------------------------------------------------------------------------

func newTestFailoverErr(statusCode int, retryable, forceBilling bool) *service.UpstreamFailoverError {
	return &service.UpstreamFailoverError{
		StatusCode:             statusCode,
		RetryableOnSameAccount: retryable,
		ForceCacheBilling:      forceBilling,
	}
}

func TestLockOpenAIModelRoutingFailoverPriorityHonorsGroupToggle(t *testing.T) {
	account := &service.Account{
		ID:          901,
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Credentials: map[string]any{"pool_mode": true},
		Priority:    2,
	}
	failoverErr := &service.UpstreamFailoverError{
		StatusCode:           http.StatusNotFound,
		SkipPoolSoftCooldown: true,
		Message:              `Model "gpt-5.4-mini" is not supported by any configured account in this group`,
		ResponseBody:         []byte(`{"error":{"message":"Model \"gpt-5.4-mini\" is not supported by any configured account in this group","type":"model_not_found"}}`),
	}

	openGroup := &service.Group{Platform: service.PlatformOpenAI, StrictModelPriorityOnModelMismatch: true}
	require.Equal(t, -1, lockOpenAIModelRoutingFailoverPriority(-1, account, failoverErr, true, openGroup))

	strictGroup := &service.Group{Platform: service.PlatformOpenAI}
	require.Equal(t, account.Priority, lockOpenAIModelRoutingFailoverPriority(-1, account, failoverErr, true, strictGroup))
	require.Equal(t, account.Priority, lockOpenAIModelRoutingFailoverPriority(-1, account, failoverErr, true, nil))

	nonOpenAIGroup := &service.Group{Platform: service.PlatformAnthropic, StrictModelPriorityOnModelMismatch: true}
	require.Equal(t, account.Priority, lockOpenAIModelRoutingFailoverPriority(-1, account, failoverErr, true, nonOpenAIGroup))
	require.Equal(t, -1, lockOpenAIModelRoutingFailoverPriority(-1, account, failoverErr, false, openGroup))

	accountCapabilityErr := &service.UpstreamFailoverError{
		StatusCode:           http.StatusNotFound,
		SkipPoolSoftCooldown: true,
		Message:              "model is not available for this account",
		ResponseBody:         []byte(`{"error":{"message":"model is not available for this account"}}`),
	}
	require.Equal(t, -1, lockOpenAIModelRoutingFailoverPriority(-1, account, accountCapabilityErr, false, openGroup))
	require.Equal(t, account.Priority, lockOpenAIModelRoutingFailoverPriority(-1, account, accountCapabilityErr, false, strictGroup))

	// The Responses bridge can reject a Chat-only account before sending a request.
	// This branch also applies to accounts outside Pool mode.
	account.Credentials = nil
	chatOnlyErr := &service.UpstreamFailoverError{
		StatusCode: http.StatusBadRequest,
		Reason:     service.OpenAIResponsesToolsUnsupportedReason,
	}
	require.Equal(t, account.Priority, lockOpenAIModelRoutingFailoverPriority(-1, account, chatOnlyErr, false, strictGroup))
	require.Equal(t, -1, lockOpenAIModelRoutingFailoverPriority(-1, account, chatOnlyErr, true, openGroup))
	require.Equal(t, 1, lockOpenAIModelRoutingFailoverPriority(1, account, chatOnlyErr, true, strictGroup))
}

func TestFailoverClientGone(t *testing.T) {
	t.Run("client cancellation returns 499", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		writer := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(writer)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(ctx)

		require.True(t, failoverClientGone(c))
		require.Equal(t, statusClientClosedRequest, c.Writer.Status())
	})

	t.Run("internal deadline is not a client cancellation", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		writer := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(writer)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(ctx)

		require.False(t, failoverClientGone(c))
		require.False(t, c.Writer.Written())
	})
}

// ---------------------------------------------------------------------------
// NewFailoverState 测试
// ---------------------------------------------------------------------------

func TestNewFailoverState(t *testing.T) {
	t.Run("初始化字段正确", func(t *testing.T) {
		fs := NewFailoverState(5, true)
		require.Equal(t, 5, fs.MaxSwitches)
		require.Equal(t, 0, fs.SwitchCount)
		require.NotNil(t, fs.FailedAccountIDs)
		require.Empty(t, fs.FailedAccountIDs)
		require.NotNil(t, fs.SameAccountRetryCount)
		require.Empty(t, fs.SameAccountRetryCount)
		require.NotNil(t, fs.SameAccountRetryStart)
		require.Empty(t, fs.SameAccountRetryStart)
		require.Nil(t, fs.LastFailoverErr)
		require.False(t, fs.ForceCacheBilling)
		require.True(t, fs.hasBoundSession)
	})

	t.Run("无绑定会话", func(t *testing.T) {
		fs := NewFailoverState(3, false)
		require.Equal(t, 3, fs.MaxSwitches)
		require.False(t, fs.hasBoundSession)
	})

	t.Run("零最大切换次数", func(t *testing.T) {
		fs := NewFailoverState(0, false)
		require.Equal(t, 0, fs.MaxSwitches)
	})
}

func TestRejectedAttemptRetryAfterHonorsExecutionAndBudget(t *testing.T) {
	account := &service.Account{
		ID:       8801,
		Type:     service.AccountTypeAPIKey,
		Platform: service.PlatformOpenAI,
		Credentials: map[string]any{
			"pool_mode":                         true,
			"upstream_concurrency_race_enabled": true,
		},
	}
	longHeaders, shortHeaders := make(http.Header), make(http.Header)
	longHeaders.Set("Retry-After", "8")
	shortHeaders.Set("Retry-After", "1")
	longWait := &service.UpstreamFailoverError{
		StatusCode: http.StatusTooManyRequests, AttemptID: "attempt",
		ResponseHeaders: longHeaders,
	}
	shortWait := &service.UpstreamFailoverError{
		StatusCode: http.StatusTooManyRequests, AttemptID: "attempt",
		ResponseHeaders: shortHeaders,
	}
	if _, retry := planSameAccountRetryWithMaxElapsed(account, map[int64]int{}, map[int64]time.Time{}, 500*time.Millisecond, 2*time.Second, longWait); retry {
		t.Fatal("same-account retry must be skipped when Retry-After exceeds its budget")
	}
	if _, retry := planSameAccountRetryWithMaxElapsed(account, map[int64]int{}, map[int64]time.Time{}, 500*time.Millisecond, 4*time.Second, shortWait); !retry {
		t.Fatal("same-account retry should remain eligible when Retry-After fits its budget")
	}
	unknown := *shortWait
	unknown.ExecutionUnknown = true
	if delay := rejectedAttemptRetryAfter(&unknown, time.Now()); delay != 0 {
		t.Fatalf("execution-unknown response must not schedule replay, got %v", delay)
	}
	preSendHeaders := make(http.Header)
	preSendHeaders.Set("Retry-After", "3")
	preSend := &service.UpstreamFailoverError{
		StatusCode: http.StatusServiceUnavailable, AttemptID: "attempt",
		ResponseHeaders: preSendHeaders,
	}
	if delay := rejectedAttemptRetryAfter(preSend, time.Now()); delay != 3*time.Second {
		t.Fatalf("expected bounded pre-send Retry-After of 3s, got %v", delay)
	}
	preSend.UpstreamRequestBodyStarted = true
	if delay := rejectedAttemptRetryAfter(preSend, time.Now()); delay != 0 {
		t.Fatalf("request-body-started 503 must not replay, got %v", delay)
	}
}

func TestHandleFailoverErrorForAccountUsesRaceRetryTiming(t *testing.T) {
	account := &service.Account{
		ID:       42,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode":                                true,
			"pool_mode_retry_count":                    2,
			"upstream_concurrency_race_enabled":        true,
			"upstream_concurrency_race_retry_delay_ms": 10,
			"upstream_concurrency_race_max_elapsed_ms": 500,
		},
	}
	fs := NewFailoverState(3, false)
	mock := &mockTempUnscheduler{}
	err := newTestFailoverErr(http.StatusBadGateway, true, false)

	startedAt := time.Now()
	action := fs.HandleFailoverErrorForAccount(context.Background(), mock, account, err)

	require.Equal(t, FailoverContinue, action)
	require.Equal(t, 1, fs.SameAccountRetryCount[account.ID])
	require.GreaterOrEqual(t, time.Since(startedAt), 10*time.Millisecond)
	require.Less(t, time.Since(startedAt), 200*time.Millisecond)
	require.Empty(t, mock.calls)
}

func TestHandleFailoverErrorForAccountHonorsRaceElapsedBudget(t *testing.T) {
	account := &service.Account{
		ID:       43,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode":                                true,
			"pool_mode_retry_count":                    20,
			"upstream_concurrency_race_enabled":        true,
			"upstream_concurrency_race_retry_delay_ms": 10,
			"upstream_concurrency_race_max_elapsed_ms": 500,
		},
	}
	fs := NewFailoverState(3, false)
	fs.SameAccountRetryStart[account.ID] = time.Now().Add(-time.Second)
	mock := &mockTempUnscheduler{}
	err := newTestFailoverErr(http.StatusBadGateway, true, false)

	action := fs.HandleFailoverErrorForAccount(context.Background(), mock, account, err)

	require.Equal(t, FailoverContinue, action)
	require.Zero(t, fs.SameAccountRetryCount[account.ID])
	require.Contains(t, fs.FailedAccountIDs, account.ID)
	require.Empty(t, mock.calls, "pool account must not be marked temporarily unschedulable")
}

func TestHandleFailoverErrorForAccountDoesNotReenableRejectedRaceError(t *testing.T) {
	account := &service.Account{
		ID:       44,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode":                         true,
			"upstream_concurrency_race_enabled": true,
			"upstream_concurrency_race_http_rules": []any{
				map[string]any{"matcher": "503", "max_retries": 3},
			},
		},
	}
	fs := NewFailoverState(3, false)
	mock := &mockTempUnscheduler{}
	// The service classifier has already rejected this as a user/configuration
	// error. The status rule must only cap eligible errors, not reclassify them.
	failoverErr := &service.UpstreamFailoverError{
		StatusCode:             http.StatusServiceUnavailable,
		RetryableOnSameAccount: false,
		SkipPoolSoftCooldown:   true,
	}

	action := fs.HandleFailoverErrorForAccount(context.Background(), mock, account, failoverErr)

	require.Equal(t, FailoverContinue, action)
	require.Zero(t, fs.SameAccountRetryCount[account.ID])
	require.Contains(t, fs.FailedAccountIDs, account.ID)
	require.False(t, failoverErr.RetryableOnSameAccount)
}

func TestHandleFailoverErrorForAccountTracksExactRetryAccount(t *testing.T) {
	account := &service.Account{
		ID:       45,
		Platform: service.PlatformAnthropic,
		Type:     service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode":                                true,
			"pool_mode_retry_count":                    2,
			"upstream_concurrency_race_enabled":        true,
			"upstream_concurrency_race_retry_delay_ms": 1,
		},
	}
	fs := NewFailoverState(3, false)
	mock := &mockTempUnscheduler{}
	failoverErr := newTestFailoverErr(http.StatusBadGateway, true, false)

	action := fs.HandleFailoverErrorForAccount(context.Background(), mock, account, failoverErr)

	require.Equal(t, FailoverContinue, action)
	require.Equal(t, account.ID, fs.pendingSameAccountRetryID())
	require.NotContains(t, fs.FailedAccountIDs, account.ID)

	action = fs.settleUnavailableSameAccountRetry(context.Background(), mock)
	require.Equal(t, FailoverContinue, action)
	require.Zero(t, fs.pendingSameAccountRetryID())
	require.Contains(t, fs.FailedAccountIDs, account.ID)
	require.Equal(t, 1, fs.SwitchCount)
	require.Empty(t, mock.calls, "pool account must keep failover state request-local")
}

func TestHandleFailoverErrorForAccountTempUnschedulesOnlyNonPool(t *testing.T) {
	failoverErr := newTestFailoverErr(http.StatusBadGateway, true, false)

	nonPool := &service.Account{ID: 46, Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey}
	nonPoolState := NewFailoverState(3, false)
	nonPoolState.SameAccountRetryCount[nonPool.ID] = maxSameAccountRetries
	nonPoolMock := &mockTempUnscheduler{}
	require.Equal(t, FailoverContinue, nonPoolState.HandleFailoverErrorForAccount(context.Background(), nonPoolMock, nonPool, failoverErr))
	require.Len(t, nonPoolMock.calls, 1)

	pool := &service.Account{
		ID:       47,
		Platform: service.PlatformAnthropic,
		Type:     service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode":             true,
			"pool_mode_retry_count": 1,
		},
	}
	poolState := NewFailoverState(3, false)
	poolState.SameAccountRetryCount[pool.ID] = pool.GetPoolModeRetryCount()
	poolMock := &mockTempUnscheduler{}
	require.Equal(t, FailoverContinue, poolState.HandleFailoverErrorForAccount(context.Background(), poolMock, pool, failoverErr))
	require.Empty(t, poolMock.calls)
}

func TestFailoverStateRejectsDelayEqualToElapsedBudget(t *testing.T) {
	fs := NewFailoverState(3, false)

	require.False(t, fs.sameAccountRetryAllowed(44, 1, 500*time.Millisecond, 500*time.Millisecond))
	require.Zero(t, fs.SameAccountRetryCount[44])
}

// ---------------------------------------------------------------------------
// sleepWithContext 测试
// ---------------------------------------------------------------------------

func TestSleepWithContext(t *testing.T) {
	t.Run("零时长立即返回true", func(t *testing.T) {
		start := time.Now()
		ok := sleepWithContext(context.Background(), 0)
		require.True(t, ok)
		require.Less(t, time.Since(start), 50*time.Millisecond)
	})

	t.Run("负时长立即返回true", func(t *testing.T) {
		start := time.Now()
		ok := sleepWithContext(context.Background(), -1*time.Second)
		require.True(t, ok)
		require.Less(t, time.Since(start), 50*time.Millisecond)
	})

	t.Run("正常等待后返回true", func(t *testing.T) {
		start := time.Now()
		ok := sleepWithContext(context.Background(), 50*time.Millisecond)
		elapsed := time.Since(start)
		require.True(t, ok)
		require.GreaterOrEqual(t, elapsed, 40*time.Millisecond)
		require.Less(t, elapsed, 500*time.Millisecond)
	})

	t.Run("已取消context立即返回false", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		start := time.Now()
		ok := sleepWithContext(ctx, 5*time.Second)
		require.False(t, ok)
		require.Less(t, time.Since(start), 50*time.Millisecond)
	})

	t.Run("等待期间context取消返回false", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(30 * time.Millisecond)
			cancel()
		}()

		start := time.Now()
		ok := sleepWithContext(ctx, 5*time.Second)
		elapsed := time.Since(start)
		require.False(t, ok)
		require.Less(t, elapsed, 500*time.Millisecond)
	})
}

func TestPlanSameAccountRetryZeroDelayDoesNotReserveElapsedBudget(t *testing.T) {
	account := &service.Account{
		ID:       100,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Status:   service.StatusActive,
		Priority: 1,
		Credentials: map[string]any{
			"pool_mode":                                true,
			"pool_mode_retry_count":                    5,
			"upstream_concurrency_race_retry_count":    5,
			"upstream_concurrency_race_enabled":        true,
			"upstream_concurrency_race_max_elapsed_ms": 500,
		},
	}
	counts := map[int64]int{}
	starts := map[int64]time.Time{account.ID: time.Now().Add(-450 * time.Millisecond)}

	if _, ok := planSameAccountRetry(account, counts, starts, 100*time.Millisecond); ok {
		t.Fatal("expected non-zero delay to be rejected when it would exceed elapsed budget")
	}
	require.Equal(t, 0, counts[account.ID])

	plan, ok := planSameAccountRetry(account, counts, starts, 0)
	require.True(t, ok)
	require.Equal(t, 1, plan.RetryCount)
	require.Equal(t, 5, plan.RetryLimit)
	require.Equal(t, time.Duration(0), plan.Delay)
}

func TestPlanSameAccountRetryRejectsDelayEqualToElapsedBudget(t *testing.T) {
	account := &service.Account{
		ID:       105,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Status:   service.StatusActive,
		Credentials: map[string]any{
			"pool_mode":                                true,
			"pool_mode_retry_count":                    5,
			"upstream_concurrency_race_retry_count":    5,
			"upstream_concurrency_race_enabled":        true,
			"upstream_concurrency_race_max_elapsed_ms": 500,
		},
	}
	counts := map[int64]int{}
	starts := map[int64]time.Time{}

	_, retry := planSameAccountRetry(account, counts, starts, 500*time.Millisecond)

	require.False(t, retry)
	require.Zero(t, counts[account.ID])
	_, started := starts[account.ID]
	require.True(t, started)
}

func TestPlanSameAccountRetryWithMaxElapsedOnlyShortensConfiguredBudget(t *testing.T) {
	account := &service.Account{
		ID:       101,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Status:   service.StatusActive,
		Priority: 1,
		Credentials: map[string]any{
			"pool_mode":                                true,
			"pool_mode_retry_count":                    50,
			"upstream_concurrency_race_retry_count":    50,
			"upstream_concurrency_race_enabled":        true,
			"upstream_concurrency_race_max_elapsed_ms": 5000,
		},
	}
	startedAt := time.Now().Add(-2 * time.Second)

	legacyCounts := map[int64]int{}
	legacyPlan, legacyRetry := planSameAccountRetry(account, legacyCounts, map[int64]time.Time{account.ID: startedAt}, 10*time.Millisecond)
	require.True(t, legacyRetry)
	require.Equal(t, 5*time.Second, legacyPlan.MaxElapsed)

	clampedCounts := map[int64]int{}
	clampedPlan, clampedRetry := planSameAccountRetryWithMaxElapsed(account, clampedCounts, map[int64]time.Time{account.ID: startedAt}, 10*time.Millisecond, 1500*time.Millisecond)
	require.False(t, clampedRetry)
	require.Equal(t, 1500*time.Millisecond, clampedPlan.MaxElapsed)
	require.Zero(t, clampedCounts[account.ID])
}

func TestPlanSameAccountRetryWithMaxElapsedDoesNotExtendSmallerOrUnlimitedBudget(t *testing.T) {
	limited := &service.Account{
		ID:       102,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Status:   service.StatusActive,
		Credentials: map[string]any{
			"pool_mode":                                true,
			"pool_mode_retry_count":                    5,
			"upstream_concurrency_race_retry_count":    5,
			"upstream_concurrency_race_enabled":        true,
			"upstream_concurrency_race_max_elapsed_ms": 1000,
		},
	}
	plan, retry := planSameAccountRetryWithMaxElapsed(
		limited,
		map[int64]int{},
		map[int64]time.Time{limited.ID: time.Now().Add(-900 * time.Millisecond)},
		200*time.Millisecond,
		1500*time.Millisecond,
	)
	require.False(t, retry)
	require.Equal(t, time.Second, plan.MaxElapsed)

	unlimited := &service.Account{
		ID:       103,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Status:   service.StatusActive,
		Credentials: map[string]any{
			"pool_mode":             true,
			"pool_mode_retry_count": 5,
		},
	}
	plan, retry = planSameAccountRetryWithMaxElapsed(
		unlimited,
		map[int64]int{},
		map[int64]time.Time{unlimited.ID: time.Now().Add(-time.Hour)},
		0,
		1500*time.Millisecond,
	)
	require.True(t, retry)
	require.Zero(t, plan.MaxElapsed)
}

func TestPlanSameAccountRetryUsesConfiguredFiftyAttempts(t *testing.T) {
	account := &service.Account{
		ID:       104,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Status:   service.StatusActive,
		Credentials: map[string]any{
			"pool_mode":                                true,
			"pool_mode_retry_count":                    50,
			"upstream_concurrency_race_retry_count":    50,
			"upstream_concurrency_race_enabled":        true,
			"upstream_concurrency_race_max_elapsed_ms": 5000,
		},
	}
	counts := map[int64]int{}
	starts := map[int64]time.Time{account.ID: time.Now()}

	for retryNumber := 1; retryNumber <= 50; retryNumber++ {
		plan, retry := planSameAccountRetry(account, counts, starts, 10*time.Millisecond)
		require.True(t, retry)
		require.Equal(t, 50, plan.RetryLimit)
		require.Equal(t, retryNumber, plan.RetryCount)
		require.Equal(t, 5*time.Second, plan.MaxElapsed)
	}

	plan, retry := planSameAccountRetry(account, counts, starts, 10*time.Millisecond)
	require.False(t, retry)
	require.Equal(t, 50, plan.RetryLimit)
	require.Equal(t, 50, counts[account.ID])
}

func TestPlanSameAccountRetryUsesIndependentRaceRuleLimits(t *testing.T) {
	account := &service.Account{
		ID: 105, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode": true, "pool_mode_retry_count": 20,
			"upstream_concurrency_race_enabled":        true,
			"upstream_concurrency_race_max_elapsed_ms": 5000,
			"upstream_concurrency_race_http_rules": []any{
				map[string]any{"matcher": "5xx", "max_retries": 2},
				map[string]any{"matcher": "502", "max_retries": 1},
				map[string]any{"matcher": "503", "max_retries": 3},
			},
		},
	}
	counts := map[int64]int{}
	ruleCounts := make(sameAccountRetryRuleCounts)
	starts := map[int64]time.Time{}
	for i := 0; i < 1; i++ {
		err := &service.UpstreamFailoverError{StatusCode: http.StatusBadGateway, RetryableOnSameAccount: true}
		_, ok := planSameAccountRetryWithRuleCounts(account, counts, ruleCounts, starts, 0, 0, err)
		require.True(t, ok)
	}
	err502 := &service.UpstreamFailoverError{StatusCode: http.StatusBadGateway, RetryableOnSameAccount: true}
	_, ok := planSameAccountRetryWithRuleCounts(account, counts, ruleCounts, starts, 0, 0, err502)
	require.False(t, ok)
	for i := 0; i < 3; i++ {
		err503 := &service.UpstreamFailoverError{StatusCode: http.StatusServiceUnavailable, RetryableOnSameAccount: true}
		_, ok := planSameAccountRetryWithRuleCounts(account, counts, ruleCounts, starts, 0, 0, err503)
		require.True(t, ok)
	}
	err503 := &service.UpstreamFailoverError{StatusCode: http.StatusServiceUnavailable, RetryableOnSameAccount: true}
	_, ok = planSameAccountRetryWithRuleCounts(account, counts, ruleCounts, starts, 0, 0, err503)
	require.False(t, ok)
	require.Equal(t, 4, counts[account.ID], "the total counter increments once per accepted retry")
}

func TestPlanSameAccountRetryRejectsRaceStatusWithoutRule(t *testing.T) {
	account := &service.Account{
		ID: 106, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode": true, "upstream_concurrency_race_enabled": true,
			"upstream_concurrency_race_http_rules": []any{
				map[string]any{"matcher": "503", "max_retries": 3},
			},
		},
	}
	err := &service.UpstreamFailoverError{StatusCode: http.StatusTooManyRequests, RetryableOnSameAccount: true}
	_, ok := planSameAccountRetryWithRuleCounts(account, map[int64]int{}, make(sameAccountRetryRuleCounts), map[int64]time.Time{}, 0, 0, err)
	require.False(t, ok)
}

func TestPlanSameAccountRetryRequiresErrorForRaceRuleAccounting(t *testing.T) {
	account := &service.Account{
		ID: 108, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode": true, "upstream_concurrency_race_enabled": true,
		},
	}
	_, ok := planSameAccountRetryWithRuleCounts(
		account,
		map[int64]int{},
		make(sameAccountRetryRuleCounts),
		map[int64]time.Time{},
		0,
		0,
	)
	require.False(t, ok)
}

func TestPlanSameAccountRetryResolvesHTTPRuleForCurrentAccount(t *testing.T) {
	account := &service.Account{
		ID: 107, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode": true, "upstream_concurrency_race_enabled": true,
			"upstream_concurrency_race_http_rules": []any{
				map[string]any{"matcher": "502", "max_retries": 1},
				map[string]any{"matcher": "503", "max_retries": 3},
			},
		},
	}
	ruleCounts := sameAccountRetryRuleCounts{
		account.ID: {"502": 1},
	}
	// Simulate metadata produced before an account switch. The current HTTP
	// status must select this account's 503 rule instead of trusting stale 502.
	failoverErr := &service.UpstreamFailoverError{
		StatusCode:             http.StatusServiceUnavailable,
		RetryableOnSameAccount: true,
		RetryRuleKey:           "502",
		RetryRuleLimit:         1,
	}

	plan, ok := planSameAccountRetryWithRuleCounts(account, map[int64]int{}, ruleCounts, map[int64]time.Time{}, 0, 0, failoverErr)

	require.True(t, ok)
	require.Equal(t, "503", plan.RuleKey)
	require.Equal(t, 3, plan.RuleLimit)
}

func TestPlanSameAccountRetryDoesNotTrustStaleTransportMarkerForHTTPStatus(t *testing.T) {
	account := &service.Account{
		ID: 111, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode": true, "upstream_concurrency_race_enabled": true,
			"upstream_concurrency_race_http_rules": []any{
				map[string]any{"matcher": "503", "max_retries": 2},
			},
		},
	}
	ruleCounts := make(sameAccountRetryRuleCounts)
	failoverErr := &service.UpstreamFailoverError{
		StatusCode:             http.StatusServiceUnavailable,
		RetryableOnSameAccount: true,
		RetryRuleKey:           "transport", // stale metadata from a prior synthetic failure
		RetryRuleLimit:         1,
	}

	plan, ok := planSameAccountRetryWithRuleCounts(account, map[int64]int{}, ruleCounts, map[int64]time.Time{}, 0, 0, failoverErr)

	require.True(t, ok)
	require.Equal(t, "503", plan.RuleKey)
	require.Equal(t, 2, plan.RuleLimit)
}

func TestPlanSameAccountRetryDoesNotTreatReal502AsTransport(t *testing.T) {
	account := &service.Account{
		ID: 112, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode": true, "upstream_concurrency_race_enabled": true,
			"upstream_concurrency_race_http_rules": []any{
				map[string]any{"matcher": "502", "max_retries": 2},
				map[string]any{"matcher": "5xx", "max_retries": 3},
			},
		},
	}
	failoverErr := &service.UpstreamFailoverError{
		StatusCode:             http.StatusBadGateway,
		RetryableOnSameAccount: true,
		RetryRuleKey:           "transport",
		RetryRuleLimit:         1,
		RetryRuleTransport:     false,
	}

	plan, ok := planSameAccountRetryWithRuleCounts(account, map[int64]int{}, make(sameAccountRetryRuleCounts), map[int64]time.Time{}, 0, 0, failoverErr)

	require.True(t, ok)
	require.Equal(t, "502", plan.RuleKey)
	require.Equal(t, 2, plan.RuleLimit)
}

func TestPlanSameAccountRetrySharesRaceDeadlineAcrossAccounts(t *testing.T) {
	newAccount := func(id int64, maxElapsed int) *service.Account {
		return &service.Account{
			ID: id, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
			Credentials: map[string]any{
				"pool_mode": true, "pool_mode_retry_count": 10,
				"upstream_concurrency_race_enabled":        true,
				"upstream_concurrency_race_max_elapsed_ms": maxElapsed,
			},
		}
	}
	a, b := newAccount(501, 500), newAccount(502, 30000)
	counts := map[int64]int{}
	starts := map[int64]time.Time{}

	first, ok := planSameAccountRetry(a, counts, starts, 0)
	require.True(t, ok)
	deadline := starts[sharedRaceRetryDeadlineKey]
	require.False(t, deadline.IsZero())

	second, ok := planSameAccountRetry(b, counts, starts, 0)
	require.True(t, ok)
	require.Equal(t, deadline, starts[sharedRaceRetryDeadlineKey], "switching accounts must not extend the request budget")
	require.Equal(t, 500*time.Millisecond, first.MaxElapsed)
	require.Equal(t, 30*time.Second, second.MaxElapsed, "account setting is retained for diagnostics only")
	require.Equal(t, 1, counts[a.ID])
	require.Equal(t, 1, counts[b.ID])

	starts[sharedRaceRetryDeadlineKey] = time.Now().Add(-time.Millisecond)
	_, ok = planSameAccountRetry(b, counts, starts, 0)
	require.False(t, ok)
	require.Equal(t, 1, counts[b.ID], "an exhausted request budget must prevent new same-account attempts")
}

func TestPlanSameAccountRetryUsesSharedBudgetForNonRaceSwitchedAccount(t *testing.T) {
	raceAccount := &service.Account{
		ID: 511, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode": true, "pool_mode_retry_count": 10,
			"upstream_concurrency_race_enabled":        true,
			"upstream_concurrency_race_max_elapsed_ms": 500,
		},
	}
	normalAccount := &service.Account{
		ID: 512, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode": true, "pool_mode_retry_count": 10,
		},
	}
	counts := map[int64]int{}
	starts := map[int64]time.Time{}
	_, ok := planSameAccountRetry(raceAccount, counts, starts, 0, &service.UpstreamFailoverError{
		StatusCode:             http.StatusServiceUnavailable,
		RetryableOnSameAccount: true,
	})
	require.True(t, ok)

	plan, ok := planSameAccountRetry(normalAccount, counts, starts, 0)
	require.True(t, ok, "a switched account may retry while the shared window remains active")
	require.Equal(t, 1, plan.RetryCount)

	starts[sharedRaceRetryDeadlineKey] = time.Now().Add(-time.Millisecond)
	_, ok = planSameAccountRetry(normalAccount, counts, starts, 0)
	require.False(t, ok, "a non-race account must not bypass an exhausted shared window")
}

func TestMarkSameAccountAttemptStartDoesNotStartRaceBudget(t *testing.T) {
	account := &service.Account{
		ID: 503, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode": true, "upstream_concurrency_race_enabled": true,
		},
	}
	starts := map[int64]time.Time{}
	markSameAccountAttemptStart(starts, account, time.Now())
	require.Empty(t, starts)
}

func TestSharedRaceResponseHeaderContextFollowsActiveBudgetAcrossAccounts(t *testing.T) {
	deadline := time.Now().Add(time.Second)
	starts := map[int64]time.Time{
		sharedRaceRetryStartedKey:  time.Now(),
		sharedRaceRetryDeadlineKey: deadline,
	}

	ctx := sharedRaceResponseHeaderContext(context.Background(), starts)
	got, ok := service.HTTPUpstreamResponseHeaderDeadline(ctx)
	require.True(t, ok)
	require.Equal(t, deadline, got, "a switched account must inherit the request-level race deadline")
}

func TestSharedRaceResponseHeaderContextStopsConstrainingNormalFailover(t *testing.T) {
	starts := map[int64]time.Time{
		sharedRaceRetryStartedKey:  time.Now().Add(-time.Second),
		sharedRaceRetryDeadlineKey: time.Now().Add(-time.Millisecond),
	}

	ctx := sharedRaceResponseHeaderContext(context.Background(), starts)
	_, ok := service.HTTPUpstreamResponseHeaderDeadline(ctx)
	require.False(t, ok)
	require.False(t, starts[sharedRaceRetryExhaustedKey].IsZero())

	futureDeadline := time.Now().Add(time.Second)
	starts[sharedRaceRetryDeadlineKey] = futureDeadline
	ctx = sharedRaceResponseHeaderContext(context.Background(), starts)
	_, ok = service.HTTPUpstreamResponseHeaderDeadline(ctx)
	require.False(t, ok, "normal failover must remain unbounded after the race is exhausted")
}

func TestSeedRetryStateFromMissingEdgeContinuationExhaustsRaceBudget(t *testing.T) {
	ctx := context.WithValue(context.Background(), ctxkey.EdgeRetryCount, int64(2))
	starts := map[int64]time.Time{}
	seedRetryStateFromEdgeContinuation(ctx, map[int64]int{}, starts, map[int64]struct{}{})
	require.WithinDuration(t, time.Now(), starts[sharedRaceRetryDeadlineKey], 2*time.Second)
	require.True(t, starts[sharedRaceRetryDeadlineKey].Before(time.Now()))
}

// ---------------------------------------------------------------------------
// HandleFailoverError — 基本切换流程
// ---------------------------------------------------------------------------

func TestHandleFailoverError_BasicSwitch(t *testing.T) {
	t.Run("非重试错误_非Antigravity_直接切换", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		err := newTestFailoverErr(500, false, false)

		action := fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)

		require.Equal(t, FailoverContinue, action)
		require.Equal(t, 1, fs.SwitchCount)
		require.Contains(t, fs.FailedAccountIDs, int64(100))
		require.Equal(t, err, fs.LastFailoverErr)
		require.False(t, fs.ForceCacheBilling)
		require.Empty(t, mock.calls, "不应调用 TempUnschedule")
	})

	t.Run("非重试错误_Antigravity_第一次切换无延迟", func(t *testing.T) {
		// switchCount 从 0→1 时，sleepFailoverDelay(ctx, 1) 的延时 = (1-1)*1s = 0
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		err := newTestFailoverErr(500, false, false)

		start := time.Now()
		action := fs.HandleFailoverError(context.Background(), mock, 100, service.PlatformAntigravity, err)
		elapsed := time.Since(start)

		require.Equal(t, FailoverContinue, action)
		require.Equal(t, 1, fs.SwitchCount)
		require.Less(t, elapsed, 200*time.Millisecond, "第一次切换延迟应为 0")
	})

	t.Run("非重试错误_Antigravity_第二次切换有1秒延迟", func(t *testing.T) {
		// switchCount 从 1→2 时，sleepFailoverDelay(ctx, 2) 的延时 = (2-1)*1s = 1s
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		fs.SwitchCount = 1 // 模拟已切换一次

		err := newTestFailoverErr(500, false, false)
		start := time.Now()
		action := fs.HandleFailoverError(context.Background(), mock, 200, service.PlatformAntigravity, err)
		elapsed := time.Since(start)

		require.Equal(t, FailoverContinue, action)
		require.Equal(t, 2, fs.SwitchCount)
		require.GreaterOrEqual(t, elapsed, 800*time.Millisecond, "第二次切换延迟应约 1s")
		require.Less(t, elapsed, 3*time.Second)
	})

	t.Run("连续切换直到耗尽", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(2, false)

		// 第一次切换：0→1
		err1 := newTestFailoverErr(500, false, false)
		action := fs.HandleFailoverError(context.Background(), mock, 100, "openai", err1)
		require.Equal(t, FailoverContinue, action)
		require.Equal(t, 1, fs.SwitchCount)

		// 第二次切换：1→2
		err2 := newTestFailoverErr(502, false, false)
		action = fs.HandleFailoverError(context.Background(), mock, 200, "openai", err2)
		require.Equal(t, FailoverContinue, action)
		require.Equal(t, 2, fs.SwitchCount)

		// 第三次已耗尽：SwitchCount(2) >= MaxSwitches(2)
		err3 := newTestFailoverErr(503, false, false)
		action = fs.HandleFailoverError(context.Background(), mock, 300, "openai", err3)
		require.Equal(t, FailoverExhausted, action)
		require.Equal(t, 2, fs.SwitchCount, "耗尽时不应继续递增")

		// 验证失败账号列表
		require.Len(t, fs.FailedAccountIDs, 3)
		require.Contains(t, fs.FailedAccountIDs, int64(100))
		require.Contains(t, fs.FailedAccountIDs, int64(200))
		require.Contains(t, fs.FailedAccountIDs, int64(300))

		// LastFailoverErr 应为最后一次的错误
		require.Equal(t, err3, fs.LastFailoverErr)
	})

	t.Run("MaxSwitches为0时首次即耗尽", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(0, false)
		err := newTestFailoverErr(500, false, false)

		action := fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
		require.Equal(t, FailoverExhausted, action)
		require.Equal(t, 0, fs.SwitchCount)
		require.Contains(t, fs.FailedAccountIDs, int64(100))
	})
}

// ---------------------------------------------------------------------------
// HandleFailoverError — 缓存计费 (ForceCacheBilling)
// ---------------------------------------------------------------------------

func TestHandleFailoverError_CacheBilling(t *testing.T) {
	t.Run("hasBoundSession为true时设置ForceCacheBilling", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, true) // hasBoundSession=true
		err := newTestFailoverErr(500, false, false)

		fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
		require.True(t, fs.ForceCacheBilling)
	})

	t.Run("failoverErr.ForceCacheBilling为true时设置", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		err := newTestFailoverErr(500, false, true) // ForceCacheBilling=true

		fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
		require.True(t, fs.ForceCacheBilling)
	})

	t.Run("两者均为false时不设置", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		err := newTestFailoverErr(500, false, false)

		fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
		require.False(t, fs.ForceCacheBilling)
	})

	t.Run("一旦设置不会被后续错误重置", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)

		// 第一次：ForceCacheBilling=true → 设置
		err1 := newTestFailoverErr(500, false, true)
		fs.HandleFailoverError(context.Background(), mock, 100, "openai", err1)
		require.True(t, fs.ForceCacheBilling)

		// 第二次：ForceCacheBilling=false → 仍然保持 true
		err2 := newTestFailoverErr(502, false, false)
		fs.HandleFailoverError(context.Background(), mock, 200, "openai", err2)
		require.True(t, fs.ForceCacheBilling, "ForceCacheBilling 一旦设置不应被重置")
	})
}

// ---------------------------------------------------------------------------
// HandleFailoverError — 同账号重试 (RetryableOnSameAccount)
// ---------------------------------------------------------------------------

func TestHandleFailoverError_SameAccountRetry(t *testing.T) {
	t.Run("第一次重试返回FailoverContinue", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		err := newTestFailoverErr(400, true, false)

		start := time.Now()
		action := fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
		elapsed := time.Since(start)

		require.Equal(t, FailoverContinue, action)
		require.Equal(t, 1, fs.SameAccountRetryCount[100])
		require.Equal(t, 0, fs.SwitchCount, "同账号重试不应增加切换计数")
		require.NotContains(t, fs.FailedAccountIDs, int64(100), "同账号重试不应加入失败列表")
		require.Empty(t, mock.calls, "同账号重试期间不应调用 TempUnschedule")
		// 验证等待了 sameAccountRetryDelay (500ms)
		require.GreaterOrEqual(t, elapsed, 400*time.Millisecond)
		require.Less(t, elapsed, 2*time.Second)
	})

	t.Run("达到最大重试次数前均返回FailoverContinue", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		err := newTestFailoverErr(400, true, false)

		for i := 1; i <= maxSameAccountRetries; i++ {
			action := fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
			require.Equal(t, FailoverContinue, action)
			require.Equal(t, i, fs.SameAccountRetryCount[100])
		}

		require.Empty(t, mock.calls, "达到最大重试次数前均不应调用 TempUnschedule")
	})

	t.Run("超过最大重试次数后触发TempUnschedule并切换", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		err := newTestFailoverErr(400, true, false)

		for i := 0; i < maxSameAccountRetries; i++ {
			fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
		}
		require.Equal(t, maxSameAccountRetries, fs.SameAccountRetryCount[100])

		// 第 maxSameAccountRetries+1 次：重试耗尽，应切换账号
		action := fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
		require.Equal(t, FailoverContinue, action)
		require.Equal(t, 1, fs.SwitchCount)
		require.Contains(t, fs.FailedAccountIDs, int64(100))

		// 验证 TempUnschedule 被调用
		require.Len(t, mock.calls, 1)
		require.Equal(t, int64(100), mock.calls[0].accountID)
		require.Equal(t, err, mock.calls[0].failoverErr)
	})

	t.Run("不同账号独立跟踪重试次数", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(5, false)
		err := newTestFailoverErr(400, true, false)

		// 账号 100 第一次重试
		action := fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
		require.Equal(t, FailoverContinue, action)
		require.Equal(t, 1, fs.SameAccountRetryCount[100])

		// 账号 200 第一次重试（独立计数）
		action = fs.HandleFailoverError(context.Background(), mock, 200, "openai", err)
		require.Equal(t, FailoverContinue, action)
		require.Equal(t, 1, fs.SameAccountRetryCount[200])
		require.Equal(t, 1, fs.SameAccountRetryCount[100], "账号 100 的计数不应受影响")
	})

	t.Run("重试耗尽后再次遇到同账号_直接切换", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(5, false)
		err := newTestFailoverErr(400, true, false)

		// 耗尽账号 100 的重试
		for i := 0; i < maxSameAccountRetries; i++ {
			fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
		}
		// 第 maxSameAccountRetries+1 次: 重试耗尽 → 切换
		action := fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
		require.Equal(t, FailoverContinue, action)

		// 再次遇到账号 100，计数仍为 maxSameAccountRetries，条件不满足 → 直接切换
		action = fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
		require.Equal(t, FailoverContinue, action)
		require.Len(t, mock.calls, 2, "第二次耗尽也应调用 TempUnschedule")
	})
}

func TestFailoverStateExecutionUnknownIsOpenAIOnly(t *testing.T) {
	failoverErr := &service.UpstreamFailoverError{RetryableOnSameAccount: true, ExecutionUnknown: true}

	openAIState := NewFailoverState(3, false)
	action := openAIState.handleFailoverErrorWithRetryPlan(
		context.Background(), &mockTempUnscheduler{}, 100, service.PlatformOpenAI, 3, 0, 0, false, failoverErr,
	)
	require.Equal(t, FailoverContinue, action)
	require.Zero(t, openAIState.SameAccountRetryCount[100])
	require.Equal(t, 1, openAIState.SwitchCount)

	geminiState := NewFailoverState(3, false)
	action = geminiState.handleFailoverErrorWithRetryPlan(
		context.Background(), &mockTempUnscheduler{}, 200, service.PlatformGemini, 3, 0, 0, false, failoverErr,
	)
	require.Equal(t, FailoverContinue, action)
	require.Equal(t, 1, geminiState.SameAccountRetryCount[200])
	require.Zero(t, geminiState.SwitchCount)
}

// ---------------------------------------------------------------------------
// HandleFailoverError — TempUnschedule 调用验证
// ---------------------------------------------------------------------------

func TestHandleFailoverError_TempUnschedule(t *testing.T) {
	t.Run("非重试错误不调用TempUnschedule", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		err := newTestFailoverErr(500, false, false) // RetryableOnSameAccount=false

		fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
		require.Empty(t, mock.calls)
	})

	t.Run("重试错误耗尽后调用TempUnschedule_传入正确参数", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		err := newTestFailoverErr(502, true, false)

		for i := 0; i < maxSameAccountRetries; i++ {
			fs.HandleFailoverError(context.Background(), mock, 42, "openai", err)
		}
		// 再次触发时才会执行 TempUnschedule + 切换
		fs.HandleFailoverError(context.Background(), mock, 42, "openai", err)

		require.Len(t, mock.calls, 1)
		require.Equal(t, int64(42), mock.calls[0].accountID)
		require.Equal(t, 502, mock.calls[0].failoverErr.StatusCode)
		require.True(t, mock.calls[0].failoverErr.RetryableOnSameAccount)
	})
}

// ---------------------------------------------------------------------------
// HandleFailoverError — Context 取消
// ---------------------------------------------------------------------------

func TestHandleFailoverError_ContextCanceled(t *testing.T) {
	t.Run("同账号重试sleep期间context取消", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		err := newTestFailoverErr(400, true, false)

		ctx, cancel := context.WithCancel(context.Background())
		cancel() // 立即取消

		start := time.Now()
		action := fs.HandleFailoverError(ctx, mock, 100, "openai", err)
		elapsed := time.Since(start)

		require.Equal(t, FailoverCanceled, action)
		require.Less(t, elapsed, 100*time.Millisecond, "应立即返回")
		// 调用前已取消，不应污染任何重试或切换状态。
		require.Zero(t, fs.SameAccountRetryCount[100])
		require.Zero(t, fs.SwitchCount)
		require.Empty(t, fs.FailedAccountIDs)
		require.Nil(t, fs.LastFailoverErr)
	})

	t.Run("Antigravity延迟期间context取消", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		fs.SwitchCount = 1 // 下一次 switchCount=2 → delay = 1s
		err := newTestFailoverErr(500, false, false)

		ctx, cancel := context.WithCancel(context.Background())
		cancel() // 立即取消

		start := time.Now()
		action := fs.HandleFailoverError(ctx, mock, 100, service.PlatformAntigravity, err)
		elapsed := time.Since(start)

		require.Equal(t, FailoverCanceled, action)
		require.Less(t, elapsed, 100*time.Millisecond, "应立即返回而非等待 1s")
	})
}

// ---------------------------------------------------------------------------
// HandleFailoverError — FailedAccountIDs 跟踪
// ---------------------------------------------------------------------------

func TestHandleFailoverError_FailedAccountIDs(t *testing.T) {
	t.Run("切换时添加到失败列表", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)

		fs.HandleFailoverError(context.Background(), mock, 100, "openai", newTestFailoverErr(500, false, false))
		require.Contains(t, fs.FailedAccountIDs, int64(100))

		fs.HandleFailoverError(context.Background(), mock, 200, "openai", newTestFailoverErr(502, false, false))
		require.Contains(t, fs.FailedAccountIDs, int64(200))
		require.Len(t, fs.FailedAccountIDs, 2)
	})

	t.Run("耗尽时也添加到失败列表", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(0, false)

		action := fs.HandleFailoverError(context.Background(), mock, 100, "openai", newTestFailoverErr(500, false, false))
		require.Equal(t, FailoverExhausted, action)
		require.Contains(t, fs.FailedAccountIDs, int64(100))
	})

	t.Run("同账号重试期间不添加到失败列表", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)

		action := fs.HandleFailoverError(context.Background(), mock, 100, "openai", newTestFailoverErr(400, true, false))
		require.Equal(t, FailoverContinue, action)
		require.NotContains(t, fs.FailedAccountIDs, int64(100))
	})

	t.Run("同一账号多次切换不重复添加", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(5, false)

		fs.HandleFailoverError(context.Background(), mock, 100, "openai", newTestFailoverErr(500, false, false))
		fs.HandleFailoverError(context.Background(), mock, 100, "openai", newTestFailoverErr(500, false, false))
		require.Len(t, fs.FailedAccountIDs, 1, "map 天然去重")
	})
}

// ---------------------------------------------------------------------------
// HandleFailoverError — LastFailoverErr 更新
// ---------------------------------------------------------------------------

func TestHandleFailoverError_LastFailoverErr(t *testing.T) {
	t.Run("每次调用都更新LastFailoverErr", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)

		err1 := newTestFailoverErr(500, false, false)
		fs.HandleFailoverError(context.Background(), mock, 100, "openai", err1)
		require.Equal(t, err1, fs.LastFailoverErr)

		err2 := newTestFailoverErr(502, false, false)
		fs.HandleFailoverError(context.Background(), mock, 200, "openai", err2)
		require.Equal(t, err2, fs.LastFailoverErr)
	})

	t.Run("同账号重试时也更新LastFailoverErr", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)

		err := newTestFailoverErr(400, true, false)
		fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
		require.Equal(t, err, fs.LastFailoverErr)
	})
}

// ---------------------------------------------------------------------------
// HandleFailoverError — 综合集成场景
// ---------------------------------------------------------------------------

func TestHandleFailoverError_IntegrationScenario(t *testing.T) {
	t.Run("模拟完整failover流程_多账号混合重试与切换", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, true) // hasBoundSession=true

		// 1. 账号 100 遇到可重试错误，同账号重试 maxSameAccountRetries 次
		retryErr := newTestFailoverErr(400, true, false)
		for i := 0; i < maxSameAccountRetries; i++ {
			action := fs.HandleFailoverError(context.Background(), mock, 100, "openai", retryErr)
			require.Equal(t, FailoverContinue, action)
			require.False(t, fs.ForceCacheBilling, "同账号重试期间不应仅因绑定会话强制缓存计费")
		}

		// 2. 账号 100 超过重试上限 → TempUnschedule + 切换
		action := fs.HandleFailoverError(context.Background(), mock, 100, "openai", retryErr)
		require.Equal(t, FailoverContinue, action)
		require.Equal(t, 1, fs.SwitchCount)
		require.True(t, fs.ForceCacheBilling, "实际切换账号时应设置 ForceCacheBilling")
		require.Len(t, mock.calls, 1)

		// 3. 账号 200 遇到不可重试错误 → 直接切换
		switchErr := newTestFailoverErr(500, false, false)
		action = fs.HandleFailoverError(context.Background(), mock, 200, "openai", switchErr)
		require.Equal(t, FailoverContinue, action)
		require.Equal(t, 2, fs.SwitchCount)

		// 4. 账号 300 遇到不可重试错误 → 再切换
		action = fs.HandleFailoverError(context.Background(), mock, 300, "openai", switchErr)
		require.Equal(t, FailoverContinue, action)
		require.Equal(t, 3, fs.SwitchCount)

		// 5. 账号 400 → 已耗尽 (SwitchCount=3 >= MaxSwitches=3)
		action = fs.HandleFailoverError(context.Background(), mock, 400, "openai", switchErr)
		require.Equal(t, FailoverExhausted, action)

		// 最终状态验证
		require.Equal(t, 3, fs.SwitchCount, "耗尽时不再递增")
		require.Len(t, fs.FailedAccountIDs, 4, "4个不同账号都在失败列表中")
		require.True(t, fs.ForceCacheBilling)
		require.Len(t, mock.calls, 1, "只有账号 100 触发了 TempUnschedule")
	})

	t.Run("模拟Antigravity平台完整流程", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(2, false)

		err := newTestFailoverErr(500, false, false)

		// 第一次切换：delay = 0s
		start := time.Now()
		action := fs.HandleFailoverError(context.Background(), mock, 100, service.PlatformAntigravity, err)
		elapsed := time.Since(start)
		require.Equal(t, FailoverContinue, action)
		require.Less(t, elapsed, 200*time.Millisecond, "第一次切换延迟为 0")

		// 第二次切换：delay = 1s
		start = time.Now()
		action = fs.HandleFailoverError(context.Background(), mock, 200, service.PlatformAntigravity, err)
		elapsed = time.Since(start)
		require.Equal(t, FailoverContinue, action)
		require.GreaterOrEqual(t, elapsed, 800*time.Millisecond, "第二次切换延迟约 1s")

		// 第三次：耗尽（无延迟，因为在检查延迟之前就返回了）
		start = time.Now()
		action = fs.HandleFailoverError(context.Background(), mock, 300, service.PlatformAntigravity, err)
		elapsed = time.Since(start)
		require.Equal(t, FailoverExhausted, action)
		require.Less(t, elapsed, 200*time.Millisecond, "耗尽时不应有延迟")
	})

	t.Run("ForceCacheBilling通过错误标志设置", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false) // hasBoundSession=false

		// 第一次：ForceCacheBilling=false
		err1 := newTestFailoverErr(500, false, false)
		fs.HandleFailoverError(context.Background(), mock, 100, "openai", err1)
		require.False(t, fs.ForceCacheBilling)

		// 第二次：ForceCacheBilling=true（Antigravity 粘性会话切换）
		err2 := newTestFailoverErr(500, false, true)
		fs.HandleFailoverError(context.Background(), mock, 200, "openai", err2)
		require.True(t, fs.ForceCacheBilling, "错误标志应触发 ForceCacheBilling")

		// 第三次：ForceCacheBilling=false，但状态仍保持 true
		err3 := newTestFailoverErr(500, false, false)
		fs.HandleFailoverError(context.Background(), mock, 300, "openai", err3)
		require.True(t, fs.ForceCacheBilling, "不应重置")
	})
}

// ---------------------------------------------------------------------------
// HandleFailoverError — 边界条件
// ---------------------------------------------------------------------------

func TestHandleFailoverError_EdgeCases(t *testing.T) {
	t.Run("StatusCode为0的错误也能正常处理", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		err := newTestFailoverErr(0, false, false)

		action := fs.HandleFailoverError(context.Background(), mock, 100, "openai", err)
		require.Equal(t, FailoverContinue, action)
	})

	t.Run("AccountID为0也能正常跟踪", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		err := newTestFailoverErr(500, true, false)

		action := fs.HandleFailoverError(context.Background(), mock, 0, "openai", err)
		require.Equal(t, FailoverContinue, action)
		require.Equal(t, 1, fs.SameAccountRetryCount[0])
	})

	t.Run("负AccountID也能正常跟踪", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		err := newTestFailoverErr(500, true, false)

		action := fs.HandleFailoverError(context.Background(), mock, -1, "openai", err)
		require.Equal(t, FailoverContinue, action)
		require.Equal(t, 1, fs.SameAccountRetryCount[-1])
	})

	t.Run("空平台名称不触发Antigravity延迟", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		fs.SwitchCount = 1
		err := newTestFailoverErr(500, false, false)

		start := time.Now()
		action := fs.HandleFailoverError(context.Background(), mock, 100, "", err)
		elapsed := time.Since(start)

		require.Equal(t, FailoverContinue, action)
		require.Less(t, elapsed, 200*time.Millisecond, "空平台不应触发 Antigravity 延迟")
	})
}

// ---------------------------------------------------------------------------
// HandleSelectionExhausted 测试
// ---------------------------------------------------------------------------

func TestHandleSelectionExhausted(t *testing.T) {
	t.Run("无LastFailoverErr时返回Exhausted", func(t *testing.T) {
		fs := NewFailoverState(3, false)
		// LastFailoverErr 为 nil

		action := fs.HandleSelectionExhausted(context.Background())
		require.Equal(t, FailoverExhausted, action)
	})

	t.Run("非503错误返回Exhausted", func(t *testing.T) {
		fs := NewFailoverState(3, false)
		fs.LastFailoverErr = newTestFailoverErr(500, false, false)

		action := fs.HandleSelectionExhausted(context.Background())
		require.Equal(t, FailoverExhausted, action)
	})

	t.Run("503且未耗尽_等待后返回Continue并清除失败列表", func(t *testing.T) {
		fs := NewFailoverState(3, false)
		fs.LastFailoverErr = newTestFailoverErr(503, false, false)
		fs.FailedAccountIDs[100] = struct{}{}
		fs.SwitchCount = 1

		start := time.Now()
		action := fs.HandleSelectionExhausted(context.Background())
		elapsed := time.Since(start)

		require.Equal(t, FailoverContinue, action)
		require.Empty(t, fs.FailedAccountIDs, "应清除失败账号列表")
		require.GreaterOrEqual(t, elapsed, 1500*time.Millisecond, "应等待约 2s")
		require.Less(t, elapsed, 5*time.Second)
	})

	t.Run("503但SwitchCount已超过MaxSwitches_返回Exhausted", func(t *testing.T) {
		fs := NewFailoverState(2, false)
		fs.LastFailoverErr = newTestFailoverErr(503, false, false)
		fs.SwitchCount = 3 // > MaxSwitches(2)

		start := time.Now()
		action := fs.HandleSelectionExhausted(context.Background())
		elapsed := time.Since(start)

		require.Equal(t, FailoverExhausted, action)
		require.Less(t, elapsed, 100*time.Millisecond, "不应等待")
	})

	t.Run("503但context已取消_返回Canceled", func(t *testing.T) {
		fs := NewFailoverState(3, false)
		fs.LastFailoverErr = newTestFailoverErr(503, false, false)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		start := time.Now()
		action := fs.HandleSelectionExhausted(ctx)
		elapsed := time.Since(start)

		require.Equal(t, FailoverCanceled, action)
		require.Less(t, elapsed, 100*time.Millisecond, "应立即返回")
	})

	t.Run("503且SwitchCount等于MaxSwitches_仍可重试", func(t *testing.T) {
		fs := NewFailoverState(2, false)
		fs.LastFailoverErr = newTestFailoverErr(503, false, false)
		fs.SwitchCount = 2 // == MaxSwitches，条件是 <=，仍可重试

		action := fs.HandleSelectionExhausted(context.Background())
		require.Equal(t, FailoverContinue, action)
	})
}

func TestUpgradeForceCacheBillingOnReturn(t *testing.T) {
	for _, bound := range []bool{true, false} {
		fs := NewFailoverState(3, bound)
		fs.SetBoundAccountID(7)
		if fs.ForceCacheBillingFor(8) {
			t.Fatal("unexpected force before failover")
		}
		fs.ForceCacheBilling = true
		if !fs.ForceCacheBillingFor(8) || fs.ForceCacheBillingFor(7) == bound || !fs.ForceCacheBillingFor(9) {
			t.Fatal("billing depends on final serving account")
		}
	}
}
