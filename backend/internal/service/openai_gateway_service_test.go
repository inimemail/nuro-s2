package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/cespare/xxhash/v2"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// 编译期接口断言
var _ AccountRepository = (*stubOpenAIAccountRepo)(nil)
var _ GatewayCache = (*stubGatewayCache)(nil)

func TestOpenAIWaitFallbackStrategyKeepsStrictPriorityAndOptInHealthFirst(t *testing.T) {
	groupID := int64(8801)
	primary := &Account{ID: 88011, Platform: PlatformOpenAI, Priority: 1}
	healthySecondary := &Account{ID: 88012, Platform: PlatformOpenAI, Priority: 5}
	stats := newOpenAIAccountRuntimeStats()
	for i := 0; i < 5; i++ {
		slow := 5000
		stats.reportForRoute(primary.ID, false, &slow, "gpt-5.1", OpenAIUpstreamTransportHTTPSSE)
		fast := 100
		stats.reportForRoute(healthySecondary.ID, true, &fast, "gpt-5.1", OpenAIUpstreamTransportHTTPSSE)
	}
	service := &OpenAIGatewayService{
		cfg:                &config.Config{},
		openaiAccountStats: stats,
	}
	candidates := []*Account{primary, healthySecondary}

	strict := service.orderOpenAIWaitCandidatesForStrategy(candidates, "gpt-5.1", false, config.GatewaySchedulingConfig{}, false, &groupID, 0)
	require.Equal(t, primary.ID, strict[0].ID, "strict_priority must remain priority-first")

	healthFirst := service.orderOpenAIWaitCandidatesForStrategy(candidates, "gpt-5.1", false, config.GatewaySchedulingConfig{}, true, &groupID, 0)
	require.Equal(t, healthySecondary.ID, healthFirst[0].ID, "health_first may cross priority for a materially healthier account")
}

func TestOpenAIHealthOrderingFiltersSingleSoftCoolingCandidate(t *testing.T) {
	service := &OpenAIGatewayService{cfg: &config.Config{}}
	cooling := &Account{
		ID: 88013, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true, Concurrency: 1,
		Credentials: map[string]any{"pool_mode": true},
	}
	service.openaiPoolSoftCooldownUntil.Store(cooling.ID, time.Now().Add(time.Minute))

	ordered := service.orderOpenAIAvailableCandidatesForStrategy(
		[]accountWithLoad{{account: cooling, loadInfo: &AccountLoadInfo{AccountID: cooling.ID}}},
		"gpt-5.1", config.GatewaySchedulingConfig{}, true, AccountSchedulingStrategyHealthFirst, nil, 0,
	)
	require.Empty(t, ordered)
	require.True(t, service.isOpenAIPoolAccountSoftCooling(cooling))

	waitOrdered := service.orderOpenAIWaitCandidatesForStrategyWithStrategy(
		context.Background(), []*Account{cooling}, "gpt-5.1", false, config.GatewaySchedulingConfig{}, true,
		AccountSchedulingStrategyHealthFirst, nil, 0,
	)
	require.Empty(t, waitOrdered)
}

func TestOpenAILegacyLoadStrategyPropagatesHealthCostBalanced(t *testing.T) {
	groupID := int64(8802)
	stats := newOpenAIAccountRuntimeStats()
	for i := 0; i < 5; i++ {
		fast := 100
		acceptable := 220
		stats.reportForRoute(88021, true, &fast, "gpt-5.1", OpenAIUpstreamTransportHTTPSSE)
		stats.reportForRoute(88022, true, &acceptable, "gpt-5.1", OpenAIUpstreamTransportHTTPSSE)
	}
	now := time.Now()
	primary := withProbeMultiplier(makeHealthTestAccount(88021, 1, 0, true), 1.5, now.Add(time.Hour))
	cheaper := withProbeMultiplier(makeHealthTestAccount(88022, 5, 0, true), 0.5, now.Add(time.Hour))
	service := &OpenAIGatewayService{cfg: &config.Config{}, openaiAccountStats: stats}
	available := []accountWithLoad{primary, cheaper}

	balanced := service.orderOpenAIAvailableCandidatesForStrategy(available, "gpt-5.1", config.GatewaySchedulingConfig{}, true, AccountSchedulingStrategyHealthCostBalanced, &groupID, 0)
	require.Len(t, balanced, 2)
	require.Equal(t, int64(88022), balanced[0].account.ID)
}

func TestOpenAILegacyAndWaitAdaptivePathsUseHistoryWithoutAffectingStrict(t *testing.T) {
	groupID := int64(8803)
	now := time.Now()
	localRate := 1.0
	cheap := withOpenAIUpstreamProbeMultiplier(&Account{ID: 88031, Platform: PlatformOpenAI, Priority: 5, RateMultiplier: &localRate}, 0.5, now.Add(time.Hour))
	expensive := withOpenAIUpstreamProbeMultiplier(&Account{ID: 88032, Platform: PlatformOpenAI, Priority: 1, RateMultiplier: &localRate}, 1.5, now.Add(time.Hour))
	repo := &accountTTFTHistoryRepoStub{summaries: map[int64]AccountTTFTHistory{
		cheap.ID:     {AccountID: cheap.ID, SampleCount: 20, P50Ms: 500, P90Ms: 800},
		expensive.ID: {AccountID: expensive.ID, SampleCount: 20, P50Ms: 100, P90Ms: 180},
	}}
	service := &OpenAIGatewayService{
		cfg:                &config.Config{},
		openaiAccountStats: newOpenAIAccountRuntimeStats(),
		accountTTFTHistory: newAccountTTFTHistoryCache(repo),
	}
	candidates := []*Account{expensive, cheap}

	adaptive := service.orderOpenAIWaitCandidatesForStrategyWithStrategy(
		context.Background(), candidates, "gpt-5.1", false, config.GatewaySchedulingConfig{}, true,
		AccountSchedulingStrategyHealthCostBalanced, &groupID, 0,
	)
	require.Equal(t, cheap.ID, adaptive[0].ID)
	require.Equal(t, 1, repo.calls)

	strict := service.orderOpenAIWaitCandidatesForStrategy(candidates, "gpt-5.1", false, config.GatewaySchedulingConfig{}, false, &groupID, 0)
	require.Equal(t, expensive.ID, strict[0].ID)
	require.Equal(t, 1, repo.calls, "strict priority must neither load nor reuse persisted TTFT")
}

func TestOpenAINoBatchAdaptiveWaitsForLowestUpstreamCostUntilItsQueueIsFull(t *testing.T) {
	groupID := int64(8804)
	now := time.Now()
	localRate := 1.0
	cheap := withOpenAIUpstreamProbeMultiplier(&Account{
		ID: 88041, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive,
		Schedulable: true, Concurrency: 1, Priority: 5, GroupIDs: []int64{groupID}, RateMultiplier: &localRate,
	}, 0.07, now.Add(time.Hour))
	expensive := withOpenAIUpstreamProbeMultiplier(&Account{
		ID: 88042, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive,
		Schedulable: true, Concurrency: 1, Priority: 1, GroupIDs: []int64{groupID}, RateMultiplier: &localRate,
	}, 0.2, now.Add(time.Hour))
	ctx := context.WithValue(context.Background(), ctxkey.Group, &Group{
		ID: groupID, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true,
		AccountSchedulingStrategy: AccountSchedulingStrategyHealthCostBalanced,
	})

	selectAccount := func(cheapWaiting int) *AccountSelectionResult {
		t.Helper()
		cfg := &config.Config{}
		cfg.Gateway.Scheduling.LoadBatchEnabled = false
		cfg.Gateway.Scheduling.FallbackWaitTimeout = 250 * time.Millisecond
		cfg.Gateway.Scheduling.FallbackMaxWaiting = 2
		svc := &OpenAIGatewayService{
			accountRepo: stubOpenAIAccountRepo{accounts: []Account{*expensive, *cheap}},
			cfg:         cfg,
			concurrencyService: NewConcurrencyService(stubConcurrencyCache{
				acquireResults: map[int64]bool{cheap.ID: false, expensive.ID: true},
				waitCounts:     map[int64]int{cheap.ID: cheapWaiting, expensive.ID: 0},
			}),
		}
		selection, err := svc.SelectAccountWithLoadAwareness(ctx, &groupID, "", "gpt-5.1", nil)
		require.NoError(t, err)
		require.NotNil(t, selection)
		return selection
	}

	t.Run("waits on cheap tier while queue has capacity", func(t *testing.T) {
		selection := selectAccount(1)
		require.False(t, selection.Acquired)
		require.NotNil(t, selection.WaitPlan)
		require.Equal(t, cheap.ID, selection.Account.ID)
	})

	t.Run("acquires expensive tier only after cheap queue is full", func(t *testing.T) {
		selection := selectAccount(2)
		require.True(t, selection.Acquired)
		require.Nil(t, selection.WaitPlan)
		require.Equal(t, expensive.ID, selection.Account.ID)
	})
}

func TestOpenAILegacyBatchAdaptiveWaitsForLowestUpstreamCostUntilItsQueueIsFull(t *testing.T) {
	groupID := int64(8805)
	now := time.Now()
	localRate := 1.0
	cheap := withOpenAIUpstreamProbeMultiplier(&Account{
		ID: 88051, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive,
		Schedulable: true, Concurrency: 1, Priority: 5, GroupIDs: []int64{groupID}, RateMultiplier: &localRate,
	}, 0.07, now.Add(time.Hour))
	expensive := withOpenAIUpstreamProbeMultiplier(&Account{
		ID: 88052, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive,
		Schedulable: true, Concurrency: 1, Priority: 1, GroupIDs: []int64{groupID}, RateMultiplier: &localRate,
	}, 0.2, now.Add(time.Hour))
	ctx := context.WithValue(context.Background(), ctxkey.Group, &Group{
		ID: groupID, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true,
		AccountSchedulingStrategy: AccountSchedulingStrategyHealthCostBalanced,
	})

	selectAccount := func(cheapWaiting int) *AccountSelectionResult {
		t.Helper()
		cfg := &config.Config{}
		cfg.Gateway.Scheduling.LoadBatchEnabled = true
		cfg.Gateway.Scheduling.FallbackWaitTimeout = 250 * time.Millisecond
		cfg.Gateway.Scheduling.FallbackMaxWaiting = 2
		svc := &OpenAIGatewayService{
			accountRepo: stubOpenAIAccountRepo{accounts: []Account{*expensive, *cheap}},
			cfg:         cfg,
			concurrencyService: NewConcurrencyService(stubConcurrencyCache{
				loadMap: map[int64]*AccountLoadInfo{
					cheap.ID:     {AccountID: cheap.ID, LoadRate: 100},
					expensive.ID: {AccountID: expensive.ID, LoadRate: 0},
				},
				acquireResults: map[int64]bool{cheap.ID: false, expensive.ID: true},
				waitCounts:     map[int64]int{cheap.ID: cheapWaiting, expensive.ID: 0},
			}),
		}
		selection, err := svc.SelectAccountWithLoadAwareness(ctx, &groupID, "", "gpt-5.1", nil)
		require.NoError(t, err)
		require.NotNil(t, selection)
		return selection
	}

	t.Run("waits on cheap tier while queue has capacity", func(t *testing.T) {
		selection := selectAccount(1)
		require.False(t, selection.Acquired)
		require.NotNil(t, selection.WaitPlan)
		require.Equal(t, cheap.ID, selection.Account.ID)
	})

	t.Run("acquires expensive tier only after cheap queue is full", func(t *testing.T) {
		selection := selectAccount(2)
		require.True(t, selection.Acquired)
		require.Nil(t, selection.WaitPlan)
		require.Equal(t, expensive.ID, selection.Account.ID)
	})
}

type stubOpenAIAccountRepo struct {
	AccountRepository
	accounts []Account
}

type snapshotUpdateAccountRepo struct {
	stubOpenAIAccountRepo
	updateExtraCalls chan map[string]any
}

type recheckCountingOpenAIAccountRepo struct {
	stubOpenAIAccountRepo
	getByIDCalls int
}

func (r *recheckCountingOpenAIAccountRepo) GetByID(ctx context.Context, id int64) (*Account, error) {
	r.getByIDCalls++
	return r.stubOpenAIAccountRepo.GetByID(ctx, id)
}

func (r *snapshotUpdateAccountRepo) UpdateExtra(ctx context.Context, id int64, updates map[string]any) error {
	if r.updateExtraCalls != nil {
		copied := make(map[string]any, len(updates))
		for k, v := range updates {
			copied[k] = v
		}
		r.updateExtraCalls <- copied
	}
	return nil
}

func (r stubOpenAIAccountRepo) GetByID(ctx context.Context, id int64) (*Account, error) {
	for i := range r.accounts {
		if r.accounts[i].ID == id {
			return &r.accounts[i], nil
		}
	}
	return nil, errors.New("account not found")
}

func (r stubOpenAIAccountRepo) ListSchedulableByGroupIDAndPlatform(ctx context.Context, groupID int64, platform string) ([]Account, error) {
	var result []Account
	for _, acc := range r.accounts {
		if acc.Platform == platform {
			result = append(result, acc)
		}
	}
	return result, nil
}

func (r stubOpenAIAccountRepo) ListSchedulableByPlatform(ctx context.Context, platform string) ([]Account, error) {
	var result []Account
	for _, acc := range r.accounts {
		if acc.Platform == platform {
			result = append(result, acc)
		}
	}
	return result, nil
}

func (r stubOpenAIAccountRepo) ListSchedulableUngroupedByPlatform(ctx context.Context, platform string) ([]Account, error) {
	return r.ListSchedulableByPlatform(ctx, platform)
}

func TestRecheckSelectedOpenAIAccountPrefersSchedulerSnapshot(t *testing.T) {
	cached := &Account{
		ID:          91001,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 8,
		Priority:    1,
	}
	repo := &recheckCountingOpenAIAccountRepo{
		stubOpenAIAccountRepo: stubOpenAIAccountRepo{accounts: []Account{{
			ID:          cached.ID,
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Status:      StatusActive,
			Schedulable: true,
			Concurrency: 1,
			Priority:    9,
		}}},
	}
	svc := &OpenAIGatewayService{
		accountRepo: repo,
		schedulerSnapshot: NewSchedulerSnapshotService(&openAISnapshotCacheStub{
			accountsByID: map[int64]*Account{cached.ID: cached},
		}, nil, repo, nil, nil, nil),
	}

	got := svc.recheckSelectedOpenAIAccountFromDB(context.Background(), &Account{ID: cached.ID}, "", false, "", "")

	require.NotNil(t, got)
	require.Equal(t, cached.Concurrency, got.Concurrency)
	require.Zero(t, repo.getByIDCalls)
}

func TestRecheckSelectedOpenAIAccountFallsBackToDBWhenSnapshotMisses(t *testing.T) {
	dbAccount := Account{
		ID:          91002,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 3,
		Priority:    1,
	}
	repo := &recheckCountingOpenAIAccountRepo{
		stubOpenAIAccountRepo: stubOpenAIAccountRepo{accounts: []Account{dbAccount}},
	}
	svc := &OpenAIGatewayService{
		accountRepo: repo,
		schedulerSnapshot: NewSchedulerSnapshotService(&openAISnapshotCacheStub{
			accountsByID: map[int64]*Account{},
		}, nil, repo, nil, nil, nil),
	}

	got := svc.recheckSelectedOpenAIAccountFromDB(context.Background(), &Account{ID: dbAccount.ID}, "", false, "", "")

	require.NotNil(t, got)
	require.Equal(t, dbAccount.Concurrency, got.Concurrency)
	require.Equal(t, 1, repo.getByIDCalls)
}

func TestRecheckSelectedOpenAIAccountForGroupRejectsLatestBindingGuard(t *testing.T) {
	groupID := int64(10)
	limit := 1.0
	observed := 1.1
	account := Account{
		ID:                          91003,
		Platform:                    PlatformOpenAI,
		Type:                        AccountTypeAPIKey,
		Status:                      StatusActive,
		Schedulable:                 true,
		UpstreamBillingGuardEnabled: true,
		Extra:                       map[string]any{UpstreamBillingProbeEnabledExtraKey: true},
		AccountGroups: []AccountGroup{{
			GroupID:                           groupID,
			UpstreamBillingGuardMaxMultiplier: &limit,
		}},
		UpstreamBillingGuardObservedMultiplier: &observed,
	}
	svc := &OpenAIGatewayService{accountRepo: stubOpenAIAccountRepo{accounts: []Account{account}}}

	got := svc.recheckSelectedOpenAIAccountForGroup(context.Background(), &account, &groupID, "", false, "", "")

	require.Nil(t, got)
}

type stubConcurrencyCache struct {
	ConcurrencyCache
	loadBatchErr    error
	loadMap         map[int64]*AccountLoadInfo
	acquireResults  map[int64]bool
	waitCounts      map[int64]int
	skipDefaultLoad bool
}

type cancelReadCloser struct{}

func (c cancelReadCloser) Read(p []byte) (int, error) { return 0, context.Canceled }
func (c cancelReadCloser) Close() error               { return nil }

type errReadCloser struct {
	err error
}

func (r errReadCloser) Read([]byte) (int, error) { return 0, r.err }
func (r errReadCloser) Close() error             { return nil }

type failingGinWriter struct {
	gin.ResponseWriter
	failAfter int
	writes    int
}

func (w *failingGinWriter) Write(p []byte) (int, error) {
	if w.writes >= w.failAfter {
		return 0, errors.New("write failed")
	}
	w.writes++
	return w.ResponseWriter.Write(p)
}

func (c stubConcurrencyCache) AcquireAccountSlot(ctx context.Context, accountID int64, maxConcurrency int, requestID string) (bool, error) {
	if c.acquireResults != nil {
		if result, ok := c.acquireResults[accountID]; ok {
			return result, nil
		}
	}
	return true, nil
}

func (c stubConcurrencyCache) ReleaseAccountSlot(ctx context.Context, accountID int64, requestID string) error {
	return nil
}

func (c stubConcurrencyCache) GetAccountsLoadBatch(ctx context.Context, accounts []AccountWithConcurrency) (map[int64]*AccountLoadInfo, error) {
	if c.loadBatchErr != nil {
		return nil, c.loadBatchErr
	}
	out := make(map[int64]*AccountLoadInfo, len(accounts))
	if c.skipDefaultLoad && c.loadMap != nil {
		for _, acc := range accounts {
			if load, ok := c.loadMap[acc.ID]; ok {
				out[acc.ID] = load
			}
		}
		return out, nil
	}
	for _, acc := range accounts {
		if c.loadMap != nil {
			if load, ok := c.loadMap[acc.ID]; ok {
				out[acc.ID] = load
				continue
			}
		}
		out[acc.ID] = &AccountLoadInfo{AccountID: acc.ID, LoadRate: 0}
	}
	return out, nil
}

func TestOpenAIGatewayService_GenerateSessionHash_Priority(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/openai/v1/responses", nil)

	svc := &OpenAIGatewayService{}

	bodyWithKey := []byte(`{"prompt_cache_key":"ses_aaa"}`)

	// 1) session_id header wins
	c.Request.Header.Set("session_id", "sess-123")
	c.Request.Header.Set("conversation_id", "conv-456")
	h1 := svc.GenerateSessionHash(c, bodyWithKey)
	if h1 == "" {
		t.Fatalf("expected non-empty hash")
	}

	// 2) conversation_id used when session_id absent
	c.Request.Header.Del("session_id")
	h2 := svc.GenerateSessionHash(c, bodyWithKey)
	if h2 == "" {
		t.Fatalf("expected non-empty hash")
	}
	if h1 == h2 {
		t.Fatalf("expected different hashes for different keys")
	}

	// 3) prompt_cache_key used when both headers absent
	c.Request.Header.Del("conversation_id")
	h3 := svc.GenerateSessionHash(c, bodyWithKey)
	if h3 == "" {
		t.Fatalf("expected non-empty hash")
	}
	if h2 == h3 {
		t.Fatalf("expected different hashes for different keys")
	}

	// 4) empty when no signals
	h4 := svc.GenerateSessionHash(c, []byte(`{}`))
	if h4 != "" {
		t.Fatalf("expected empty hash when no signals")
	}
}

func TestOpenAIGatewayService_GenerateSessionHash_UsesXXHash64(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/openai/v1/responses", nil)

	c.Request.Header.Set("session_id", "sess-fixed-value")
	svc := &OpenAIGatewayService{}

	got := svc.GenerateSessionHash(c, nil)
	want := fmt.Sprintf("%016x", xxhash.Sum64String("sess-fixed-value"))
	require.Equal(t, want, got)
}

func TestOpenAIGatewayService_GenerateSessionHash_AttachesLegacyHashToContext(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/openai/v1/responses", nil)

	c.Request.Header.Set("session_id", "sess-legacy-check")
	svc := &OpenAIGatewayService{}

	sessionHash := svc.GenerateSessionHash(c, nil)
	require.NotEmpty(t, sessionHash)
	require.NotNil(t, c.Request)
	require.NotNil(t, c.Request.Context())
	require.NotEmpty(t, openAILegacySessionHashFromContext(c.Request.Context()))
}

func TestOpenAIGatewayService_GenerateExplicitSessionHash_SkipsContentFallback(t *testing.T) {
	setGinTestMode()
	svc := &OpenAIGatewayService{}
	body := []byte(`{"model":"gpt-image-2","prompt":"draw a cat"}`)

	t.Run("stateless image body stays unstuck", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)

		require.Empty(t, svc.GenerateExplicitSessionHash(c, body))
		require.Empty(t, openAILegacySessionHashFromContext(c.Request.Context()))
	})

	t.Run("prompt_cache_key is explicit", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)

		got := svc.GenerateExplicitSessionHash(c, []byte(`{"model":"gpt-image-2","prompt_cache_key":"image-session"}`))
		require.Equal(t, fmt.Sprintf("%016x", xxhash.Sum64String("image-session")), got)
		require.NotEmpty(t, openAILegacySessionHashFromContext(c.Request.Context()))
	})

	t.Run("header overrides body", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
		c.Request.Header.Set("session_id", "header-session")

		got := svc.GenerateExplicitSessionHash(c, []byte(`{"prompt_cache_key":"body-session"}`))
		require.Equal(t, fmt.Sprintf("%016x", xxhash.Sum64String("header-session")), got)
	})
}

func TestOpenAIGatewayService_GenerateSessionHashWithFallback(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/openai/v1/responses", nil)

	svc := &OpenAIGatewayService{}
	seed := "openai_ws_ingress:9:100:200"

	got := svc.GenerateSessionHashWithFallback(c, []byte(`{}`), seed)
	want := fmt.Sprintf("%016x", xxhash.Sum64String(seed))
	require.Equal(t, want, got)
	require.NotEmpty(t, openAILegacySessionHashFromContext(c.Request.Context()))

	empty := svc.GenerateSessionHashWithFallback(c, []byte(`{}`), "   ")
	require.Equal(t, "", empty)
}

func TestOpenAIGatewayService_GenerateSessionHash_ContentFallback(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/openai/v1/chat/completions", nil)

	svc := &OpenAIGatewayService{}

	body := []byte(`{"model":"gpt-5.4","messages":[{"role":"system","content":"You are helpful."},{"role":"user","content":"Hello"}]}`)

	hash := svc.GenerateSessionHash(c, body)
	require.NotEmpty(t, hash, "content-based fallback should produce a hash")

	hash2 := svc.GenerateSessionHash(c, body)
	require.Equal(t, hash, hash2, "same content should produce same hash")

	bodyExtended := []byte(`{"model":"gpt-5.4","messages":[{"role":"system","content":"You are helpful."},{"role":"user","content":"Hello"},{"role":"assistant","content":"Hi!"},{"role":"user","content":"How are you?"}]}`)
	hashExtended := svc.GenerateSessionHash(c, bodyExtended)
	require.Equal(t, hash, hashExtended, "hash should be stable across later turns")

	bodyDifferent := []byte(`{"model":"gpt-5.4","messages":[{"role":"user","content":"Different question"}]}`)
	hashDifferent := svc.GenerateSessionHash(c, bodyDifferent)
	require.NotEqual(t, hash, hashDifferent, "different content should produce different hash")
}

func TestOpenAIGatewayService_GenerateSessionHash_ExplicitSignalWinsOverContent(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/openai/v1/chat/completions", nil)

	svc := &OpenAIGatewayService{}
	body := []byte(`{"model":"gpt-5.4","messages":[{"role":"user","content":"Hello"}]}`)

	contentHash := svc.GenerateSessionHash(c, body)
	require.NotEmpty(t, contentHash)

	c.Request.Header.Set("session_id", "explicit-session")
	explicitHash := svc.GenerateSessionHash(c, body)
	require.NotEmpty(t, explicitHash)
	require.NotEqual(t, contentHash, explicitHash, "explicit session_id should override content fallback")
}

func TestOpenAIGatewayService_GenerateSessionHash_EmptyBodyStillEmpty(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/openai/v1/chat/completions", nil)

	svc := &OpenAIGatewayService{}
	require.Empty(t, svc.GenerateSessionHash(c, []byte(`{}`)))
	require.Empty(t, svc.GenerateSessionHash(c, nil))
}

func (c stubConcurrencyCache) GetAccountWaitingCount(ctx context.Context, accountID int64) (int, error) {
	if c.waitCounts != nil {
		if count, ok := c.waitCounts[accountID]; ok {
			return count, nil
		}
	}
	return 0, nil
}

type stubGatewayCache struct {
	sessionBindings map[string]int64
	deletedSessions map[string]int
	sessionTTLs     map[string]time.Duration
}

func (c *stubGatewayCache) GetSessionAccountID(ctx context.Context, groupID int64, sessionHash string) (int64, error) {
	if id, ok := c.sessionBindings[sessionHash]; ok {
		return id, nil
	}
	return 0, errors.New("not found")
}

func (c *stubGatewayCache) SetSessionAccountID(ctx context.Context, groupID int64, sessionHash string, accountID int64, ttl time.Duration) error {
	if c.sessionBindings == nil {
		c.sessionBindings = make(map[string]int64)
	}
	c.sessionBindings[sessionHash] = accountID
	if c.sessionTTLs == nil {
		c.sessionTTLs = make(map[string]time.Duration)
	}
	c.sessionTTLs[sessionHash] = ttl
	return nil
}

func (c *stubGatewayCache) RefreshSessionTTL(ctx context.Context, groupID int64, sessionHash string, ttl time.Duration) error {
	if c.sessionTTLs == nil {
		c.sessionTTLs = make(map[string]time.Duration)
	}
	c.sessionTTLs[sessionHash] = ttl
	return nil
}

func (c *stubGatewayCache) DeleteSessionAccountID(ctx context.Context, groupID int64, sessionHash string) error {
	if c.sessionBindings == nil {
		return nil
	}
	if c.deletedSessions == nil {
		c.deletedSessions = make(map[string]int)
	}
	c.deletedSessions[sessionHash]++
	delete(c.sessionBindings, sessionHash)
	return nil
}

func TestOpenAISelectAccountWithLoadAwareness_FiltersUnschedulable(t *testing.T) {
	now := time.Now()
	resetAt := now.Add(10 * time.Minute)
	groupID := int64(1)

	rateLimited := Account{
		ID:               1,
		Platform:         PlatformOpenAI,
		Type:             AccountTypeAPIKey,
		Status:           StatusActive,
		Schedulable:      true,
		Concurrency:      1,
		Priority:         0,
		RateLimitResetAt: &resetAt,
	}
	available := Account{
		ID:          2,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 1,
		Priority:    1,
	}

	svc := &OpenAIGatewayService{
		accountRepo:        stubOpenAIAccountRepo{accounts: []Account{rateLimited, available}},
		concurrencyService: NewConcurrencyService(stubConcurrencyCache{}),
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, "", "gpt-5.2", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.Account == nil {
		t.Fatalf("expected selection with account")
	}
	if selection.Account.ID != available.ID {
		t.Fatalf("expected account %d, got %d", available.ID, selection.Account.ID)
	}
	if selection.ReleaseFunc != nil {
		selection.ReleaseFunc()
	}
}

func TestOpenAISelectAccountWithLoadAwareness_FiltersUnschedulableWhenNoConcurrencyService(t *testing.T) {
	now := time.Now()
	resetAt := now.Add(10 * time.Minute)
	groupID := int64(1)

	rateLimited := Account{
		ID:               1,
		Platform:         PlatformOpenAI,
		Type:             AccountTypeAPIKey,
		Status:           StatusActive,
		Schedulable:      true,
		Concurrency:      1,
		Priority:         0,
		RateLimitResetAt: &resetAt,
	}
	available := Account{
		ID:          2,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 1,
		Priority:    1,
	}

	svc := &OpenAIGatewayService{
		accountRepo: stubOpenAIAccountRepo{accounts: []Account{rateLimited, available}},
		// concurrencyService is nil, forcing the non-load-batch selection path.
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, "", "gpt-5.2", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.Account == nil {
		t.Fatalf("expected selection with account")
	}
	if selection.Account.ID != available.ID {
		t.Fatalf("expected account %d, got %d", available.ID, selection.Account.ID)
	}
	if selection.ReleaseFunc != nil {
		selection.ReleaseFunc()
	}
}

func TestOpenAISelectAccountWithLoadAwareness_FiltersRuntimeBlockedAccount(t *testing.T) {
	groupID := int64(1)

	blocked := Account{
		ID:          1,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 1,
		Priority:    0,
	}
	available := Account{
		ID:          2,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 1,
		Priority:    1,
	}

	svc := &OpenAIGatewayService{
		accountRepo:        stubOpenAIAccountRepo{accounts: []Account{blocked, available}},
		concurrencyService: NewConcurrencyService(stubConcurrencyCache{}),
	}
	svc.BlockAccountScheduling(&blocked, time.Now().Add(10*time.Minute), "429")

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, "", "gpt-5.2", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.Account == nil {
		t.Fatalf("expected selection with account")
	}
	if selection.Account.ID != available.ID {
		t.Fatalf("expected account %d, got %d", available.ID, selection.Account.ID)
	}
	if selection.ReleaseFunc != nil {
		selection.ReleaseFunc()
	}
}

func TestOpenAISelectAccountWithLoadAwareness_StickyAccountIDWithoutSessionHash(t *testing.T) {
	groupID := int64(1)

	sticky := Account{
		ID:          1,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 1,
		Priority:    1,
		GroupIDs:    []int64{groupID},
	}
	higherPriority := Account{
		ID:          2,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 1,
		Priority:    0,
		GroupIDs:    []int64{groupID},
	}

	svc := &OpenAIGatewayService{
		accountRepo:        stubOpenAIAccountRepo{accounts: []Account{sticky, higherPriority}},
		concurrencyService: NewConcurrencyService(stubConcurrencyCache{}),
	}

	selection, err := svc.selectAccountWithLoadAwareness(context.Background(), &groupID, "", "gpt-5.2", nil, false, sticky.ID, "", "", PlatformOpenAI, -1)
	require.NoError(t, err)
	require.NotNil(t, selection)
	require.NotNil(t, selection.Account)
	require.Equal(t, higherPriority.ID, selection.Account.ID)
	if selection.ReleaseFunc != nil {
		selection.ReleaseFunc()
	}

	higherPriority.Schedulable = false
	svc = &OpenAIGatewayService{
		accountRepo:        stubOpenAIAccountRepo{accounts: []Account{sticky, higherPriority}},
		concurrencyService: NewConcurrencyService(stubConcurrencyCache{}),
	}
	selection, err = svc.selectAccountWithLoadAwareness(context.Background(), &groupID, "", "gpt-5.2", nil, false, sticky.ID, "", "", PlatformOpenAI, -1)
	require.NoError(t, err)
	require.NotNil(t, selection)
	require.NotNil(t, selection.Account)
	require.Equal(t, sticky.ID, selection.Account.ID)
	if selection.ReleaseFunc != nil {
		selection.ReleaseFunc()
	}

	svc.BlockAccountScheduling(&sticky, time.Now().Add(10*time.Minute), "429")
	selection, err = svc.selectAccountWithLoadAwareness(context.Background(), &groupID, "", "gpt-5.2", nil, false, sticky.ID, "", "", PlatformOpenAI, -1)
	require.ErrorIs(t, err, ErrNoAvailableAccounts)
	require.Nil(t, selection)
}

func TestOpenAIHealthAdaptiveLegacyPathsDoNotDirectlyReuseStickyAccount(t *testing.T) {
	groupID := int64(8101)
	now := time.Now()
	sticky := withProbeMultiplier(makeHealthTestAccount(81011, 1, 0, true), 0.2, now.Add(time.Hour)).account
	cheap := withProbeMultiplier(makeHealthTestAccount(81012, 1, 0, true), 0.07, now.Add(time.Hour)).account
	sticky.Platform, sticky.Concurrency = PlatformOpenAI, 1
	cheap.Platform, cheap.Concurrency = PlatformOpenAI, 1
	ctx := context.WithValue(context.Background(), ctxkey.Group, &Group{
		ID:                        groupID,
		Platform:                  PlatformOpenAI,
		Status:                    StatusActive,
		Hydrated:                  true,
		AccountSchedulingStrategy: AccountSchedulingStrategyHealthCostBalanced,
	})
	svc := &OpenAIGatewayService{
		accountRepo:        stubOpenAIAccountRepo{accounts: []Account{*sticky, *cheap}},
		concurrencyService: NewConcurrencyService(stubConcurrencyCache{}),
		cfg:                &config.Config{},
	}

	selected, err := svc.selectAccountForModelWithExclusions(ctx, &groupID, "", "gpt-5.2", nil, false, sticky.ID, "", "", PlatformOpenAI)
	require.NoError(t, err)
	require.NotNil(t, selected)
	require.Equal(t, cheap.ID, selected.ID)

	selection, err := svc.selectAccountWithLoadAwareness(ctx, &groupID, "", "gpt-5.2", nil, false, sticky.ID, "", "", PlatformOpenAI, -1)
	require.NoError(t, err)
	require.NotNil(t, selection)
	require.NotNil(t, selection.Account)
	require.Equal(t, cheap.ID, selection.Account.ID)
	if selection.ReleaseFunc != nil {
		selection.ReleaseFunc()
	}
}

func TestOpenAIHealthFirstLegacyFallbackKeepsStickyWithinCostBand(t *testing.T) {
	groupID := int64(8102)
	sessionHash := "health-first-legacy-fallback"
	now := time.Now()
	sticky := withProbeMultiplier(makeHealthTestAccount(81013, 1, 0, true), 0.08, now.Add(time.Hour)).account
	cheap := withProbeMultiplier(makeHealthTestAccount(81014, 1, 0, true), 0.07, now.Add(time.Hour)).account
	sticky.Platform, sticky.Concurrency = PlatformOpenAI, 1
	cheap.Platform, cheap.Concurrency = PlatformOpenAI, 1
	ctx := context.WithValue(context.Background(), ctxkey.Group, &Group{
		ID:                        groupID,
		Platform:                  PlatformOpenAI,
		Status:                    StatusActive,
		Hydrated:                  true,
		AccountSchedulingStrategy: AccountSchedulingStrategyHealthFirst,
	})
	svc := &OpenAIGatewayService{
		accountRepo: stubOpenAIAccountRepo{accounts: []Account{*sticky, *cheap}},
		cache:       &stubGatewayCache{sessionBindings: map[string]int64{"openai:" + sessionHash: sticky.ID}},
		cfg:         &config.Config{},
	}

	selected, err := svc.selectAccountForModelWithExclusions(ctx, &groupID, sessionHash, "gpt-5.2", nil, false, 0, "", "", PlatformOpenAI)
	require.NoError(t, err)
	require.NotNil(t, selected)
	require.Equal(t, sticky.ID, selected.ID)
}

func TestOpenAISelectAccountForModelWithExclusions_SkipsCoolingPoolAccounts(t *testing.T) {
	groupID := int64(1)
	account := Account{
		ID:          1,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 1,
		Priority:    0,
		Credentials: map[string]any{"pool_mode": true},
	}

	svc := &OpenAIGatewayService{
		accountRepo: stubOpenAIAccountRepo{accounts: []Account{account}},
	}
	svc.openaiPoolSoftCooldownUntil.Store(account.ID, time.Now().Add(10*time.Minute))

	selected, err := svc.SelectAccountForModelWithExclusions(context.Background(), &groupID, "", "gpt-5.2", nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no available OpenAI accounts")
	require.Nil(t, selected)
}

func TestOpenAISelectAccountForModelWithExclusions_StickyUnschedulableClearsSession(t *testing.T) {
	sessionHash := "session-1"
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusDisabled, Schedulable: true, Concurrency: 1},
			{ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1},
		},
	}
	cache := &stubGatewayCache{
		sessionBindings: map[string]int64{"openai:" + sessionHash: 1},
	}

	svc := &OpenAIGatewayService{
		accountRepo: repo,
		cache:       cache,
	}

	acc, err := svc.SelectAccountForModelWithExclusions(context.Background(), nil, sessionHash, "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountForModelWithExclusions error: %v", err)
	}
	if acc == nil || acc.ID != 2 {
		t.Fatalf("expected account 2, got %+v", acc)
	}
	if cache.deletedSessions["openai:"+sessionHash] != 1 {
		t.Fatalf("expected sticky session to be deleted")
	}
	if cache.sessionBindings["openai:"+sessionHash] != 2 {
		t.Fatalf("expected sticky session to bind to account 2")
	}
}

func TestOpenAISelectAccountWithLoadAwareness_StickyUnschedulableClearsSession(t *testing.T) {
	sessionHash := "session-2"
	groupID := int64(1)
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusDisabled, Schedulable: true, Concurrency: 1},
			{ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1},
		},
	}
	cache := &stubGatewayCache{
		sessionBindings: map[string]int64{"openai:" + sessionHash: 1},
	}

	svc := &OpenAIGatewayService{
		accountRepo:        repo,
		cache:              cache,
		concurrencyService: NewConcurrencyService(stubConcurrencyCache{}),
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, sessionHash, "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.Account == nil || selection.Account.ID != 2 {
		t.Fatalf("expected account 2, got %+v", selection)
	}
	if cache.deletedSessions["openai:"+sessionHash] != 1 {
		t.Fatalf("expected sticky session to be deleted")
	}
	if cache.sessionBindings["openai:"+sessionHash] != 2 {
		t.Fatalf("expected sticky session to bind to account 2")
	}
	if selection.ReleaseFunc != nil {
		selection.ReleaseFunc()
	}
}

func TestOpenAISelectAccountWithLoadAwareness_StickyMovedGroupClearsSession(t *testing.T) {
	sessionHash := "session-moved-group"
	groupID := int64(1)
	moved := Account{
		ID:          1,
		Platform:    PlatformOpenAI,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 1,
		GroupIDs:    []int64{2},
	}
	current := Account{
		ID:          2,
		Platform:    PlatformOpenAI,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 1,
		GroupIDs:    []int64{groupID},
	}
	repo := stubOpenAIAccountRepo{accounts: []Account{moved, current}}
	cache := &stubGatewayCache{
		sessionBindings: map[string]int64{"openai:" + sessionHash: moved.ID},
	}

	svc := &OpenAIGatewayService{
		accountRepo:        repo,
		cache:              cache,
		concurrencyService: NewConcurrencyService(stubConcurrencyCache{}),
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, sessionHash, "gpt-4", nil)
	require.NoError(t, err)
	require.NotNil(t, selection)
	require.NotNil(t, selection.Account)
	require.Equal(t, current.ID, selection.Account.ID)
	require.Equal(t, 1, cache.deletedSessions["openai:"+sessionHash])
	require.Equal(t, current.ID, cache.sessionBindings["openai:"+sessionHash])
	if selection.ReleaseFunc != nil {
		selection.ReleaseFunc()
	}
}

func TestOpenAISelectAccountForModelWithExclusions_NoModelSupport(t *testing.T) {
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{
				ID:          1,
				Platform:    PlatformOpenAI,
				Status:      StatusActive,
				Schedulable: true,
				Credentials: map[string]any{"model_mapping": map[string]any{"gpt-3.5-turbo": "gpt-3.5-turbo"}},
			},
		},
	}
	cache := &stubGatewayCache{}

	svc := &OpenAIGatewayService{
		accountRepo: repo,
		cache:       cache,
	}

	acc, err := svc.SelectAccountForModelWithExclusions(context.Background(), nil, "", "gpt-4", nil)
	if err == nil {
		t.Fatalf("expected error for unsupported model")
	}
	if acc != nil {
		t.Fatalf("expected nil account for unsupported model")
	}
	if !strings.Contains(err.Error(), "supporting model") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestOpenAISelectAccountWithLoadAwareness_LoadBatchErrorFallback(t *testing.T) {
	groupID := int64(1)
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 2},
			{ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1},
		},
	}
	cache := &stubGatewayCache{}
	concurrencyCache := stubConcurrencyCache{
		loadBatchErr: errors.New("load batch failed"),
	}

	svc := &OpenAIGatewayService{
		accountRepo:        repo,
		cache:              cache,
		concurrencyService: NewConcurrencyService(concurrencyCache),
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, "fallback", "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.Account == nil {
		t.Fatalf("expected selection")
	}
	if selection.Account.ID != 2 {
		t.Fatalf("expected account 2, got %d", selection.Account.ID)
	}
	if cache.sessionBindings["openai:fallback"] != 2 {
		t.Fatalf("expected sticky session updated")
	}
	if selection.ReleaseFunc != nil {
		selection.ReleaseFunc()
	}
}

func TestOpenAISelectAccountWithLoadAwareness_NoSlotFallbackWait(t *testing.T) {
	groupID := int64(1)
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1},
		},
	}
	cache := &stubGatewayCache{}
	concurrencyCache := stubConcurrencyCache{
		acquireResults: map[int64]bool{1: false},
		loadMap: map[int64]*AccountLoadInfo{
			1: {AccountID: 1, LoadRate: 10},
		},
	}

	svc := &OpenAIGatewayService{
		accountRepo:        repo,
		cache:              cache,
		concurrencyService: NewConcurrencyService(concurrencyCache),
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, "", "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.WaitPlan == nil {
		t.Fatalf("expected wait plan fallback")
	}
	if selection.Account == nil || selection.Account.ID != 1 {
		t.Fatalf("expected account 1")
	}
}

func TestOpenAISelectAccountForModelWithExclusions_SetsStickyBinding(t *testing.T) {
	sessionHash := "bind"
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1},
		},
	}
	cache := &stubGatewayCache{}

	svc := &OpenAIGatewayService{
		accountRepo: repo,
		cache:       cache,
	}

	acc, err := svc.SelectAccountForModelWithExclusions(context.Background(), nil, sessionHash, "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountForModelWithExclusions error: %v", err)
	}
	if acc == nil || acc.ID != 1 {
		t.Fatalf("expected account 1")
	}
	if cache.sessionBindings["openai:"+sessionHash] != 1 {
		t.Fatalf("expected sticky session binding")
	}
}

func TestOpenAISelectAccountWithLoadAwareness_StickyWaitPlan(t *testing.T) {
	sessionHash := "sticky-wait"
	groupID := int64(1)
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1},
		},
	}
	cache := &stubGatewayCache{
		sessionBindings: map[string]int64{"openai:" + sessionHash: 1},
	}
	concurrencyCache := stubConcurrencyCache{
		acquireResults: map[int64]bool{1: false},
		waitCounts:     map[int64]int{1: 0},
	}

	svc := &OpenAIGatewayService{
		accountRepo:        repo,
		cache:              cache,
		concurrencyService: NewConcurrencyService(concurrencyCache),
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, sessionHash, "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.WaitPlan == nil {
		t.Fatalf("expected sticky wait plan")
	}
	if selection.Account == nil || selection.Account.ID != 1 {
		t.Fatalf("expected account 1")
	}
}

func TestOpenAISelectAccountWithLoadAwareness_StickyBusyFallsThrough(t *testing.T) {
	sessionHash := "sticky-busy-fallthrough"
	groupID := int64(1)
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1},
			{ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1},
		},
	}
	cache := &stubGatewayCache{
		sessionBindings: map[string]int64{"openai:" + sessionHash: 1},
	}
	concurrencyCache := stubConcurrencyCache{
		acquireResults: map[int64]bool{1: false, 2: true},
		loadMap: map[int64]*AccountLoadInfo{
			1: {AccountID: 1, LoadRate: 90, WaitingCount: 9},
			2: {AccountID: 2, LoadRate: 1, WaitingCount: 0},
		},
	}

	svc := &OpenAIGatewayService{
		accountRepo:        repo,
		cache:              cache,
		concurrencyService: NewConcurrencyService(concurrencyCache),
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, sessionHash, "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.Account == nil || selection.Account.ID != 2 {
		t.Fatalf("expected account 2 after sticky busy fallthrough")
	}
	if !selection.Acquired {
		t.Fatalf("expected acquired account")
	}
	if got := cache.sessionBindings["openai:"+sessionHash]; got != 1 {
		t.Fatalf("expected sticky binding to stay on original account, got %d", got)
	}
	if selection.ReleaseFunc != nil {
		selection.ReleaseFunc()
	}
}

func TestOpenAISelectAccountWithLoadAwareness_NoLoadBatchStickyBusyFallsThrough(t *testing.T) {
	sessionHash := "sticky-busy-no-load-batch"
	groupID := int64(1)
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1},
			{ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1},
		},
	}
	cache := &stubGatewayCache{
		sessionBindings: map[string]int64{"openai:" + sessionHash: 1},
	}
	concurrencyCache := stubConcurrencyCache{
		acquireResults: map[int64]bool{1: false, 2: true},
	}
	cfg := &config.Config{}
	cfg.Gateway.Scheduling = config.GatewaySchedulingConfig{
		LoadBatchEnabled:         false,
		StickySessionMaxWaiting:  3,
		StickySessionWaitTimeout: time.Second,
		FallbackWaitTimeout:      time.Second,
		FallbackMaxWaiting:       10,
	}

	svc := &OpenAIGatewayService{
		cfg:                cfg,
		accountRepo:        repo,
		cache:              cache,
		concurrencyService: NewConcurrencyService(concurrencyCache),
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, sessionHash, "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.Account == nil || selection.Account.ID != 2 {
		t.Fatalf("expected account 2 after no-load-batch sticky busy fallthrough")
	}
	if !selection.Acquired {
		t.Fatalf("expected acquired account")
	}
	if got := cache.sessionBindings["openai:"+sessionHash]; got != 1 {
		t.Fatalf("expected sticky binding to stay on original account, got %d", got)
	}
	if selection.ReleaseFunc != nil {
		selection.ReleaseFunc()
	}
}

func TestOpenAISelectAccountWithLoadAwareness_UsesLRUWithinSameHealthBand(t *testing.T) {
	groupID := int64(1)
	oldTime := time.Now().Add(-2 * time.Hour)
	newTime := time.Now().Add(-1 * time.Hour)
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1, LastUsedAt: &oldTime},
			{ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1, LastUsedAt: &newTime},
		},
	}
	cache := &stubGatewayCache{}
	concurrencyCache := stubConcurrencyCache{
		loadMap: map[int64]*AccountLoadInfo{
			1: {AccountID: 1, LoadRate: 80},
			2: {AccountID: 2, LoadRate: 10},
		},
	}

	svc := &OpenAIGatewayService{
		accountRepo:        repo,
		cache:              cache,
		concurrencyService: NewConcurrencyService(concurrencyCache),
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, "load", "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.Account == nil || selection.Account.ID != 1 {
		t.Fatalf("expected account 1")
	}
	if cache.sessionBindings["openai:load"] != 1 {
		t.Fatalf("expected sticky session updated")
	}
}

func TestOpenAISelectAccountWithLoadAwareness_HealthBeatsHugeConcurrencyLowLoad(t *testing.T) {
	groupID := int64(1)
	slowUsed := time.Now().Add(-2 * time.Hour)
	fastUsed := time.Now().Add(-1 * time.Hour)
	slow := Account{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 999999999, Priority: 1, LastUsedAt: &slowUsed}
	fast := Account{ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 300, Priority: 1, LastUsedAt: &fastUsed}
	repo := stubOpenAIAccountRepo{accounts: []Account{slow, fast}}
	cache := &stubGatewayCache{}
	concurrencyCache := stubConcurrencyCache{
		loadMap: map[int64]*AccountLoadInfo{
			1: {AccountID: 1, LoadRate: 0, WaitingCount: 0},
			2: {AccountID: 2, LoadRate: 80, WaitingCount: 8},
		},
	}
	svc := &OpenAIGatewayService{
		accountRepo:        repo,
		cache:              cache,
		concurrencyService: NewConcurrencyService(concurrencyCache),
	}
	slowTTFT := 15000
	fastTTFT := 300
	svc.ReportOpenAIAccountScheduleResultForRequest(&slow, "gpt-4", true, &slowTTFT)
	svc.ReportOpenAIAccountScheduleResultForRequest(&fast, "gpt-4", true, &fastTTFT)

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, "", "gpt-4", nil)
	require.NoError(t, err)
	require.NotNil(t, selection)
	require.NotNil(t, selection.Account)
	require.Equal(t, int64(2), selection.Account.ID)
}

func TestOpenAIAccountRuntimeStatsRecordWithoutAdvancedScheduler(t *testing.T) {
	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	account := &Account{ID: 42, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true}
	svc := &OpenAIGatewayService{}
	ttft := 280

	svc.ReportOpenAIAccountScheduleResultForRequest(account, "gpt-4", true, &ttft)

	require.NotNil(t, svc.openaiAccountStats)
	errorRate, recordedTTFT, hasTTFT := svc.openaiAccountStats.snapshotForRoute(account.ID, "gpt-4", OpenAIUpstreamTransportHTTPSSE)
	require.Equal(t, 0.0, errorRate)
	require.True(t, hasTTFT)
	require.Equal(t, 280.0, recordedTTFT)
}

func TestOpenAISelectAccountForModelWithExclusions_StickyExcludedFallback(t *testing.T) {
	sessionHash := "excluded"
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1},
			{ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 2},
		},
	}
	cache := &stubGatewayCache{
		sessionBindings: map[string]int64{"openai:" + sessionHash: 1},
	}

	svc := &OpenAIGatewayService{
		accountRepo: repo,
		cache:       cache,
	}

	excluded := map[int64]struct{}{1: {}}
	acc, err := svc.SelectAccountForModelWithExclusions(context.Background(), nil, sessionHash, "gpt-4", excluded)
	if err != nil {
		t.Fatalf("SelectAccountForModelWithExclusions error: %v", err)
	}
	if acc == nil || acc.ID != 2 {
		t.Fatalf("expected account 2")
	}
}

func TestOpenAISelectAccountForModelWithExclusions_StickyNonOpenAI(t *testing.T) {
	sessionHash := "non-openai"
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformAnthropic, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1},
			{ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 2},
		},
	}
	cache := &stubGatewayCache{
		sessionBindings: map[string]int64{"openai:" + sessionHash: 1},
	}

	svc := &OpenAIGatewayService{
		accountRepo: repo,
		cache:       cache,
	}

	acc, err := svc.SelectAccountForModelWithExclusions(context.Background(), nil, sessionHash, "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountForModelWithExclusions error: %v", err)
	}
	if acc == nil || acc.ID != 2 {
		t.Fatalf("expected account 2")
	}
}

func TestOpenAISelectAccountForModelWithExclusions_NoAccounts(t *testing.T) {
	repo := stubOpenAIAccountRepo{accounts: []Account{}}
	cache := &stubGatewayCache{}

	svc := &OpenAIGatewayService{
		accountRepo: repo,
		cache:       cache,
	}

	acc, err := svc.SelectAccountForModelWithExclusions(context.Background(), nil, "", "", nil)
	if err == nil {
		t.Fatalf("expected error for no accounts")
	}
	if acc != nil {
		t.Fatalf("expected nil account")
	}
	if !strings.Contains(err.Error(), "no available OpenAI accounts") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestOpenAISelectAccountWithLoadAwareness_NoCandidates(t *testing.T) {
	groupID := int64(1)
	resetAt := time.Now().Add(1 * time.Hour)
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1, RateLimitResetAt: &resetAt},
		},
	}
	cache := &stubGatewayCache{}
	concurrencyCache := stubConcurrencyCache{}

	svc := &OpenAIGatewayService{
		accountRepo:        repo,
		cache:              cache,
		concurrencyService: NewConcurrencyService(concurrencyCache),
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, "", "gpt-4", nil)
	if err == nil {
		t.Fatalf("expected error for no candidates")
	}
	if selection != nil {
		t.Fatalf("expected nil selection")
	}
}

func TestOpenAISelectAccountWithLoadAwareness_AllFullWaitPlan(t *testing.T) {
	groupID := int64(1)
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1},
		},
	}
	cache := &stubGatewayCache{}
	concurrencyCache := stubConcurrencyCache{
		loadMap: map[int64]*AccountLoadInfo{
			1: {AccountID: 1, LoadRate: 100},
		},
	}

	svc := &OpenAIGatewayService{
		accountRepo:        repo,
		cache:              cache,
		concurrencyService: NewConcurrencyService(concurrencyCache),
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, "", "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.WaitPlan == nil {
		t.Fatalf("expected wait plan")
	}
}

func TestOpenAISelectAccountWithLoadAwareness_LoadBatchErrorNoAcquire(t *testing.T) {
	groupID := int64(1)
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1},
		},
	}
	cache := &stubGatewayCache{}
	concurrencyCache := stubConcurrencyCache{
		loadBatchErr:   errors.New("load batch failed"),
		acquireResults: map[int64]bool{1: false},
	}

	svc := &OpenAIGatewayService{
		accountRepo:        repo,
		cache:              cache,
		concurrencyService: NewConcurrencyService(concurrencyCache),
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, "", "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.WaitPlan == nil {
		t.Fatalf("expected wait plan")
	}
}

func TestOpenAISelectAccountWithLoadAwareness_MissingLoadInfo(t *testing.T) {
	groupID := int64(1)
	oldTime := time.Now().Add(-2 * time.Hour)
	newTime := time.Now().Add(-1 * time.Hour)
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1, LastUsedAt: &oldTime},
			{ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1, LastUsedAt: &newTime},
		},
	}
	cache := &stubGatewayCache{}
	concurrencyCache := stubConcurrencyCache{
		loadMap: map[int64]*AccountLoadInfo{
			1: {AccountID: 1, LoadRate: 50},
		},
		skipDefaultLoad: true,
	}

	svc := &OpenAIGatewayService{
		accountRepo:        repo,
		cache:              cache,
		concurrencyService: NewConcurrencyService(concurrencyCache),
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, "", "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.Account == nil || selection.Account.ID != 1 {
		t.Fatalf("expected account 1")
	}
}

func TestOpenAISelectAccountForModelWithExclusions_LeastRecentlyUsed(t *testing.T) {
	oldTime := time.Now().Add(-2 * time.Hour)
	newTime := time.Now().Add(-1 * time.Hour)
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Priority: 1, LastUsedAt: &newTime},
			{ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Priority: 1, LastUsedAt: &oldTime},
		},
	}
	cache := &stubGatewayCache{}

	svc := &OpenAIGatewayService{
		accountRepo: repo,
		cache:       cache,
	}

	acc, err := svc.SelectAccountForModelWithExclusions(context.Background(), nil, "", "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountForModelWithExclusions error: %v", err)
	}
	if acc == nil || acc.ID != 2 {
		t.Fatalf("expected account 2")
	}
}

func TestOpenAISelectAccountWithLoadAwareness_PreferNeverUsed(t *testing.T) {
	groupID := int64(1)
	lastUsed := time.Now().Add(-1 * time.Hour)
	repo := stubOpenAIAccountRepo{
		accounts: []Account{
			{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1, LastUsedAt: &lastUsed},
			{ID: 2, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1},
		},
	}
	cache := &stubGatewayCache{}
	concurrencyCache := stubConcurrencyCache{
		loadMap: map[int64]*AccountLoadInfo{
			1: {AccountID: 1, LoadRate: 10},
			2: {AccountID: 2, LoadRate: 10},
		},
	}

	svc := &OpenAIGatewayService{
		accountRepo:        repo,
		cache:              cache,
		concurrencyService: NewConcurrencyService(concurrencyCache),
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, "", "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.Account == nil || selection.Account.ID != 2 {
		t.Fatalf("expected account 2")
	}
}

func TestOpenAIStreamingTimeout(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 1,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	pr, pw := io.Pipe()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       pr,
		Header:     http.Header{},
	}

	start := time.Now()
	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, &Account{ID: 1}, start, "model", "model")
	_ = pw.Close()
	_ = pr.Close()

	if err == nil || !strings.Contains(err.Error(), "stream data interval timeout") {
		t.Fatalf("expected stream timeout error, got %v", err)
	}
	if !strings.Contains(rec.Body.String(), "\"type\":\"response.failed\"") || !strings.Contains(rec.Body.String(), "stream_timeout") {
		t.Fatalf("expected OpenAI-compatible error SSE event, got %q", rec.Body.String())
	}
}

func TestOpenAIStreamingContextCanceledReturnsIncompleteErrorWithoutInjectingErrorEvent(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       cancelReadCloser{},
		Header:     http.Header{},
	}

	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, &Account{ID: 1}, time.Now(), "model", "model")
	if err == nil || !strings.Contains(err.Error(), "stream usage incomplete") {
		t.Fatalf("expected incomplete stream error, got %v", err)
	}
	if strings.Contains(rec.Body.String(), "event: error") || strings.Contains(rec.Body.String(), "stream_read_error") {
		t.Fatalf("expected no injected SSE error event, got %q", rec.Body.String())
	}
}

func TestOpenAIStreamingReadErrorBeforeOutputReturnsFailover(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       errReadCloser{err: io.ErrUnexpectedEOF},
		Header:     http.Header{"X-Request-Id": []string{"rid-disconnect"}},
	}

	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, &Account{ID: 1, Platform: PlatformOpenAI, Name: "acc"}, time.Now(), "model", "model")
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
	require.False(t, c.Writer.Written())
	require.Empty(t, rec.Body.String())
}

func TestOpenAIStreamingResponseFailedBeforeOutputReturnsFailover(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_1"}}`,
			"",
			"event: response.in_progress",
			`data: {"type":"response.in_progress","response":{"id":"resp_1"}}`,
			"",
			"event: response.failed",
			`data: {"type":"response.failed","error":{"message":"An error occurred while processing your request."}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-failed"}},
	}

	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, &Account{ID: 1, Platform: PlatformOpenAI, Name: "acc"}, time.Now(), "model", "model")
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
	require.Contains(t, string(failoverErr.ResponseBody), "An error occurred while processing your request")
	require.False(t, c.Writer.Written())
	require.Empty(t, rec.Body.String())
}

func TestOpenAIStreamingOAuthPreambleFlushWritesBeforeFailedEvent(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_1"}}`,
			"",
			"event: response.failed",
			`data: {"type":"response.failed","error":{"message":"upstream processing failed"}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-preamble-flush"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Name:     "acc",
		Extra: map[string]any{
			openAIOAuthChatGPTPreambleFlushExtraKey: true,
		},
	}

	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.4", "gpt-5.4")
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr))
	require.True(t, c.Writer.Written())
	require.Contains(t, rec.Body.String(), "response.created")
	require.Contains(t, rec.Body.String(), "response.failed")
}

func TestOpenAIStreamingAPIKeyPreambleFlushWritesBeforeFailedEvent(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_1"}}`,
			"",
			"event: response.failed",
			`data: {"type":"response.failed","error":{"message":"upstream processing failed"}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-apikey-preamble-flush"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Name:     "acc",
		Extra: map[string]any{
			openAIAPIKeyPreambleFlushExtraKey: true,
		},
	}

	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.4", "gpt-5.4")
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr))
	require.True(t, c.Writer.Written())
	require.Contains(t, rec.Body.String(), "response.created")
	require.Contains(t, rec.Body.String(), "response.failed")
}

func TestOpenAIStreamingOAuthSSECommentPreflushWritesBeforeFailedEvent(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_1"}}`,
			"",
			"event: response.failed",
			`data: {"type":"response.failed","error":{"message":"upstream processing failed"}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-oauth-comment-preflush"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Name:     "acc",
		Extra: map[string]any{
			openAIOAuthChatGPTSSECommentPreflushExtraKey: true,
		},
	}

	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.4", "gpt-5.4")
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr))
	require.True(t, c.Writer.Written())
	require.True(t, strings.HasPrefix(rec.Body.String(), ":\n\n"))
	require.Contains(t, rec.Body.String(), "response.failed")
}

func TestOpenAIStreamingAPIKeySSECommentPreflushWritesBeforeFailedEvent(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_1"}}`,
			"",
			"event: response.failed",
			`data: {"type":"response.failed","error":{"message":"upstream processing failed"}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-apikey-comment-preflush"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Name:     "acc",
		Extra: map[string]any{
			openAIAPIKeySSECommentPreflushExtraKey: true,
		},
	}

	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.4", "gpt-5.4")
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr))
	require.True(t, c.Writer.Written())
	require.True(t, strings.HasPrefix(rec.Body.String(), ":\n\n"))
	require.Contains(t, rec.Body.String(), "response.failed")
}

func TestOpenAIStreamingPreambleFlushDoesNotCountCreatedAsFirstToken(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_pre"}}`,
			"",
			"event: response.in_progress",
			`data: {"type":"response.in_progress","response":{"id":"resp_pre"}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-preamble-ttft"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Name:     "acc",
		Extra: map[string]any{
			openAIOAuthChatGPTPreambleFlushExtraKey: true,
		},
	}

	result, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.4", "gpt-5.4")
	require.Error(t, err)
	require.NotNil(t, result)
	require.Nil(t, result.firstTokenMs)
	require.Contains(t, rec.Body.String(), `"type":"response.created"`)
}

func TestOpenAIStreamingOAuthSafeTokenPlaceholderWritesTransportProgressAfterCreated(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	createdBody := strings.Join([]string{
		"event: response.created",
		`data: {"type":"response.created","response":{"id":"resp_safe"}}`,
		"",
	}, "\n") + "\n"
	realOutputBody := strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"ok"}`,
		"",
		`data: {"type":"response.completed","response":{"id":"resp_safe","usage":{"input_tokens":1,"output_tokens":1}}}`,
		"",
	}, "\n") + "\n"
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: &delayedSSEChunkReadCloser{chunks: []delayedSSEChunk{
			{data: createdBody},
			{delay: 60 * time.Millisecond, data: realOutputBody},
		}},
		Header: http.Header{"X-Request-Id": []string{"rid-safe-placeholder"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Name:     "acc",
		Extra: map[string]any{
			openAIOAuthChatGPTSafeTokenPlaceholderExtraKey:                true,
			openAIOAuthChatGPTFirstTokenTimeoutPlaceholderEnabledExtraKey: true,
			openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey:      20,
		},
	}

	result, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, result.firstTokenMs)
	require.GreaterOrEqual(t, *result.firstTokenMs, 40)
	body := rec.Body.String()
	require.Contains(t, body, `"type":"response.created"`)
	require.Contains(t, body, `"type":"response.transport_progress.delta","delta":"in_progress"`)
	require.Contains(t, body, `"type":"response.output_text.delta","delta":"ok"`)
	require.Equal(t, 2, strings.Count(body, `"type":"response.transport_progress.delta","delta":"in_progress"`))
	require.Less(t,
		strings.Index(body, `"type":"response.transport_progress.delta","delta":"in_progress"`),
		strings.Index(body, `"type":"response.created"`),
	)
	require.Less(t,
		strings.Index(body, `"type":"response.created"`),
		strings.Index(body, `"type":"response.output_text.delta","delta":"ok"`),
	)
}

func TestOpenAIStreamingTimeoutPlaceholderSuppressesLaterSafeDuplicate(t *testing.T) {
	setGinTestMode()
	streamBody := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_timeout_first"}}`,
		"",
		`data: {"type":"response.output_text.delta","delta":"ok"}`,
		"",
		`data: {"type":"response.completed","response":{"id":"resp_timeout_first","usage":{"input_tokens":1,"output_tokens":1}}}`,
		"",
	}, "\n") + "\n"

	for _, tt := range []struct {
		name    string
		forward func(*OpenAIGatewayService, *gin.Context, *http.Response, *Account, time.Time) error
	}{
		{
			name: "converted",
			forward: func(svc *OpenAIGatewayService, c *gin.Context, resp *http.Response, account *Account, started time.Time) error {
				_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, started, "gpt-5.4", "gpt-5.4")
				return err
			},
		},
		{
			name: "passthrough",
			forward: func(svc *OpenAIGatewayService, c *gin.Context, resp *http.Response, account *Account, started time.Time) error {
				_, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, started, "gpt-5.4", "gpt-5.4")
				return err
			},
		},
	} {
		for _, accountCase := range []struct {
			name        string
			accountType string
			extra       map[string]any
		}{
			{
				name:        "oauth",
				accountType: AccountTypeOAuth,
				extra: map[string]any{
					openAIOAuthChatGPTSafeTokenPlaceholderExtraKey:                true,
					openAIOAuthChatGPTFirstTokenTimeoutPlaceholderEnabledExtraKey: true,
					openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey:      20,
				},
			},
			{
				name:        "api_key",
				accountType: AccountTypeAPIKey,
				extra: map[string]any{
					openAIAPIKeySafeTokenPlaceholderExtraKey:                true,
					openAIAPIKeyFirstTokenTimeoutPlaceholderEnabledExtraKey: true,
					openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey:      20,
				},
			},
		} {
			t.Run(tt.name+"/"+accountCase.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
				resp := &http.Response{
					StatusCode: http.StatusOK,
					Body: &delayedSSEChunkReadCloser{chunks: []delayedSSEChunk{{
						delay: 60 * time.Millisecond,
						data:  streamBody,
					}}},
					Header: http.Header{"X-Request-Id": []string{"rid-timeout-before-created"}},
				}
				account := &Account{
					ID:       1,
					Platform: PlatformOpenAI,
					Type:     accountCase.accountType,
					Extra:    accountCase.extra,
				}

				require.NoError(t, tt.forward(&OpenAIGatewayService{}, c, resp, account, time.Now()))
				body := rec.Body.String()
				require.Equal(t, 1, strings.Count(body, `"type":"response.transport_progress.delta","delta":"in_progress"`))
				require.Less(t,
					strings.Index(body, `"type":"response.transport_progress.delta"`),
					strings.Index(body, `"type":"response.created"`),
				)
			})
		}
	}
}

func TestOpenAIStreamingSafeTokenPlaceholderDisabledDoesNotInjectCompatibilityDelta(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_safe"}}`,
			"",
			`data: {"type":"response.output_text.delta","delta":"ok"}`,
			"",
			`data: {"type":"response.completed","response":{"id":"resp_safe","usage":{"input_tokens":1,"output_tokens":1}}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-safe-placeholder-disabled"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Name:     "acc",
		Extra:    map[string]any{},
	}

	result, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	body := rec.Body.String()
	require.Contains(t, body, `"type":"response.output_text.delta","delta":"ok"`)
	require.NotContains(t, body, `"type":"response.output_text.delta","delta":""`)
	require.NotContains(t, body, `"type":"response.transport_progress.delta"`)
}

func TestOpenAIStreamingFirstTokenTimeoutPlaceholderDoesNotSetFirstToken(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: &delayedSSEChunkReadCloser{chunks: []delayedSSEChunk{{
			delay: 250 * time.Millisecond,
			data: strings.Join([]string{
				"event: response.created",
				`data: {"type":"response.created","response":{"id":"resp_timeout"}}`,
				"",
				"event: response.in_progress",
				`data: {"type":"response.in_progress","response":{"id":"resp_timeout"}}`,
				"",
			}, "\n"),
		}}},
		Header: http.Header{"X-Request-Id": []string{"rid-timeout-placeholder"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Name:     "acc",
		Extra: map[string]any{
			openAIOAuthChatGPTFirstTokenTimeoutPlaceholderEnabledExtraKey: true,
			openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey:      200,
		},
	}

	result, err := svc.handleStreamingResponse(
		c.Request.Context(),
		resp,
		c,
		account,
		time.Now().Add(-time.Second),
		"gpt-5.4",
		"gpt-5.4",
	)
	require.Error(t, err)
	require.NotNil(t, result)
	require.Nil(t, result.firstTokenMs)
	require.Contains(t, rec.Body.String(), `"type":"response.transport_progress.delta","delta":"in_progress"`)
}

func TestOpenAIRequestFirstTokenTimeoutPlaceholderUsesRequestDeadlineBeforeUpstreamResponse(t *testing.T) {
	setGinTestMode()
	for _, tt := range []struct {
		name        string
		accountType string
		enabledKey  string
		msKey       string
	}{
		{
			name:        "oauth",
			accountType: AccountTypeOAuth,
			enabledKey:  openAIOAuthChatGPTFirstTokenTimeoutPlaceholderEnabledExtraKey,
			msKey:       openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey,
		},
		{
			name:        "apikey",
			accountType: AccountTypeAPIKey,
			enabledKey:  openAIAPIKeyFirstTokenTimeoutPlaceholderEnabledExtraKey,
			msKey:       openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc := &OpenAIGatewayService{}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			account := &Account{
				ID:       1,
				Platform: PlatformOpenAI,
				Type:     tt.accountType,
				Name:     "acc",
				Extra: map[string]any{
					tt.enabledKey: true,
					tt.msKey:      100,
				},
			}

			upstreamStarted := time.Now()
			resp, state, elapsed, err := svc.doOpenAIUpstreamWithFirstTokenTimeoutPlaceholder(
				c,
				account,
				"gpt-5.4",
				upstreamStarted,
				openAIRequestFirstTokenPlaceholderDialectResponses,
				func() (*http.Response, error) {
					time.Sleep(150 * time.Millisecond)
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader("")),
						Header:     http.Header{"X-Request-Id": []string{"rid-request-placeholder"}},
					}, nil
				},
			)

			require.NoError(t, err)
			require.NotNil(t, resp)
			require.True(t, state.Sent)
			require.False(t, state.UpstreamCommitted)
			require.GreaterOrEqual(t, elapsed, 100*time.Millisecond)
			require.Contains(t, rec.Body.String(), `"type":"response.transport_progress.delta"`)
			require.True(t, OpenAIRequestPlaceholderWritten(c))
			require.True(t, OpenAIRequestAllowsFailover(c, -1))
			require.False(t, IsResponseCommitted(c))
		})
	}
}

func TestOpenAIRequestFirstTokenTimeoutPlaceholderDoesNotUseIngressBudget(t *testing.T) {
	setGinTestMode()
	svc := &OpenAIGatewayService{}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	c.Request = c.Request.WithContext(context.WithValue(
		c.Request.Context(),
		ctxkey.RequestStartTime,
		time.Now().Add(-10*time.Second),
	))
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Extra: map[string]any{
			openAIOAuthChatGPTFirstTokenTimeoutPlaceholderEnabledExtraKey:      true,
			openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey:           3000,
			openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabledExtraKey: false,
		},
	}

	resp, state, _, err := svc.doOpenAIUpstreamWithFirstTokenTimeoutPlaceholder(
		c,
		account,
		"gpt-5.4",
		time.Now(),
		openAIRequestFirstTokenPlaceholderDialectResponses,
		func() (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		},
	)

	require.NoError(t, err)
	require.NotNil(t, resp)
	require.False(t, state.Sent)
	require.Empty(t, rec.Body.String())
	require.False(t, IsResponseCommitted(c))
}

func TestOpenAIHTTPFirstTokenPlaceholderTimerUsesExplicitStart(t *testing.T) {
	setGinTestMode()
	fallback := time.Now()
	ingressStart := fallback.Add(-time.Second)
	timer, timerCh, expired := openAIHTTPFirstTokenPlaceholderTimer(ingressStart, 500*time.Millisecond)
	require.Nil(t, timer)
	require.Nil(t, timerCh)
	require.True(t, expired)

	futureStart := fallback.Add(time.Second)
	timer, timerCh, expired = openAIHTTPFirstTokenPlaceholderTimer(futureStart, time.Hour)
	require.NotNil(t, timer)
	require.NotNil(t, timerCh)
	require.False(t, expired)
	require.True(t, timer.Stop())

	timer, timerCh, expired = openAIHTTPFirstTokenPlaceholderTimer(fallback, 0)
	require.Nil(t, timer)
	require.Nil(t, timerCh)
	require.False(t, expired)
}

func TestOpenAIHTTPPlaceholderIngressBudgetDoesNotChangeServiceTTFT(t *testing.T) {
	setGinTestMode()
	streamBody := strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"ok"}`,
		"",
		`data: {"type":"response.completed","response":{"id":"resp_ingress_budget","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
		"",
		"data: [DONE]",
		"",
	}, "\n")

	for _, tt := range []struct {
		name    string
		forward func(*OpenAIGatewayService, *gin.Context, *http.Response, *Account, time.Time) (*int, error)
	}{
		{
			name: "converted responses relay",
			forward: func(svc *OpenAIGatewayService, c *gin.Context, resp *http.Response, account *Account, started time.Time) (*int, error) {
				result, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, started, "gpt-5.4", "gpt-5.4")
				if result == nil {
					return nil, err
				}
				return result.firstTokenMs, err
			},
		},
		{
			name: "passthrough responses relay",
			forward: func(svc *OpenAIGatewayService, c *gin.Context, resp *http.Response, account *Account, started time.Time) (*int, error) {
				result, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, started, "gpt-5.4", "gpt-5.4")
				if result == nil {
					return nil, err
				}
				return result.firstTokenMs, err
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			c.Request = c.Request.WithContext(context.WithValue(
				c.Request.Context(),
				ctxkey.RequestStartTime,
				time.Now().Add(-10*time.Second),
			))
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body: &delayedSSEChunkReadCloser{chunks: []delayedSSEChunk{{
					delay: 40 * time.Millisecond,
					data:  streamBody,
				}}},
			}
			account := &Account{
				ID:       1,
				Platform: PlatformOpenAI,
				Type:     AccountTypeAPIKey,
				Extra: map[string]any{
					openAIAPIKeyFirstTokenTimeoutPlaceholderEnabledExtraKey:      true,
					openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey:           5000,
					openAIAPIKeyFirstTokenTimeoutPlaceholderGuardEnabledExtraKey: false,
				},
			}

			serviceStart := time.Now()
			firstTokenMS, err := tt.forward(&OpenAIGatewayService{}, c, resp, account, serviceStart)
			serviceElapsedMS := int(time.Since(serviceStart).Milliseconds())
			require.NoError(t, err)
			require.NotNil(t, firstTokenMS)
			require.GreaterOrEqual(t, *firstTokenMS, 20, "the placeholder must not become the local real TTFT")
			require.LessOrEqual(t, *firstTokenMS, serviceElapsedMS, "local TTFT must remain relative to the service start")
			require.Contains(t, rec.Body.String(), `"type":"response.output_text.delta"`)
			require.NotContains(t, rec.Body.String(), `"type":"response.transport_progress.delta"`)
		})
	}
}

func TestOpenAIStreamFirstTokenTimeoutPlaceholderDisabledForImagePoolAccount(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Name:     "image-pool",
		Credentials: map[string]any{
			"pool_mode":       true,
			"image_pool_mode": true,
		},
		Extra: map[string]any{
			openAIAPIKeyFirstTokenTimeoutPlaceholderEnabledExtraKey: true,
			openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey:      200,
		},
	}

	require.Zero(t, svc.openAIStreamFirstTokenTimeoutPlaceholderMs(account, "gpt-5.4"))
}

func TestOpenAIStreamRequiresGoPlaceholderCoordination(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{}}
	require.False(t, svc.OpenAIStreamRequiresGoPlaceholderCoordination(account, "gpt-5.4"))

	account.Extra[openAIAPIKeySafeTokenPlaceholderExtraKey] = true
	require.True(t, svc.OpenAIStreamRequiresGoPlaceholderCoordination(account, "gpt-5.4"))

	account.Extra[openAIAPIKeySafeTokenPlaceholderExtraKey] = false
	account.Extra[openAIAPIKeyFirstTokenTimeoutPlaceholderEnabledExtraKey] = true
	account.Extra[openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey] = 800
	account.Extra[openAIAPIKeyFirstTokenTimeoutPlaceholderGuardEnabledExtraKey] = false
	require.True(t, svc.OpenAIStreamRequiresGoPlaceholderCoordination(account, "gpt-5.4"))

	require.False(t, svc.OpenAIStreamRequiresGoPlaceholderCoordination(account, "gpt-image-1"))
}

func TestOpenAIStreamDataStartsRealOutput(t *testing.T) {
	require.False(t, openAIStreamDataStartsRealOutput(`{"type":"response.completed"}`, "response.completed"))
	require.False(t, openAIStreamDataStartsRealOutput(`{"type":"response.output_text.delta","delta":""}`, "response.output_text.delta"))
	require.False(t, openAIStreamDataStartsRealOutput(`{"type":"response.transport_progress.delta","delta":"in_progress"}`, "response.transport_progress.delta"))
	require.True(t, openAIStreamDataStartsRealOutput(`{"type":"response.output_text.delta","delta":"hello"}`, "response.output_text.delta"))
	require.True(t, openAIStreamDataStartsRealOutput(`{"type":"response.output_item.added","item":{"type":"function_call"}}`, "response.output_item.added"))
	require.False(t, openAIStreamDataStartsRealOutput(`{"item":{"type":"compaction"}}`, "response.output_item.added"))
	require.True(t, openAIStreamDataStartsRealOutput(`{"item":{"type":"compaction","encrypted_content":"opaque-state"}}`, "response.output_item.added"))
	require.True(t, openAIStreamDataStartsRealOutput(`{"item":{"type":"compaction","encrypted_content":"opaque-state"}}`, "response.output_item.done"))
}

func TestOpenAIStreamStructuralPreambleDoesNotCommitAttempt(t *testing.T) {
	require.False(t, openAIStreamDataStartsCoordinatedClientOutput(`{"type":"response.created"}`, "response.created"))
	require.False(t, openAIStreamDataStartsCoordinatedClientOutput(`{"type":"response.in_progress"}`, "response.in_progress"))
	require.False(t, openAIStreamDataStartsCoordinatedClientOutput(`{"type":"response.output_item.added","item":{"type":"message"}}`, "response.output_item.added"))
	require.False(t, openAIStreamDataStartsCoordinatedClientOutput(`{"type":"response.content_part.added"}`, "response.content_part.added"))
	require.False(t, openAIStreamDataStartsCoordinatedClientOutput(`{"type":"response.reasoning_summary_part.added"}`, "response.reasoning_summary_part.added"))
	require.False(t, openAIStreamDataStartsCoordinatedClientOutput(`{"type":"response.output_text.done","text":"ok"}`, "response.output_text.done"))
	require.False(t, openAIStreamDataStartsCoordinatedClientOutput(`{"type":"response.output_text.delta","delta":""}`, "response.output_text.delta"))
	require.False(t, openAIStreamDataStartsCoordinatedClientOutput(`{"type":"response.transport_progress.delta","delta":"in_progress"}`, "response.transport_progress.delta"))
	require.True(t, openAIStreamDataStartsCoordinatedClientOutput(`{"type":"response.output_item.added","item":{"type":"function_call"}}`, "response.output_item.added"))
	require.True(t, openAIStreamDataStartsCoordinatedClientOutput(`{"type":"response.output_text.delta","delta":"ok"}`, "response.output_text.delta"))
	require.True(t, openAIStreamDataStartsClientOutput(`{"type":"response.output_item.added","item":{"type":"message"}}`, "response.output_item.added"), "ordinary streams retain their legacy commitment semantics")
}

func TestOpenAIStreamDataStartsDownstreamTTFT(t *testing.T) {
	require.False(t, openAIStreamDataStartsDownstreamTTFT(`{"type":"response.output_item.added"}`))
	require.False(t, openAIStreamDataStartsDownstreamTTFT(`{"type":"response.content_part.added"}`))
	require.False(t, openAIStreamDataStartsDownstreamTTFT(`{"type":"response.output_text.delta","delta":""}`))
	require.False(t, openAIStreamDataStartsDownstreamTTFT(`{"type":"response.output_text.delta","delta":"hello"`), "a truncated frame cannot satisfy the downstream JSON parser")
	require.False(t, openAIStreamDataStartsDownstreamTTFT(`{"type":"response.output_text.delta","delta":"hello"}junk`), "trailing garbage cannot satisfy the downstream JSON parser")
	require.False(t, openAIStreamDataStartsDownstreamTTFT(`{"delta":"hello"}`), "an SSE event control line cannot replace the JSON type required by the downstream panel")
	require.True(t, openAIStreamDataStartsDownstreamTTFT(`{"type":"response.output_text.delta","delta":"hello"}`))
	require.True(t, openAIStreamDataStartsDownstreamTTFT(`{"type":"response.transport_progress.delta","delta":"in_progress"}`))
}

func TestOpenAIResponsesTimeoutPlaceholderSurvivesStructuralEvents(t *testing.T) {
	setGinTestMode()
	structuralBody := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_structural","model":"gpt-5.4","status":"in_progress","output":[]}}`,
		"",
		`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","status":"in_progress","content":[]}}`,
		"",
		`data: {"type":"response.content_part.added","output_index":0,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":""}}`,
		"",
	}, "\n") + "\n"
	realOutputBody := strings.Join([]string{
		`data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"ok"}`,
		"",
		`data: {"type":"response.completed","response":{"id":"resp_structural","object":"response","model":"gpt-5.4","status":"completed","output":[{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
		"",
		"data: [DONE]",
		"",
	}, "\n")

	for _, tt := range []struct {
		name    string
		forward func(*OpenAIGatewayService, *gin.Context, *http.Response, *Account, time.Time) (*int, error)
	}{
		{
			name: "converted responses relay",
			forward: func(svc *OpenAIGatewayService, c *gin.Context, resp *http.Response, account *Account, started time.Time) (*int, error) {
				result, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, started, "gpt-5.4", "gpt-5.4")
				if result == nil {
					return nil, err
				}
				return result.firstTokenMs, err
			},
		},
		{
			name: "passthrough responses relay",
			forward: func(svc *OpenAIGatewayService, c *gin.Context, resp *http.Response, account *Account, started time.Time) (*int, error) {
				result, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, started, "gpt-5.4", "gpt-5.4")
				if result == nil {
					return nil, err
				}
				return result.firstTokenMs, err
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			StartOpenAIPlaceholderCoordination(c, time.Now())
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body: &delayedSSEChunkReadCloser{chunks: []delayedSSEChunk{
					{data: structuralBody},
					{delay: 60 * time.Millisecond, data: realOutputBody},
				}},
			}
			account := &Account{
				ID:       1,
				Platform: PlatformOpenAI,
				Type:     AccountTypeAPIKey,
				Extra: map[string]any{
					openAIAPIKeyFirstTokenTimeoutPlaceholderEnabledExtraKey:      true,
					openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey:           20,
					openAIAPIKeyFirstTokenTimeoutPlaceholderGuardEnabledExtraKey: false,
				},
			}

			firstTokenMS, err := tt.forward(&OpenAIGatewayService{}, c, resp, account, time.Now())
			require.NoError(t, err)
			require.NotNil(t, firstTokenMS, "the protected local first-token metric must retain its structural-event behavior")
			body := rec.Body.String()
			placeholder := `"type":"response.transport_progress.delta","delta":"in_progress"`
			realDelta := `"type":"response.output_text.delta"`
			require.Equal(t, 1, strings.Count(body, placeholder))
			require.Less(t, strings.Index(body, placeholder), strings.Index(body, `"type":"response.content_part.added"`))
			require.Less(t, strings.Index(body, `"type":"response.content_part.added"`), strings.Index(body, realDelta))
		})
	}
}

func TestOpenAIResponsesRealDeltaCancelsTimeoutPlaceholder(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			`data: {"type":"response.created","response":{"id":"resp_fast"}}`,
			"",
			`data: {"type":"response.output_text.delta","delta":"ok"}`,
			"",
			`data: {"type":"response.completed","response":{"id":"resp_fast","usage":{"input_tokens":1,"output_tokens":1}}}`,
			"",
		}, "\n"))),
	}
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{
		openAIAPIKeySafeTokenPlaceholderExtraKey:                     true,
		openAIAPIKeyFirstTokenTimeoutPlaceholderEnabledExtraKey:      true,
		openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey:           200,
		openAIAPIKeyFirstTokenTimeoutPlaceholderGuardEnabledExtraKey: false,
	}}

	result, err := (&OpenAIGatewayService{}).handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 1, strings.Count(rec.Body.String(), `"type":"response.transport_progress.delta","delta":"in_progress"`))
}

func TestOpenAIResponsesSafeTokenPlaceholderTriggersDownstreamTTFTWithoutContentPollution(t *testing.T) {
	frame := openAIResponsesSafeTokenPlaceholderFrame("resp_compat")
	payload, ok := extractOpenAISSEDataLine(strings.TrimSpace(frame))
	require.True(t, ok)
	require.True(t, gjson.Valid(payload))

	eventType := gjson.Get(payload, "type").String()
	delta := gjson.Get(payload, "delta")
	compatibleDownstreamStartsFirstToken := strings.HasSuffix(eventType, ".delta") &&
		delta.Exists() && delta.String() != ""
	require.True(t, compatibleDownstreamStartsFirstToken)
	require.False(t, openAIStreamDataStartsRealOutput(payload, eventType))
	require.Empty(t, gjson.Get(payload, "item_id").String())
	require.False(t, gjson.Get(payload, "output_index").Exists())
	require.False(t, gjson.Get(payload, "content_index").Exists())
	require.False(t, gjson.Get(payload, "usage").Exists())

	var event apicompat.ResponsesStreamEvent
	require.NoError(t, json.Unmarshal([]byte(payload), &event))
	state := apicompat.NewResponsesEventToChatState()
	require.Empty(t, apicompat.ResponsesEventToChatChunks(&event, state))

	acc := apicompat.NewBufferedResponseAccumulator()
	acc.ProcessEvent(&event)
	require.False(t, acc.HasContent())
	require.Empty(t, acc.BuildOutput())

	output, rebuilt := reconstructResponseOutputFromSSE(frame)
	require.False(t, rebuilt)
	require.Nil(t, output)
}

func TestOpenAICommittedFirstTokenTimeoutPlaceholderRecordsPoolSoftCooldown(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Name:     "pool",
		Credentials: map[string]any{
			"pool_mode":                          true,
			"pool_soft_cooldown_error_threshold": 1,
		},
	}
	body := []byte(`{"error":{"message":"rate limited"}}`)

	svc.RecordOpenAIPoolFailureAfterCommittedResponse(
		context.Background(),
		account,
		http.StatusTooManyRequests,
		body,
		"gpt-5.4",
		"rate limited",
	)

	state := svc.OpenAIPoolSoftCooldownState(account.ID)
	require.True(t, state.Cooling)
	require.Equal(t, http.StatusTooManyRequests, state.StatusCode)
	require.Equal(t, "gpt-5.4", state.ProbeModel)
	require.Equal(t, "openai", state.ProbeKind)
	require.Equal(t, "rate limited", state.Reason)
}

func TestOpenAIStreamingResponseFailedBeforeOutputCapacityErrorReturnsFailover(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_1"}}`,
			"",
			"event: response.in_progress",
			`data: {"type":"response.in_progress","response":{"id":"resp_1"}}`,
			"",
			"event: response.failed",
			`data: {"type":"response.failed","error":{"message":"Selected model is at capacity. Please try a different model.","type":"invalid_request_error"}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-capacity-failed"}},
	}

	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, &Account{ID: 1, Platform: PlatformOpenAI, Name: "acc"}, time.Now(), "model", "model")
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
	require.Contains(t, string(failoverErr.ResponseBody), "Selected model is at capacity")
	require.False(t, c.Writer.Written())
	require.Empty(t, rec.Body.String())
}

func TestOpenAIStreamingPreambleOnlyMissingTerminalReturnsFailover(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_1"}}`,
			"",
			"event: response.in_progress",
			`data: {"type":"response.in_progress","response":{"id":"resp_1"}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-missing-terminal"}},
	}

	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, &Account{ID: 1, Platform: PlatformOpenAI, Name: "acc"}, time.Now(), "model", "model")
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	require.False(t, c.Writer.Written())
	require.Empty(t, rec.Body.String())
}

func TestOpenAIStreamingPreambleKeepaliveUsesDownstreamIdle(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   1,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	pr, pw := io.Pipe()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       pr,
		Header:     http.Header{},
	}

	go func() {
		defer func() { _ = pw.Close() }()
		_, _ = pw.Write([]byte("data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\"}}\n\n"))
		for i := 0; i < 6; i++ {
			time.Sleep(250 * time.Millisecond)
			_, _ = pw.Write([]byte("data: {\"type\":\"response.in_progress\",\"response\":{\"id\":\"resp_1\"}}\n\n"))
		}
		_, _ = pw.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":2}}}\n\n"))
	}()

	result, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, &Account{ID: 1, Platform: PlatformOpenAI, Name: "acc"}, time.Now(), "model", "model")
	_ = pr.Close()
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Contains(t, rec.Body.String(), ":\n\n")
	require.Contains(t, rec.Body.String(), "response.completed")
}

func TestOpenAIStreamingPolicyResponseFailedBeforeOutputPassesThrough(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_1"}}`,
			"",
			"event: response.failed",
			`data: {"type":"response.failed","error":{"type":"safety_error","message":"This request has been flagged for potentially high-risk cyber activity."}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-policy-failed"}},
	}

	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, &Account{ID: 1, Platform: PlatformOpenAI, Name: "acc"}, time.Now(), "model", "model")
	require.NoError(t, err)
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr))
	require.True(t, c.Writer.Written())
	require.Contains(t, rec.Body.String(), "response.failed")
	require.Contains(t, rec.Body.String(), "high-risk cyber activity")
}

func TestOpenAIStreamingClientDisconnectDrainsUpstreamUsage(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	c.Writer = &failingGinWriter{ResponseWriter: c.Writer, failAfter: 0}

	pr, pw := io.Pipe()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       pr,
		Header:     http.Header{},
	}

	go func() {
		defer func() { _ = pw.Close() }()
		_, _ = pw.Write([]byte("data: {\"type\":\"response.in_progress\",\"response\":{}}\n\n"))
		_, _ = pw.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":3,\"output_tokens\":5,\"input_tokens_details\":{\"cached_tokens\":1}}}}\n\n"))
	}()

	result, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, &Account{ID: 1}, time.Now(), "model", "model")
	_ = pr.Close()
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if result == nil || result.usage == nil {
		t.Fatalf("expected usage result")
	}
	require.Equal(t, "response.completed", result.terminalEventType)
	require.True(t, result.clientDisconnected)
	if result.usage.InputTokens != 3 || result.usage.OutputTokens != 5 || result.usage.CacheReadInputTokens != 1 {
		t.Fatalf("unexpected usage: %+v", *result.usage)
	}
	if strings.Contains(rec.Body.String(), "event: error") || strings.Contains(rec.Body.String(), "write_failed") {
		t.Fatalf("expected no injected SSE error event, got %q", rec.Body.String())
	}
}

func TestOpenAIStreamingMissingTerminalEventReturnsIncompleteError(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	pr, pw := io.Pipe()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       pr,
		Header:     http.Header{},
	}

	go func() {
		defer func() { _ = pw.Close() }()
		_, _ = pw.Write([]byte("data: {\"type\":\"response.output_item.added\",\"item\":{\"type\":\"message\"},\"output_index\":0}\n\n"))
	}()

	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, &Account{ID: 1}, time.Now(), "model", "model")
	_ = pr.Close()
	if err == nil || !strings.Contains(err.Error(), "missing terminal event") {
		t.Fatalf("expected missing terminal event error, got %v", err)
	}
}

func TestOpenAIStreamingPassthroughMissingTerminalEventReturnsIncompleteError(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			MaxLineSize: defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	pr, pw := io.Pipe()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       pr,
		Header:     http.Header{},
	}

	go func() {
		defer func() { _ = pw.Close() }()
		_, _ = pw.Write([]byte("data: {\"type\":\"response.output_item.added\",\"item\":{\"type\":\"message\"},\"output_index\":0}\n\n"))
	}()

	_, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, &Account{ID: 1}, time.Now(), "", "")
	_ = pr.Close()
	if err == nil || !strings.Contains(err.Error(), "missing terminal event") {
		t.Fatalf("expected missing terminal event error, got %v", err)
	}
}

func TestOpenAIStreamingPassthroughResponseFailedBeforeOutputReturnsFailover(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			MaxLineSize: defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_1"}}`,
			"",
			"event: response.failed",
			`data: {"type":"response.failed","error":{"message":"upstream processing failed"}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-passthrough-failed"}},
	}

	_, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, &Account{ID: 1, Platform: PlatformOpenAI, Name: "acc"}, time.Now(), "", "")
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
	require.Contains(t, string(failoverErr.ResponseBody), "upstream processing failed")
	require.False(t, c.Writer.Written())
	require.Empty(t, rec.Body.String())
}

func TestOpenAIPlaceholderKeepsFailedAttemptPreamblePrivate(t *testing.T) {
	setGinTestMode()
	streamBody := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_failed_attempt"}}`,
		"",
		`data: {"type":"response.output_item.added","item":{"id":"msg_failed_attempt","type":"message"}}`,
		"",
		`data: {"type":"response.content_part.added","part":{"type":"output_text","text":""}}`,
		"",
		`data: {"type":"response.failed","error":{"message":"upstream processing failed"}}`,
		"",
	}, "\n")

	for _, tt := range []struct {
		name    string
		forward func(*OpenAIGatewayService, *gin.Context, *http.Response, *Account) error
	}{
		{
			name: "native",
			forward: func(svc *OpenAIGatewayService, c *gin.Context, resp *http.Response, account *Account) error {
				_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.4", "gpt-5.4")
				return err
			},
		},
		{
			name: "passthrough",
			forward: func(svc *OpenAIGatewayService, c *gin.Context, resp *http.Response, account *Account) error {
				_, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.4", "gpt-5.4")
				return err
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			StartOpenAIPlaceholderCoordination(c, time.Now())
			require.True(t, writeOpenAIRequestFirstTokenTimeoutPlaceholder(c, time.Now(), "gpt-5.4", openAIRequestFirstTokenPlaceholderDialectResponses).Sent)
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(streamBody)),
				Header:     http.Header{"X-Request-Id": []string{"rid-failed-attempt"}},
			}
			account := &Account{ID: 1, Platform: PlatformOpenAI, Name: "acc"}

			err := tt.forward(&OpenAIGatewayService{}, c, resp, account)

			var failoverErr *UpstreamFailoverError
			require.ErrorAs(t, err, &failoverErr)
			require.NotContains(t, recorder.Body.String(), "resp_failed_attempt")
			require.NotContains(t, recorder.Body.String(), "msg_failed_attempt")
			require.Equal(t, 1, strings.Count(recorder.Body.String(), `"type":"response.transport_progress.delta"`))
			require.True(t, OpenAIRequestAllowsFailover(c, -1))
		})
	}
}

func TestOpenAIPlaceholderMaintainsOneResponsesStreamAcrossAccountFailover(t *testing.T) {
	setGinTestMode()
	failedStream := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_account_a"}}`,
		"",
		`data: {"type":"response.output_item.added","item":{"id":"msg_account_a","type":"message"}}`,
		"",
		`data: {"type":"response.failed","error":{"message":"upstream processing failed"}}`,
		"",
	}, "\n")
	successStream := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_account_b","model":"gpt-5.4"}}`,
		"",
		`data: {"type":"response.output_item.added","item":{"id":"msg_account_b","type":"message"}}`,
		"",
		`data: {"type":"response.content_part.added","part":{"type":"output_text","text":""}}`,
		"",
		`data: {"type":"response.output_text.delta","delta":"ok"}`,
		"",
		`data: {"type":"response.completed","response":{"id":"resp_account_b","model":"gpt-5.4","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
		"",
	}, "\n")

	for _, tt := range []struct {
		name    string
		forward func(*OpenAIGatewayService, *gin.Context, *http.Response, *Account) error
	}{
		{
			name: "native",
			forward: func(svc *OpenAIGatewayService, c *gin.Context, resp *http.Response, account *Account) error {
				_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.4", "gpt-5.4", true)
				return err
			},
		},
		{
			name: "passthrough",
			forward: func(svc *OpenAIGatewayService, c *gin.Context, resp *http.Response, account *Account) error {
				_, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.4", "gpt-5.4", true)
				return err
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			StartOpenAIPlaceholderCoordination(c, time.Now())
			require.True(t, writeOpenAIRequestFirstTokenTimeoutPlaceholder(c, time.Now(), "gpt-5.4", openAIRequestFirstTokenPlaceholderDialectResponses).Sent)
			svc := &OpenAIGatewayService{}

			firstErr := tt.forward(svc, c, &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(failedStream)),
				Header:     http.Header{"X-Request-Id": []string{"rid-account-a"}},
			}, &Account{ID: 1, Platform: PlatformOpenAI, Name: "account-a"})
			var failoverErr *UpstreamFailoverError
			require.ErrorAs(t, firstErr, &failoverErr)
			require.True(t, OpenAIRequestAllowsFailover(c, -1))

			secondErr := tt.forward(svc, c, &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(successStream)),
				Header:     http.Header{"X-Request-Id": []string{"rid-account-b"}},
			}, &Account{ID: 2, Platform: PlatformOpenAI, Name: "account-b"})
			require.NoError(t, secondErr)

			body := recorder.Body.String()
			require.Equal(t, 1, strings.Count(body, `"type":"response.transport_progress.delta"`))
			require.NotContains(t, body, "resp_account_a")
			require.NotContains(t, body, "msg_account_a")
			require.Contains(t, body, "resp_account_b")
			require.Contains(t, body, `"type":"response.output_text.delta","delta":"ok"`)
			require.Contains(t, body, `"type":"response.completed"`)
			require.True(t, OpenAIRequestUpstreamCommitted(c))
			require.False(t, OpenAIRequestAllowsFailover(c, -1))
		})
	}
}

func TestOpenAIStreamingPassthroughOAuthPreambleFlushWritesBeforeFailedEvent(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			MaxLineSize: defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_1"}}`,
			"",
			"event: response.failed",
			`data: {"type":"response.failed","error":{"message":"upstream processing failed"}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-passthrough-preamble-flush"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Name:     "acc",
		Extra: map[string]any{
			openAIOAuthChatGPTPreambleFlushExtraKey: true,
		},
	}

	_, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "", "")
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr))
	require.True(t, c.Writer.Written())
	require.Contains(t, rec.Body.String(), "response.created")
	require.Contains(t, rec.Body.String(), "response.failed")
}

func TestOpenAIStreamingPassthroughAPIKeyPreambleFlushWritesBeforeFailedEvent(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			MaxLineSize: defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_1"}}`,
			"",
			"event: response.failed",
			`data: {"type":"response.failed","error":{"message":"upstream processing failed"}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-passthrough-apikey-preamble-flush"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Name:     "acc",
		Extra: map[string]any{
			openAIAPIKeyPreambleFlushExtraKey: true,
		},
	}

	_, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "", "")
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr))
	require.True(t, c.Writer.Written())
	require.Contains(t, rec.Body.String(), "response.created")
	require.Contains(t, rec.Body.String(), "response.failed")
}

func TestOpenAIStreamingPassthroughOAuthSSECommentPreflushWritesBeforeFailedEvent(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			MaxLineSize: defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_1"}}`,
			"",
			"event: response.failed",
			`data: {"type":"response.failed","error":{"message":"upstream processing failed"}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-passthrough-oauth-comment-preflush"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Name:     "acc",
		Extra: map[string]any{
			openAIOAuthChatGPTSSECommentPreflushExtraKey: true,
		},
	}

	_, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "", "")
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr))
	require.True(t, c.Writer.Written())
	require.True(t, strings.HasPrefix(rec.Body.String(), ":\n\n"))
	require.Contains(t, rec.Body.String(), "response.failed")
}

func TestOpenAIStreamingPassthroughAPIKeySSECommentPreflushWritesBeforeFailedEvent(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			MaxLineSize: defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_1"}}`,
			"",
			"event: response.failed",
			`data: {"type":"response.failed","error":{"message":"upstream processing failed"}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-passthrough-apikey-comment-preflush"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Name:     "acc",
		Extra: map[string]any{
			openAIAPIKeySSECommentPreflushExtraKey: true,
		},
	}

	_, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "", "")
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr))
	require.True(t, c.Writer.Written())
	require.True(t, strings.HasPrefix(rec.Body.String(), ":\n\n"))
	require.Contains(t, rec.Body.String(), "response.failed")
}

func TestOpenAIStreamingPassthroughPreambleFlushDoesNotCountCreatedAsFirstToken(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			MaxLineSize: defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: response.created",
			`data: {"type":"response.created","response":{"id":"resp_pre"}}`,
			"",
			"event: response.in_progress",
			`data: {"type":"response.in_progress","response":{"id":"resp_pre"}}`,
			"",
		}, "\n"))),
		Header: http.Header{"X-Request-Id": []string{"rid-passthrough-preamble-ttft"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Name:     "acc",
		Extra: map[string]any{
			openAIOAuthChatGPTPreambleFlushExtraKey: true,
		},
	}

	result, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "", "")
	require.Error(t, err)
	require.NotNil(t, result)
	require.Nil(t, result.firstTokenMs)
	require.Contains(t, rec.Body.String(), `"type":"response.created"`)
}

func TestOpenAIStreamingPassthroughOAuthSafeTokenPlaceholderWritesTransportProgressAfterCreated(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			MaxLineSize: defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	createdBody := strings.Join([]string{
		"event: response.created",
		`data: {"type":"response.created","response":{"id":"resp_safe"}}`,
		"",
	}, "\n") + "\n"
	realOutputBody := strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"ok"}`,
		"",
		`data: {"type":"response.completed","response":{"id":"resp_safe","usage":{"input_tokens":1,"output_tokens":1}}}`,
		"",
	}, "\n") + "\n"
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: &delayedSSEChunkReadCloser{chunks: []delayedSSEChunk{
			{data: createdBody},
			{delay: 60 * time.Millisecond, data: realOutputBody},
		}},
		Header: http.Header{"X-Request-Id": []string{"rid-passthrough-safe-placeholder"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeOAuth,
		Name:     "acc",
		Extra: map[string]any{
			openAIOAuthChatGPTSafeTokenPlaceholderExtraKey:                true,
			openAIOAuthChatGPTFirstTokenTimeoutPlaceholderEnabledExtraKey: true,
			openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey:      20,
		},
	}

	result, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "", "")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, result.firstTokenMs)
	require.GreaterOrEqual(t, *result.firstTokenMs, 40)
	body := rec.Body.String()
	require.Contains(t, body, `"type":"response.created"`)
	require.Contains(t, body, `"type":"response.transport_progress.delta","delta":"in_progress"`)
	require.Contains(t, body, `"type":"response.output_text.delta","delta":"ok"`)
	require.Equal(t, 2, strings.Count(body, `"type":"response.transport_progress.delta","delta":"in_progress"`))
	require.Less(t,
		strings.Index(body, `"type":"response.transport_progress.delta","delta":"in_progress"`),
		strings.Index(body, `"type":"response.created"`),
	)
	require.Less(t,
		strings.Index(body, `"type":"response.created"`),
		strings.Index(body, `"type":"response.output_text.delta","delta":"ok"`),
	)
}

func TestOpenAIStreamingPassthroughFirstTokenTimeoutPlaceholderDoesNotSetFirstToken(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			MaxLineSize: defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: &delayedSSEChunkReadCloser{chunks: []delayedSSEChunk{{
			delay: 250 * time.Millisecond,
			data: strings.Join([]string{
				"event: response.created",
				`data: {"type":"response.created","response":{"id":"resp_timeout_passthrough"}}`,
				"",
				"event: response.in_progress",
				`data: {"type":"response.in_progress","response":{"id":"resp_timeout_passthrough"}}`,
				"",
			}, "\n"),
		}}},
		Header: http.Header{"X-Request-Id": []string{"rid-passthrough-timeout-placeholder"}},
	}
	account := &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Name:     "acc",
		Extra: map[string]any{
			openAIAPIKeyFirstTokenTimeoutPlaceholderEnabledExtraKey: true,
			openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey:      200,
		},
	}

	result, err := svc.handleStreamingResponsePassthrough(
		c.Request.Context(),
		resp,
		c,
		account,
		time.Now(),
		"",
		"",
	)
	require.Error(t, err)
	require.NotNil(t, result)
	require.Nil(t, result.firstTokenMs)
	require.Contains(t, rec.Body.String(), `"type":"response.transport_progress.delta","delta":"in_progress"`)
}

func TestOpenAIStreamingPassthroughResponseDoneWithoutDoneMarkerStillSucceeds(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			MaxLineSize: defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	pr, pw := io.Pipe()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       pr,
		Header:     http.Header{},
	}

	go func() {
		defer func() { _ = pw.Close() }()
		_, _ = pw.Write([]byte("data: {\"type\":\"response.done\",\"response\":{\"usage\":{\"input_tokens\":2,\"output_tokens\":3,\"input_tokens_details\":{\"cached_tokens\":1}}}}\n\n"))
	}()

	result, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, &Account{ID: 1}, time.Now(), "", "")
	_ = pr.Close()
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, result.usage)
	require.Equal(t, 2, result.usage.InputTokens)
	require.Equal(t, 3, result.usage.OutputTokens)
	require.Equal(t, 1, result.usage.CacheReadInputTokens)
	require.Equal(t, "response.done", result.terminalEventType)
	require.False(t, result.clientDisconnected)
}

func TestOpenAIStreamingPassthroughResponseIncompleteWithoutDoneMarkerStillSucceeds(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			MaxLineSize: defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	pr, pw := io.Pipe()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       pr,
		Header:     http.Header{},
	}

	go func() {
		defer func() { _ = pw.Close() }()
		_, _ = pw.Write([]byte("data: {\"type\":\"response.incomplete\",\"response\":{\"usage\":{\"input_tokens\":2,\"output_tokens\":3,\"input_tokens_details\":{\"cached_tokens\":1}}}}\n\n"))
	}()

	result, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, &Account{ID: 1}, time.Now(), "", "")
	_ = pr.Close()
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, result.usage)
	require.Equal(t, 2, result.usage.InputTokens)
	require.Equal(t, 3, result.usage.OutputTokens)
	require.Equal(t, 1, result.usage.CacheReadInputTokens)
	require.Equal(t, "response.incomplete", result.terminalEventType)
	require.False(t, result.clientDisconnected)
}

func TestOpenAIStreamingPassthroughDoneMarkerIsNotResponsesSuccess(t *testing.T) {
	setGinTestMode()
	svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize}}}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader("data: [DONE]\n\n")),
		Header:     http.Header{},
	}

	result, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, &Account{ID: 1}, time.Now(), "", "")
	require.EqualError(t, err, "stream usage incomplete: missing terminal event")
	require.NotNil(t, result)
	require.Equal(t, "response.failed", result.terminalEventType)
}

func TestOpenAIStreamingTooLong(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               64 * 1024,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	pr, pw := io.Pipe()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       pr,
		Header:     http.Header{},
	}

	go func() {
		defer func() { _ = pw.Close() }()
		// 写入超过 MaxLineSize 的单行数据，触发 ErrTooLong
		payload := "data: " + strings.Repeat("a", 128*1024) + "\n"
		_, _ = pw.Write([]byte(payload))
	}()

	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, &Account{ID: 2}, time.Now(), "model", "model")
	_ = pr.Close()

	if !errors.Is(err, bufio.ErrTooLong) {
		t.Fatalf("expected ErrTooLong, got %v", err)
	}
	if !strings.Contains(rec.Body.String(), "\"type\":\"response.failed\"") || !strings.Contains(rec.Body.String(), "response_too_large") {
		t.Fatalf("expected OpenAI-compatible error SSE event, got %q", rec.Body.String())
	}
}

func TestOpenAINonStreamingVendorContentTypeDoesNotExposeUpstreamIdentity(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Security: config.SecurityConfig{
			ResponseHeaders: config.ResponseHeaderConfig{Enabled: false},
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	body := []byte(`{"usage":{"input_tokens":1,"output_tokens":2,"input_tokens_details":{"cached_tokens":0}}}`)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"application/vnd.test+json"}},
	}

	_, err := svc.handleNonStreamingResponse(c.Request.Context(), resp, c, &Account{}, "model", "model")
	if err != nil {
		t.Fatalf("handleNonStreamingResponse error: %v", err)
	}

	require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
}

func TestOpenAINonStreamingContentTypeDefault(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Security: config.SecurityConfig{
			ResponseHeaders: config.ResponseHeaderConfig{Enabled: false},
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	body := []byte(`{"usage":{"input_tokens":1,"output_tokens":2,"input_tokens_details":{"cached_tokens":0}}}`)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader(body)),
		Header:     http.Header{},
	}

	_, err := svc.handleNonStreamingResponse(c.Request.Context(), resp, c, &Account{}, "model", "model")
	if err != nil {
		t.Fatalf("handleNonStreamingResponse error: %v", err)
	}

	if !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("expected default Content-Type, got %q", rec.Header().Get("Content-Type"))
	}
}

func TestOpenAINonStreamingNonJSON2xxReturnsFailover(t *testing.T) {
	setGinTestMode()
	svc := &OpenAIGatewayService{
		cfg: &config.Config{},
		settingService: NewSettingService(&openAIFastPolicyRepoStub{values: map[string]string{
			SettingKeyRiskControlEnabled: "true",
		}}, &config.Config{}),
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader("<html>captcha</html>")),
		Header:     http.Header{"Content-Type": []string{"text/html"}},
	}

	account := &Account{
		ID:       123,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Extra: map[string]any{
			"pool_mode_enabled": true,
		},
	}
	_, err := svc.handleNonStreamingResponse(c.Request.Context(), resp, c, account, "model", "model")
	if err == nil {
		t.Fatal("expected failover error")
	}
	var failoverErr *UpstreamFailoverError
	if !errors.As(err, &failoverErr) {
		t.Fatalf("expected UpstreamFailoverError, got %T %v", err, err)
	}
	if failoverErr.StatusCode != http.StatusOK {
		t.Fatalf("status code = %d, want 200", failoverErr.StatusCode)
	}
	if !failoverErr.RetryableOnSameAccount {
		t.Fatal("expected same-account retry before switching")
	}
}

func TestOpenAIStreamingHeadersOverride(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Security: config.SecurityConfig{
			ResponseHeaders: config.ResponseHeaderConfig{Enabled: false},
		},
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	pr, pw := io.Pipe()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       pr,
		Header: http.Header{
			"Cache-Control": []string{"upstream"},
			"X-Request-Id":  []string{"req-123"},
			"Content-Type":  []string{"application/custom"},
		},
	}

	go func() {
		defer func() { _ = pw.Close() }()
		_, _ = pw.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{}}\n\n"))
	}()

	_, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, &Account{ID: 1}, time.Now(), "model", "model")
	_ = pr.Close()
	if err != nil {
		t.Fatalf("handleStreamingResponse error: %v", err)
	}

	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("expected Cache-Control override, got %q", rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("expected Content-Type override, got %q", rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("X-Request-Id") != responseheaders.PublicRequestID("req-123") {
		t.Fatalf("expected X-Request-Id passthrough, got %q", rec.Header().Get("X-Request-Id"))
	}
}

func TestOpenAIStreamingReuseScannerBufferAndStillWorks(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			StreamDataIntervalTimeout: 0,
			StreamKeepaliveInterval:   0,
			MaxLineSize:               defaultMaxLineSize,
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	pr, pw := io.Pipe()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       pr,
		Header:     http.Header{},
	}

	go func() {
		defer func() { _ = pw.Close() }()
		_, _ = pw.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":2,\"input_tokens_details\":{\"cached_tokens\":3}}}}\n\n"))
	}()

	result, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, &Account{ID: 1}, time.Now(), "model", "model")
	_ = pr.Close()
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, result.usage)
	require.Equal(t, 1, result.usage.InputTokens)
	require.Equal(t, 2, result.usage.OutputTokens)
	require.Equal(t, 3, result.usage.CacheReadInputTokens)
	require.Equal(t, "response.completed", result.terminalEventType)
	require.False(t, result.clientDisconnected)
}

func TestOpenAIInvalidBaseURLWhenAllowlistDisabled(t *testing.T) {
	setGinTestMode()
	cfg := &config.Config{
		Security: config.SecurityConfig{
			URLAllowlist: config.URLAllowlistConfig{Enabled: false},
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	account := &Account{
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"base_url": "://invalid-url"},
	}

	_, err := svc.buildUpstreamRequest(c.Request.Context(), c, account, []byte("{}"), "token", false, "", false)
	if err == nil {
		t.Fatalf("expected error for invalid base_url when allowlist disabled")
	}
}

func TestOpenAIValidateUpstreamBaseURLDisabledRequiresHTTPS(t *testing.T) {
	cfg := &config.Config{
		Security: config.SecurityConfig{
			URLAllowlist: config.URLAllowlistConfig{Enabled: false},
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	if _, err := svc.validateUpstreamBaseURL("http://not-https.example.com"); err == nil {
		t.Fatalf("expected http to be rejected when allow_insecure_http is false")
	}
	normalized, err := svc.validateUpstreamBaseURL("https://example.com")
	if err != nil {
		t.Fatalf("expected https to be allowed when allowlist disabled, got %v", err)
	}
	if normalized != "https://example.com" {
		t.Fatalf("expected raw url passthrough, got %q", normalized)
	}
}

func TestOpenAIValidateUpstreamBaseURLDisabledAllowsHTTP(t *testing.T) {
	cfg := &config.Config{
		Security: config.SecurityConfig{
			URLAllowlist: config.URLAllowlistConfig{
				Enabled:           false,
				AllowInsecureHTTP: true,
			},
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	normalized, err := svc.validateUpstreamBaseURL("http://not-https.example.com")
	if err != nil {
		t.Fatalf("expected http allowed when allow_insecure_http is true, got %v", err)
	}
	if normalized != "http://not-https.example.com" {
		t.Fatalf("expected raw url passthrough, got %q", normalized)
	}
}

func TestOpenAIValidateUpstreamBaseURLEnabledEnforcesAllowlist(t *testing.T) {
	cfg := &config.Config{
		Security: config.SecurityConfig{
			URLAllowlist: config.URLAllowlistConfig{
				Enabled:       true,
				UpstreamHosts: []string{"example.com"},
			},
		},
	}
	svc := &OpenAIGatewayService{cfg: cfg}

	if _, err := svc.validateUpstreamBaseURL("https://example.com"); err != nil {
		t.Fatalf("expected allowlisted host to pass, got %v", err)
	}
	if _, err := svc.validateUpstreamBaseURL("https://evil.com"); err == nil {
		t.Fatalf("expected non-allowlisted host to fail")
	}
}

func TestOpenAIUpdateCodexUsageSnapshotFromHeaders(t *testing.T) {
	repo := &snapshotUpdateAccountRepo{updateExtraCalls: make(chan map[string]any, 1)}
	svc := &OpenAIGatewayService{accountRepo: repo}
	headers := http.Header{}
	headers.Set("x-codex-primary-used-percent", "12")
	headers.Set("x-codex-secondary-used-percent", "34")
	headers.Set("x-codex-primary-window-minutes", "300")
	headers.Set("x-codex-secondary-window-minutes", "10080")
	headers.Set("x-codex-primary-reset-after-seconds", "600")
	headers.Set("x-codex-secondary-reset-after-seconds", "86400")

	svc.UpdateCodexUsageSnapshotFromHeaders(context.Background(), 123, headers)

	select {
	case updates := <-repo.updateExtraCalls:
		require.Equal(t, 12.0, updates["codex_5h_used_percent"])
		require.Equal(t, 34.0, updates["codex_7d_used_percent"])
		require.Equal(t, 600, updates["codex_5h_reset_after_seconds"])
		require.Equal(t, 86400, updates["codex_7d_reset_after_seconds"])
	case <-time.After(2 * time.Second):
		t.Fatal("expected UpdateExtra to be called")
	}
}

func TestOpenAICodexUsedPercentFromHeadersShortLong(t *testing.T) {
	headers := http.Header{}
	headers.Set("x-codex-primary-used-percent", "12")
	headers.Set("x-codex-primary-window-minutes", "10080")
	headers.Set("x-codex-secondary-used-percent", "99")
	headers.Set("x-codex-secondary-window-minutes", "300")

	got, ok := openAICodexUsedPercentFromHeaders(headers, openAICodexAutoResetModeShort)
	require.True(t, ok)
	require.Equal(t, 99.0, got)

	got, ok = openAICodexUsedPercentFromHeaders(headers, openAICodexAutoResetModeLong)
	require.True(t, ok)
	require.Equal(t, 12.0, got)
}

func TestOpenAICodexAutoResetEligibleRequiresSelectedWindowFull(t *testing.T) {
	svc := &OpenAIGatewayService{}
	headers := http.Header{}
	headers.Set("x-codex-primary-used-percent", "100")
	headers.Set("x-codex-primary-window-minutes", "10080")
	headers.Set("x-codex-secondary-used-percent", "20")
	headers.Set("x-codex-secondary-window-minutes", "300")

	require.False(t, svc.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeShort, headers))
	require.True(t, svc.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeLong, headers))
	require.True(t, svc.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeBoth, headers))

	shortOnly := headers.Clone()
	shortOnly.Set("x-codex-primary-used-percent", "20")
	shortOnly.Set("x-codex-secondary-used-percent", "100")
	require.True(t, svc.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeBoth, shortOnly))

	neitherFull := headers.Clone()
	neitherFull.Set("x-codex-primary-used-percent", "20")
	neitherFull.Set("x-codex-secondary-used-percent", "99")
	require.False(t, svc.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeBoth, neitherFull))
}

func TestOpenAIResponsesRequestPathSuffix(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)

	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "exact v1 responses", path: "/v1/responses", want: ""},
		{name: "compact v1 responses", path: "/v1/responses/compact", want: "/compact"},
		{name: "compact alias responses", path: "/responses/compact/", want: "/compact"},
		{name: "nested suffix", path: "/openai/v1/responses/compact/detail", want: "/compact/detail"},
		{name: "unrelated path", path: "/v1/chat/completions", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c.Request = httptest.NewRequest(http.MethodPost, tt.path, nil)
			require.Equal(t, tt.want, openAIResponsesRequestPathSuffix(c))
		})
	}
}

func TestNormalizeOpenAICompactRequestBodyPreservesCurrentCodexPayloadFields(t *testing.T) {
	body := []byte(`{"model":"gpt-5.5","input":[{"type":"message","role":"user","content":"compact me"}],"instructions":"compact-test","tools":[{"type":"function","name":"shell"}],"parallel_tool_calls":true,"reasoning":{"effort":"high"},"text":{"verbosity":"low"},"previous_response_id":"resp_123","store":true,"stream":true,"prompt_cache_key":"cache_123"}`)

	normalized, changed, err := normalizeOpenAICompactRequestBody(body)

	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, "gpt-5.5", gjson.GetBytes(normalized, "model").String())
	require.True(t, gjson.GetBytes(normalized, "tools").Exists())
	require.True(t, gjson.GetBytes(normalized, "parallel_tool_calls").Bool())
	require.Equal(t, "high", gjson.GetBytes(normalized, "reasoning.effort").String())
	require.Equal(t, "low", gjson.GetBytes(normalized, "text.verbosity").String())
	require.Equal(t, "resp_123", gjson.GetBytes(normalized, "previous_response_id").String())
	require.False(t, gjson.GetBytes(normalized, "store").Exists())
	require.False(t, gjson.GetBytes(normalized, "stream").Exists())
	require.False(t, gjson.GetBytes(normalized, "prompt_cache_key").Exists())
}

func TestNormalizeOpenAICompactRequestBodyKeepsLiteToolsAndServiceTier(t *testing.T) {
	body := []byte(`{"model":"gpt-5.5","input":[{"type":"additional_tools","tools":[{"type":"function","name":"lookup"}]}],"parallel_tool_calls":false,"service_tier":"priority"}`)
	normalized, changed, err := normalizeOpenAICompactRequestBody(body)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, gjson.False, gjson.GetBytes(normalized, "parallel_tool_calls").Type)
	require.Equal(t, "priority", gjson.GetBytes(normalized, "service_tier").String())

	body = []byte(`{"model":"gpt-5.5","input":[{"type":"additional_tools","tools":[]}],"parallel_tool_calls":true}`)
	normalized, changed, err = normalizeOpenAICompactRequestBody(body)
	require.NoError(t, err)
	require.True(t, changed)
	require.False(t, gjson.GetBytes(normalized, "parallel_tool_calls").Exists())
}

func TestOpenAIBuildUpstreamRequestOpenAIPassthroughPreservesCompactPath(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses/compact", bytes.NewReader([]byte(`{"model":"gpt-5"}`)))
	c.Request.Header.Set("OpenAI-Beta", "responses=experimental")

	svc := &OpenAIGatewayService{}
	account := &Account{Type: AccountTypeOAuth}

	req, err := svc.buildUpstreamRequestOpenAIPassthrough(c.Request.Context(), c, account, []byte(`{"model":"gpt-5"}`), "token")
	require.NoError(t, err)
	require.Equal(t, chatgptCodexURL+"/compact", req.URL.String())
	require.Equal(t, "application/json", req.Header.Get("Accept"))
	require.Equal(t, codexCLIVersion, req.Header.Get("Version"))
	require.Empty(t, req.Header.Get("OpenAI-Beta"), "Codex OAuth HTTP must not synthesize the legacy responses beta header")
	require.NotEmpty(t, req.Header.Get("Session_Id"))
	require.Equal(t, HTTPUpstreamProfileOpenAI, HTTPUpstreamProfileFromContext(req.Context()))
}

func TestOpenAIBuildUpstreamRequestOpenAIPassthroughPreservesExplicitAPIKeyBetaHeader(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader([]byte(`{"model":"gpt-5"}`)))
	c.Request.Header.Set("OpenAI-Beta", "api-key-specific-beta")

	svc := &OpenAIGatewayService{cfg: &config.Config{
		Security: config.SecurityConfig{
			URLAllowlist: config.URLAllowlistConfig{Enabled: false},
		},
	}}
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}

	req, err := svc.buildUpstreamRequestOpenAIPassthrough(c.Request.Context(), c, account, []byte(`{"model":"gpt-5"}`), "token")
	require.NoError(t, err)
	require.Equal(t, "api-key-specific-beta", req.Header.Get("OpenAI-Beta"), "OAuth-only cleanup must not alter API-key passthrough headers")
}

func TestOpenAIBuildUpstreamRequestCompactForcesJSONAcceptForOAuth(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses/compact", bytes.NewReader([]byte(`{"model":"gpt-5"}`)))

	svc := &OpenAIGatewayService{}
	account := &Account{
		Type:        AccountTypeOAuth,
		Credentials: map[string]any{"chatgpt_account_id": "chatgpt-acc"},
	}

	req, err := svc.buildUpstreamRequest(c.Request.Context(), c, account, []byte(`{"model":"gpt-5"}`), "token", false, "", true)
	require.NoError(t, err)
	require.Equal(t, chatgptCodexURL+"/compact", req.URL.String())
	require.Equal(t, "application/json", req.Header.Get("Accept"))
	require.Equal(t, codexCLIVersion, req.Header.Get("Version"))
	require.Empty(t, req.Header.Get("OpenAI-Beta"), "Codex OAuth HTTP must not synthesize the legacy responses beta header")
	require.NotEmpty(t, req.Header.Get("Session_Id"))
	require.Equal(t, HTTPUpstreamProfileOpenAI, HTTPUpstreamProfileFromContext(req.Context()))
}

func TestOpenAIBuildUpstreamRequestOAuthMessagesBridgeUsesSessionOnly(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	body := []byte(`{"model":"gpt-5.5","prompt_cache_key":"anthropic-metadata-session-1","input":[{"type":"message","role":"developer","content":[{"type":"input_text","text":"<sub2api-claude-code-todo-guard>"}]},{"type":"message","role":"user","content":"hello"}]}`)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
	c.Request.Header.Set("OpenAI-Beta", "responses=experimental")
	c.Request.Header.Set("originator", "codex_cli_rs")

	svc := &OpenAIGatewayService{}
	account := &Account{
		Type:        AccountTypeOAuth,
		Credentials: map[string]any{"chatgpt_account_id": "chatgpt-acc"},
	}

	req, err := svc.buildUpstreamRequest(c.Request.Context(), c, account, body, "token", true, "anthropic-metadata-session-1", false)
	require.NoError(t, err)
	require.NotEmpty(t, req.Header.Get("Session_Id"))
	require.Empty(t, req.Header.Get("Conversation_Id"))
	require.Empty(t, req.Header.Get("OpenAI-Beta"))
	require.Empty(t, req.Header.Get("originator"))
}

func TestOpenAIBuildUpstreamRequestPreservesCompactPathForAPIKeyBaseURL(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/responses/compact", bytes.NewReader([]byte(`{"model":"gpt-5"}`)))

	svc := &OpenAIGatewayService{cfg: &config.Config{
		Security: config.SecurityConfig{
			URLAllowlist: config.URLAllowlistConfig{Enabled: false},
		},
	}}
	account := &Account{
		Type:        AccountTypeAPIKey,
		Platform:    PlatformOpenAI,
		Credentials: map[string]any{"base_url": "https://example.com/v1"},
	}

	req, err := svc.buildUpstreamRequest(c.Request.Context(), c, account, []byte(`{"model":"gpt-5"}`), "token", false, "", false)
	require.NoError(t, err)
	require.Equal(t, "https://example.com/v1/responses/compact", req.URL.String())
}

func TestOpenAIBuildUpstreamRequestOAuthOfficialClientOriginatorCompatibility(t *testing.T) {
	// This table covers the legacy pairing escape hatch. Canonical enforcement
	// is the process default and is exercised by the Edge/OAuth plan tests.
	t.Cleanup(func() { publishCodexIdentityRuntime("", "", "", true) })
	publishCodexIdentityRuntime("", "", "", false)

	setGinTestMode()

	// 上游要求 originator 与最终 User-Agent 首段配套：
	// originator 一律由最终 UA 推导；推导不出官方身份时整体回退默认 Codex CLI 身份。
	tests := []struct {
		name           string
		userAgent      string
		originator     string
		wantOriginator string
		wantUA         string
	}{
		{name: "official ua pairs originator", userAgent: "Codex Desktop/1.2.3", wantOriginator: "Codex Desktop", wantUA: "Codex Desktop/1.2.3"},
		{
			name:           "mismatched originator repaired from ua",
			userAgent:      "codex-tui/0.140.2 (Mac OS X 14.0; arm64) iTerm (codex-tui; 0.140.2)",
			originator:     "codex_cli_rs",
			wantOriginator: "codex-tui",
			wantUA:         "codex-tui/0.140.2 (Mac OS X 14.0; arm64) iTerm (codex-tui; 0.140.2)",
		},
		{name: "official originator without ua falls back to default identity", originator: "codex_vscode", wantOriginator: "codex_cli_rs", wantUA: codexCLIUserAgent},
		{name: "third-party ua masked to default identity", userAgent: "luna/1.2.0", wantOriginator: "codex_cli_rs", wantUA: codexCLIUserAgent},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader([]byte(`{"model":"gpt-5"}`)))
			if tt.userAgent != "" {
				c.Request.Header.Set("User-Agent", tt.userAgent)
			}
			if tt.originator != "" {
				c.Request.Header.Set("originator", tt.originator)
			}

			svc := &OpenAIGatewayService{}
			account := &Account{
				Type:        AccountTypeOAuth,
				Credentials: map[string]any{"chatgpt_account_id": "chatgpt-acc"},
			}

			isCodexCLI := openai.IsCodexOfficialClientByHeaders(c.GetHeader("User-Agent"), c.GetHeader("originator"))
			req, err := svc.buildUpstreamRequest(c.Request.Context(), c, account, []byte(`{"model":"gpt-5"}`), "token", false, "", isCodexCLI)
			require.NoError(t, err)
			require.Equal(t, tt.wantOriginator, req.Header.Get("originator"))
			require.Equal(t, tt.wantUA, req.Header.Get("User-Agent"))
		})
	}
}

// ==================== P1-08 修复：model 替换性能优化测试 ====================

// ==================== P1-08 修复：model 替换性能优化测试 =============
func TestReplaceModelInSSELine(t *testing.T) {
	svc := &OpenAIGatewayService{}

	tests := []struct {
		name     string
		line     string
		from     string
		to       string
		expected string
	}{
		{
			name:     "顶层 model 字段替换",
			line:     `data: {"id":"chatcmpl-123","model":"gpt-4o","choices":[]}`,
			from:     "gpt-4o",
			to:       "my-custom-model",
			expected: `data: {"id":"chatcmpl-123","model":"my-custom-model","choices":[]}`,
		},
		{
			name:     "嵌套 response.model 替换",
			line:     `data: {"type":"response","response":{"id":"resp-1","model":"gpt-4o","output":[]}}`,
			from:     "gpt-4o",
			to:       "my-model",
			expected: `data: {"type":"response","response":{"id":"resp-1","model":"my-model","output":[]}}`,
		},
		{
			name:     "model 不匹配时不替换",
			line:     `data: {"id":"chatcmpl-123","model":"gpt-3.5-turbo","choices":[]}`,
			from:     "gpt-4o",
			to:       "my-model",
			expected: `data: {"id":"chatcmpl-123","model":"gpt-3.5-turbo","choices":[]}`,
		},
		{
			name:     "无 model 字段时不替换",
			line:     `data: {"id":"chatcmpl-123","choices":[]}`,
			from:     "gpt-4o",
			to:       "my-model",
			expected: `data: {"id":"chatcmpl-123","choices":[]}`,
		},
		{
			name:     "空 data 行",
			line:     `data: `,
			from:     "gpt-4o",
			to:       "my-model",
			expected: `data: `,
		},
		{
			name:     "[DONE] 行",
			line:     `data: [DONE]`,
			from:     "gpt-4o",
			to:       "my-model",
			expected: `data: [DONE]`,
		},
		{
			name:     "非 data: 前缀行",
			line:     `event: message`,
			from:     "gpt-4o",
			to:       "my-model",
			expected: `event: message`,
		},
		{
			name:     "非法 JSON 不替换",
			line:     `data: {invalid json}`,
			from:     "gpt-4o",
			to:       "my-model",
			expected: `data: {invalid json}`,
		},
		{
			name:     "无空格 data: 格式",
			line:     `data:{"id":"x","model":"gpt-4o"}`,
			from:     "gpt-4o",
			to:       "my-model",
			expected: `data: {"id":"x","model":"my-model"}`,
		},
		{
			name:     "model 名含特殊字符",
			line:     `data: {"model":"org/model-v2.1-beta"}`,
			from:     "org/model-v2.1-beta",
			to:       "custom/alias",
			expected: `data: {"model":"custom/alias"}`,
		},
		{
			name:     "空行",
			line:     "",
			from:     "gpt-4o",
			to:       "my-model",
			expected: "",
		},
		{
			name:     "保持其他字段不变",
			line:     `data: {"id":"abc","object":"chat.completion.chunk","model":"gpt-4o","created":1234567890,"choices":[{"index":0,"delta":{"content":"hi"}}]}`,
			from:     "gpt-4o",
			to:       "alias",
			expected: `data: {"id":"abc","object":"chat.completion.chunk","model":"alias","created":1234567890,"choices":[{"index":0,"delta":{"content":"hi"}}]}`,
		},
		{
			name:     "顶层优先于嵌套：同时存在两个 model",
			line:     `data: {"model":"gpt-4o","response":{"model":"gpt-4o"}}`,
			from:     "gpt-4o",
			to:       "replaced",
			expected: `data: {"model":"replaced","response":{"model":"gpt-4o"}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := svc.replaceModelInSSELine(tt.line, tt.from, tt.to)
			require.Equal(t, tt.expected, got)
		})
	}
}

func TestReplaceModelInSSEBody(t *testing.T) {
	svc := &OpenAIGatewayService{}

	tests := []struct {
		name     string
		body     string
		from     string
		to       string
		expected string
	}{
		{
			name:     "多行 SSE body 替换",
			body:     "data: {\"model\":\"gpt-4o\",\"choices\":[]}\n\ndata: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n",
			from:     "gpt-4o",
			to:       "alias",
			expected: "data: {\"model\":\"alias\",\"choices\":[]}\n\ndata: {\"model\":\"alias\",\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n",
		},
		{
			name:     "无需替换的 body",
			body:     "data: {\"model\":\"gpt-3.5-turbo\"}\n\ndata: [DONE]\n",
			from:     "gpt-4o",
			to:       "alias",
			expected: "data: {\"model\":\"gpt-3.5-turbo\"}\n\ndata: [DONE]\n",
		},
		{
			name:     "混合 event 和 data 行",
			body:     "event: message\ndata: {\"model\":\"gpt-4o\"}\n\n",
			from:     "gpt-4o",
			to:       "alias",
			expected: "event: message\ndata: {\"model\":\"alias\"}\n\n",
		},
		{
			name:     "空 body",
			body:     "",
			from:     "gpt-4o",
			to:       "alias",
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := svc.replaceModelInSSEBody(tt.body, tt.from, tt.to)
			require.Equal(t, tt.expected, got)
		})
	}
}

func TestReplaceModelInResponseBody(t *testing.T) {
	svc := &OpenAIGatewayService{}

	tests := []struct {
		name     string
		body     string
		from     string
		to       string
		expected string
	}{
		{
			name:     "替换顶层 model",
			body:     `{"id":"chatcmpl-123","model":"gpt-4o","choices":[]}`,
			from:     "gpt-4o",
			to:       "alias",
			expected: `{"id":"chatcmpl-123","model":"alias","choices":[]}`,
		},
		{
			name:     "model 不匹配不替换",
			body:     `{"id":"chatcmpl-123","model":"gpt-3.5-turbo","choices":[]}`,
			from:     "gpt-4o",
			to:       "alias",
			expected: `{"id":"chatcmpl-123","model":"gpt-3.5-turbo","choices":[]}`,
		},
		{
			name:     "无 model 字段不替换",
			body:     `{"id":"chatcmpl-123","choices":[]}`,
			from:     "gpt-4o",
			to:       "alias",
			expected: `{"id":"chatcmpl-123","choices":[]}`,
		},
		{
			name:     "非法 JSON 返回原值",
			body:     `not json`,
			from:     "gpt-4o",
			to:       "alias",
			expected: `not json`,
		},
		{
			name:     "空 body 返回原值",
			body:     ``,
			from:     "gpt-4o",
			to:       "alias",
			expected: ``,
		},
		{
			name:     "保持嵌套结构不变",
			body:     `{"model":"gpt-4o","usage":{"prompt_tokens":10,"completion_tokens":20},"choices":[{"message":{"role":"assistant","content":"hello"}}]}`,
			from:     "gpt-4o",
			to:       "alias",
			expected: `{"model":"alias","usage":{"prompt_tokens":10,"completion_tokens":20},"choices":[{"message":{"role":"assistant","content":"hello"}}]}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := svc.replaceModelInResponseBody([]byte(tt.body), tt.from, tt.to)
			require.Equal(t, tt.expected, string(got))
		})
	}
}

func TestExtractOpenAISSEDataLine(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		wantData string
		wantOK   bool
	}{
		{name: "标准格式", line: `data: {"type":"x"}`, wantData: `{"type":"x"}`, wantOK: true},
		{name: "无空格格式", line: `data:{"type":"x"}`, wantData: `{"type":"x"}`, wantOK: true},
		{name: "纯空数据", line: `data:   `, wantData: ``, wantOK: true},
		{name: "非 data 行", line: `event: message`, wantData: ``, wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := extractOpenAISSEDataLine(tt.line)
			require.Equal(t, tt.wantOK, ok)
			require.Equal(t, tt.wantData, got)
		})
	}
}

func TestParseSSEUsage_SelectiveParsing(t *testing.T) {
	svc := &OpenAIGatewayService{}
	usage := &OpenAIUsage{InputTokens: 9, OutputTokens: 8, CacheReadInputTokens: 7}

	// 非 completed 事件，不应覆盖 usage
	svc.parseSSEUsage(`{"type":"response.in_progress","response":{"usage":{"input_tokens":1,"output_tokens":2}}}`, usage)
	require.Equal(t, 9, usage.InputTokens)
	require.Equal(t, 8, usage.OutputTokens)
	require.Equal(t, 7, usage.CacheReadInputTokens)

	// completed 事件，应提取 usage
	svc.parseSSEUsage(`{"type":"response.completed","response":{"usage":{"input_tokens":3,"output_tokens":5,"input_tokens_details":{"cached_tokens":2}}}}`, usage)
	require.Equal(t, 3, usage.InputTokens)
	require.Equal(t, 5, usage.OutputTokens)
	require.Equal(t, 2, usage.CacheReadInputTokens)

	// done 事件同样可能携带最终 usage
	svc.parseSSEUsage(`{"type":"response.done","response":{"usage":{"input_tokens":13,"output_tokens":15,"input_tokens_details":{"cached_tokens":4}}}}`, usage)
	require.Equal(t, 13, usage.InputTokens)
	require.Equal(t, 15, usage.OutputTokens)
	require.Equal(t, 4, usage.CacheReadInputTokens)

	// failed 事件在部分上游路径也会携带已消耗 usage，应与 WS/passthrough 保持一致
	svc.parseSSEUsage(`{"type":"response.failed","response":{"usage":{"input_tokens":17,"output_tokens":19,"input_tokens_details":{"cached_tokens":6}}}}`, usage)
	require.Equal(t, 17, usage.InputTokens)
	require.Equal(t, 19, usage.OutputTokens)
	require.Equal(t, 6, usage.CacheReadInputTokens)

	svc.parseSSEUsage(`{"type":"response.completed","response":{"usage":{"prompt_tokens":21,"completion_tokens":8,"prompt_tokens_details":{"cached_tokens":6}}}}`, usage)
	require.Equal(t, 21, usage.InputTokens)
	require.Equal(t, 8, usage.OutputTokens)
	require.Equal(t, 6, usage.CacheReadInputTokens)
}

func TestExtractOpenAIUsageFromJSONBytes_AcceptsResponseAndChatUsageShapes(t *testing.T) {
	usage, ok := extractOpenAIUsageFromJSONBytes([]byte(`{"id":"resp_1","usage":{"input_tokens":3,"output_tokens":5,"input_tokens_details":{"cached_tokens":2,"image_tokens":1}}}`))
	require.True(t, ok)
	require.Equal(t, 3, usage.InputTokens)
	require.Equal(t, 1, usage.ImageInputTokens)
	require.Equal(t, 5, usage.OutputTokens)
	require.Equal(t, 2, usage.CacheReadInputTokens)

	usage, ok = extractOpenAIUsageFromJSONBytes([]byte(`{"type":"response.completed","response":{"usage":{"prompt_tokens":13,"completion_tokens":7,"prompt_tokens_details":{"cached_tokens":4,"image_tokens":6}}}}`))
	require.True(t, ok)
	require.Equal(t, 13, usage.InputTokens)
	require.Equal(t, 6, usage.ImageInputTokens)
	require.Equal(t, 7, usage.OutputTokens)
	require.Equal(t, 4, usage.CacheReadInputTokens)
}

func TestParseSSEUsage_ParsesImageInputTokens(t *testing.T) {
	usage := &OpenAIUsage{}
	(&OpenAIGatewayService{}).parseSSEUsage(
		`{"type":"response.completed","response":{"usage":{"input_tokens":11,"output_tokens":2,"input_tokens_details":{"image_tokens":7}}}}`,
		usage,
	)
	require.Equal(t, 11, usage.InputTokens)
	require.Equal(t, 7, usage.ImageInputTokens)
}

func TestExtractCodexFinalResponse_SampleReplay(t *testing.T) {
	body := strings.Join([]string{
		`event: message`,
		`data: {"type":"response.in_progress","response":{"id":"resp_1"}}`,
		`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-4o","usage":{"input_tokens":11,"output_tokens":22,"input_tokens_details":{"cached_tokens":3}}}}`,
		`data: [DONE]`,
	}, "\n")

	finalResp, ok := extractCodexFinalResponse(body)
	require.True(t, ok)
	require.Contains(t, string(finalResp), `"id":"resp_1"`)
	require.Contains(t, string(finalResp), `"input_tokens":11`)
}

func TestHandleSSEToJSON_CompletedEventReturnsJSON(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	svc := &OpenAIGatewayService{
		cfg: &config.Config{},
		settingService: NewSettingService(&openAIFastPolicyRepoStub{values: map[string]string{
			SettingKeyRiskControlEnabled: "true",
		}}, &config.Config{}),
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}
	body := []byte(strings.Join([]string{
		`data: {"type":"response.in_progress","response":{"id":"resp_2"}}`,
		`data: {"type":"response.completed","response":{"id":"resp_2","model":"gpt-4o","usage":{"input_tokens":7,"output_tokens":9,"input_tokens_details":{"cached_tokens":1}}}}`,
		`data: [DONE]`,
	}, "\n"))

	usage, err := svc.handleSSEToJSON(context.Background(), resp, c, &Account{ID: 1, Platform: PlatformOpenAI}, body, "gpt-4o", "gpt-4o")
	require.NoError(t, err)
	require.NotNil(t, usage)
	require.Equal(t, 7, usage.InputTokens)
	require.Equal(t, 9, usage.OutputTokens)
	require.Equal(t, 1, usage.CacheReadInputTokens)
	// Header 可能由上游 Content-Type 透传；关键是 body 已转换为最终 JSON 响应。
	require.NotContains(t, rec.Body.String(), "event:")
	require.Contains(t, rec.Body.String(), `"id":"resp_2"`)
	require.NotContains(t, rec.Body.String(), "data:")
}

func TestHandleNonStreamingResponse_APIKeyFallsBackToSSEBodyWhenContentTypeIsWrong(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			`data: {"type":"response.output_text.delta","delta":"hel"}`,
			`data: {"type":"response.output_text.delta","delta":"lo"}`,
			`data: {"type":"response.completed","response":{"id":"resp_api_key_sse","object":"response","model":"gpt-5.4","status":"completed","output":[],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}}`,
			`data: [DONE]`,
		}, "\n"))),
	}
	account := &Account{ID: 1, Type: AccountTypeAPIKey}

	result, err := svc.handleNonStreamingResponse(context.Background(), resp, c, account, "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 3, result.InputTokens)
	require.Equal(t, 2, result.OutputTokens)
	require.NotContains(t, rec.Body.String(), "data:")
	require.Equal(t, "resp_api_key_sse", gjson.Get(rec.Body.String(), "id").String())
	require.Equal(t, "hello", gjson.Get(rec.Body.String(), "output.0.content.0.text").String())
}

func TestHandleNonStreamingResponse_JSONWithDataTextIsNotSSE(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	body := `{"id":"resp_json","object":"response","model":"gpt-5.4","output":[{"type":"message","content":[{"type":"output_text","text":"literal data: marker should stay JSON"}]}],"usage":{"input_tokens":11,"output_tokens":7,"input_tokens_details":{"cached_tokens":5}}}`
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
	account := &Account{ID: 1, Type: AccountTypeOAuth}

	result, err := svc.handleNonStreamingResponse(context.Background(), resp, c, account, "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 11, result.InputTokens)
	require.Equal(t, 7, result.OutputTokens)
	require.Equal(t, 5, result.CacheReadInputTokens)
	require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	require.Equal(t, "resp_json", gjson.Get(rec.Body.String(), "id").String())
	require.Equal(t, "literal data: marker should stay JSON", gjson.Get(rec.Body.String(), "output.0.content.0.text").String())
}

func TestOpenAINonStreamingJSONWithSSEHeaderPreservesUsage(t *testing.T) {
	setGinTestMode()
	for _, passthrough := range []bool{false, true} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		body := `{"object":"response","id":"resp_test","status":"completed","usage":{"input_tokens":11,"output_tokens":7,"input_tokens_details":{"cached_tokens":5}}}`
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream; charset=utf-8"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}
		svc := &OpenAIGatewayService{cfg: &config.Config{}}
		account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
		var usage *OpenAIUsage
		if passthrough {
			result, err := svc.handleNonStreamingResponsePassthrough(c.Request.Context(), resp, c, account, "test-model", "test-model")
			require.NoError(t, err)
			usage = result.OpenAIUsage
		} else {
			result, err := svc.handleNonStreamingResponse(c.Request.Context(), resp, c, account, "test-model", "test-model")
			require.NoError(t, err)
			usage = result.OpenAIUsage
		}
		require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		require.Equal(t, 11, usage.InputTokens)
		require.Equal(t, 7, usage.OutputTokens)
		require.Equal(t, 5, usage.CacheReadInputTokens)
	}
}

func TestHandleSSEToJSON_ReconstructsImageGenerationOutputItemDone(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}
	body := []byte(strings.Join([]string{
		`data: {"type":"response.output_item.done","item":{"id":"ig_123","type":"image_generation_call","result":"aGVsbG8=","revised_prompt":"draw a cat","output_format":"png"}}`,
		`data: {"type":"response.completed","response":{"id":"resp_img","model":"gpt-5.4","output":[],"usage":{"input_tokens":7,"output_tokens":9,"output_tokens_details":{"image_tokens":4}}}}`,
		`data: [DONE]`,
	}, "\n"))

	usage, err := svc.handleSSEToJSON(context.Background(), resp, c, &Account{ID: 1, Platform: PlatformOpenAI}, body, "gpt-5.4", "gpt-5.4")
	require.NoError(t, err)
	require.NotNil(t, usage)
	require.Equal(t, 4, usage.ImageOutputTokens)
	require.NotContains(t, rec.Body.String(), "data:")
	require.Equal(t, "image_generation_call", gjson.Get(rec.Body.String(), "output.0.type").String())
	require.Equal(t, "aGVsbG8=", gjson.Get(rec.Body.String(), "output.0.result").String())
	require.Equal(t, "draw a cat", gjson.Get(rec.Body.String(), "output.0.revised_prompt").String())
}

func TestHandleSSEToJSON_NoTerminalResponseReturnsProtocolError(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}
	body := []byte(strings.Join([]string{
		`data: {"type":"response.in_progress","response":{"id":"resp_3"}}`,
		`data: [DONE]`,
	}, "\n"))

	result, err := svc.handleSSEToJSON(context.Background(), resp, c, &Account{ID: 1, Platform: PlatformOpenAI}, body, "gpt-4o", "gpt-4o")
	require.Error(t, err)
	require.Nil(t, result)
	require.Equal(t, http.StatusBadGateway, rec.Code)
	require.Contains(t, rec.Body.String(), safeUpstreamErrorMessage)
	require.NotContains(t, rec.Body.String(), "resp_3")
}

func TestHandleSSEToJSON_IncompleteReturnsJSONAndNeutralTerminal(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}}
	body := []byte(strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"partial"}`,
		`data: {"type":"response.incomplete","response":{"id":"resp_incomplete","status":"incomplete","output":[],"usage":{"input_tokens":5,"output_tokens":2}}}`,
		`data: [DONE]`,
	}, "\n"))

	result, err := svc.handleSSEToJSON(context.Background(), resp, c, &Account{ID: 1, Platform: PlatformOpenAI}, body, "gpt-4o", "gpt-4o")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, "response.incomplete", result.terminalEventType)
	require.Equal(t, 5, result.InputTokens)
	require.Equal(t, 2, result.OutputTokens)
	require.Equal(t, "resp_incomplete", gjson.Get(rec.Body.String(), "id").String())
	require.NotContains(t, rec.Body.String(), "data:")
}

func TestHandleSSEToJSON_ResponseFailedReturnsProtocolError(t *testing.T) {
	setGinTestMode()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)

	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}
	body := []byte(strings.Join([]string{
		`data: {"type":"response.failed","error":{"message":"upstream rejected request"}}`,
		`data: [DONE]`,
	}, "\n"))

	usage, err := svc.handleSSEToJSON(context.Background(), resp, c, &Account{ID: 1, Platform: PlatformOpenAI}, body, "gpt-4o", "gpt-4o")
	require.Nil(t, usage)
	require.Error(t, err)
	require.Equal(t, http.StatusBadGateway, rec.Code)
	require.Contains(t, rec.Body.String(), "Upstream request failed")
	require.NotContains(t, rec.Body.String(), "upstream rejected request")
	require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
}

func TestOpenAICompatSSEFrameParserResetsEventTypeAtFrameBoundary(t *testing.T) {
	var parser openAICompatSSEFrameParser

	frame, ok := parser.AddLine("event: response.created")
	require.False(t, ok)
	require.Empty(t, frame)

	frame, ok = parser.AddLine(`data: {"response":{"id":"resp_1"}}`)
	require.False(t, ok)
	require.Empty(t, frame)

	frame, ok = parser.AddLine("")
	require.True(t, ok)
	require.Equal(t, "response.created", frame.EventType)
	require.JSONEq(t, `{"response":{"id":"resp_1"}}`, frame.Data)

	frame, ok = parser.AddLine(`data: {"delta":"ok"}`)
	require.False(t, ok)
	require.Empty(t, frame.EventType)

	frame, ok = parser.AddLine("")
	require.True(t, ok)
	require.Empty(t, frame.EventType)
	require.JSONEq(t, `{"delta":"ok"}`, frame.Data)
}

func TestOpenAIResponseTerminalAllowsSuccessSideEffects(t *testing.T) {
	tests := []struct {
		name         string
		stream       bool
		terminalType string
		want         bool
	}{
		{name: "stream completed", stream: true, terminalType: "response.completed", want: true},
		{name: "stream done", stream: true, terminalType: "response.done", want: true},
		{name: "stream incomplete", stream: true, terminalType: "response.incomplete", want: false},
		{name: "non-stream incomplete", terminalType: "response.incomplete", want: false},
		{name: "stream cancelled", stream: true, terminalType: "response.cancelled", want: false},
		{name: "failed", terminalType: "response.failed", want: false},
		{name: "legacy non-stream success", terminalType: "", want: true},
		{name: "missing stream terminal", stream: true, terminalType: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, openAIResponseTerminalAllowsSuccessSideEffects(tt.stream, tt.terminalType))
		})
	}
}
