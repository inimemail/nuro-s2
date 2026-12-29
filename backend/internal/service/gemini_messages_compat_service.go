package service

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	mathrand "math/rand"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/gemini"
	"github.com/Wei-Shaw/sub2api/internal/pkg/geminicli"
	"github.com/Wei-Shaw/sub2api/internal/pkg/googleapi"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const geminiStickySessionTTL = time.Hour

const (
	geminiMaxRetries             = 5
	geminiRetryBaseDelay         = 1 * time.Second
	geminiRetryMaxDelay          = 16 * time.Second
	geminiRetryInfoTypeURL       = "type.googleapis.com/google.rpc.RetryInfo"
	geminiRetryInfoMaxDelay      = 15 * time.Minute
	geminiVertexFallbackCooldown = time.Minute
)

// Gemini tool calling now requires `thoughtSignature` in parts that include `functionCall`.
// Many clients don't send it; we inject a known dummy signature to satisfy the validator.
// Ref: https://ai.google.dev/gemini-api/docs/thought-signatures
const geminiDummyThoughtSignature = "skip_thought_signature_validator"

type GeminiMessagesCompatService struct {
	accountRepo               AccountRepository
	groupRepo                 GroupRepository
	cache                     GatewayCache
	schedulerSnapshot         *SchedulerSnapshotService
	tokenProvider             *GeminiTokenProvider
	rateLimitService          *RateLimitService
	httpUpstream              HTTPUpstream
	tlsFPProfileService       *TLSFingerprintProfileService
	antigravityGatewayService *AntigravityGatewayService
	cfg                       *config.Config
	responseHeaderFilter      *responseheaders.CompiledHeaderFilter
	accountHealthStats        atomic.Pointer[accountRuntimeHealthStats]
	accountTTFTHistory        *accountTTFTHistoryCache
	nonOpenAIPoolRuntime      *NonOpenAIPoolRuntime
	settingService            *SettingService
}

func NewGeminiMessagesCompatService(
	accountRepo AccountRepository,
	groupRepo GroupRepository,
	cache GatewayCache,
	schedulerSnapshot *SchedulerSnapshotService,
	tokenProvider *GeminiTokenProvider,
	rateLimitService *RateLimitService,
	httpUpstream HTTPUpstream,
	tlsFPProfileService *TLSFingerprintProfileService,
	antigravityGatewayService *AntigravityGatewayService,
	settingService *SettingService,
	usageLogRepo UsageLogRepository,
	cfg *config.Config,
) *GeminiMessagesCompatService {
	svc := &GeminiMessagesCompatService{
		accountRepo:               accountRepo,
		groupRepo:                 groupRepo,
		cache:                     cache,
		schedulerSnapshot:         schedulerSnapshot,
		tokenProvider:             tokenProvider,
		rateLimitService:          rateLimitService,
		httpUpstream:              httpUpstream,
		tlsFPProfileService:       tlsFPProfileService,
		antigravityGatewayService: antigravityGatewayService,
		cfg:                       cfg,
		responseHeaderFilter:      compileResponseHeaderFilter(cfg),
		accountTTFTHistory:        newAccountTTFTHistoryCache(usageLogRepo),
		nonOpenAIPoolRuntime:      settingService.sharedNonOpenAIPoolRuntime(),
		settingService:            settingService,
	}
	svc.accountHealthStats.Store(newAccountRuntimeHealthStats())
	return svc
}

// GetTokenProvider returns the token provider for OAuth accounts
func (s *GeminiMessagesCompatService) GetTokenProvider() *GeminiTokenProvider {
	return s.tokenProvider
}

func (s *GeminiMessagesCompatService) ReportAccountScheduleResult(account *Account, success bool, firstTokenMs *int) {
	if s == nil || account == nil {
		return
	}
	if account.Platform != PlatformGemini && account.Platform != PlatformAntigravity {
		return
	}
	if success && s.nonOpenAIPoolRuntime != nil {
		s.nonOpenAIPoolRuntime.markSuccess(account)
	}
	stats := s.getAccountHealthStats()
	if stats == nil {
		return
	}
	stats.report(account.ID, success, firstTokenMs)
}

// getAccountHealthStats 懒加载返回健康统计(与 GatewayService 一致,使用 atomic.Pointer 避免并发竞态)。
func (s *GeminiMessagesCompatService) getAccountHealthStats() *accountRuntimeHealthStats {
	if s == nil {
		return nil
	}
	if stats := s.accountHealthStats.Load(); stats != nil {
		return stats
	}
	stats := newAccountRuntimeHealthStats()
	if s.accountHealthStats.CompareAndSwap(nil, stats) {
		return stats
	}
	return s.accountHealthStats.Load()
}

func (s *GeminiMessagesCompatService) SelectAccountForModel(ctx context.Context, groupID *int64, sessionHash string, requestedModel string) (*Account, error) {
	return s.SelectAccountForModelWithExclusions(ctx, groupID, sessionHash, requestedModel, nil)
}

func (s *GeminiMessagesCompatService) SelectAccountForModelWithExclusions(ctx context.Context, groupID *int64, sessionHash string, requestedModel string, excludedIDs map[int64]struct{}) (*Account, error) {
	if isImageGenerationModel(requestedModel) {
		ctx = WithNonOpenAIPoolRequestKind(ctx, NonOpenAIPoolRequestKindImage)
	}
	// 1. 确定目标平台和调度模式
	// Determine target platform and scheduling mode
	platform, useMixedScheduling, hasForcePlatform, strategy, err := s.resolvePlatformAndSchedulingMode(ctx, groupID)
	if err != nil {
		return nil, err
	}

	cacheKey := "gemini:" + sessionHash

	// 2. 尝试粘性会话命中
	// Try sticky session hit
	stickyAccountID := int64(0)
	if account := s.tryStickySessionHit(ctx, groupID, sessionHash, cacheKey, requestedModel, excludedIDs, platform, useMixedScheduling); account != nil {
		if !IsAdaptiveHealthSchedulingStrategy(strategy) {
			return account, nil
		}
		stickyAccountID = account.ID
	}

	// 3. 查询可调度账户（强制平台模式：优先按分组查找，找不到再查全部）
	// Query schedulable accounts (force platform mode: try group first, fallback to all)
	accounts, err := s.listSchedulableAccountsOnce(ctx, groupID, platform, hasForcePlatform)
	if err != nil {
		return nil, fmt.Errorf("query accounts failed: %w", err)
	}
	// 强制平台模式下，分组中找不到账户时回退查询全部
	if len(accounts) == 0 && groupID != nil && hasForcePlatform {
		accounts, err = s.listSchedulableAccountsOnce(ctx, nil, platform, hasForcePlatform)
		if err != nil {
			return nil, fmt.Errorf("query accounts failed: %w", err)
		}
		groupID = nil
	}

	// 4. 按优先级 + LRU 选择最佳账号
	// Select best account by priority + LRU
	selected := s.selectBestGeminiAccount(ctx, groupID, accounts, requestedModel, excludedIDs, platform, useMixedScheduling, strategy, stickyAccountID)

	if selected == nil {
		if requestedModel != "" {
			return nil, fmt.Errorf("no available Gemini accounts supporting model: %s", requestedModel)
		}
		return nil, errors.New("no available Gemini accounts")
	}

	// 5. 设置粘性会话绑定
	// Set sticky session binding
	if sessionHash != "" {
		_ = setStickySessionAccountID(ctx, s.cache, derefGroupID(groupID), cacheKey, selected.ID, geminiStickySessionTTL)
	}

	return s.hydrateSelectedAccount(ctx, selected)
}

// resolvePlatformAndSchedulingMode 解析目标平台和调度模式。
// 返回：平台名称、是否使用混合调度、是否强制平台、错误。
//
// resolvePlatformAndSchedulingMode resolves target platform and scheduling mode.
// Returns: platform name, whether to use mixed scheduling, whether force
// platform, normalized account scheduling strategy, error.
func (s *GeminiMessagesCompatService) resolvePlatformAndSchedulingMode(ctx context.Context, groupID *int64) (platform string, useMixedScheduling bool, hasForcePlatform bool, strategy string, err error) {
	strategy = AccountSchedulingStrategyStrictPriority
	var contextGroup *Group
	if groupID != nil {
		if group, ok := ctx.Value(ctxkey.Group).(*Group); ok && IsGroupContextValid(group) && group.ID == *groupID {
			contextGroup = group
			strategy = NormalizeAccountSchedulingStrategy(group.AccountSchedulingStrategy)
		}
	}
	// 优先检查 context 中的强制平台（/antigravity 路由）
	forcePlatform, hasForcePlatform := ctx.Value(ctxkey.ForcePlatform).(string)
	if hasForcePlatform && forcePlatform != "" {
		return forcePlatform, false, true, strategy, nil
	}

	if groupID != nil {
		// 根据分组 platform 决定查询哪种账号
		var group *Group
		if contextGroup != nil {
			group = contextGroup
		} else {
			group, err = s.groupRepo.GetByIDLite(ctx, *groupID)
			if err != nil {
				return "", false, false, strategy, fmt.Errorf("get group failed: %w", err)
			}
		}
		strategy = NormalizeAccountSchedulingStrategy(group.AccountSchedulingStrategy)
		// gemini 分组支持混合调度（包含启用了 mixed_scheduling 的 antigravity 账户）
		return group.Platform, group.Platform == PlatformGemini, false, strategy, nil
	}

	// 无分组时只使用原生 gemini 平台
	return PlatformGemini, true, false, strategy, nil
}

// tryStickySessionHit 尝试从粘性会话获取账号。
// 如果命中且账号可用则返回账号；如果账号不可用则清理会话并返回 nil。
//
// tryStickySessionHit attempts to get account from sticky session.
// Returns account if hit and usable; clears session and returns nil if account unavailable.
func (s *GeminiMessagesCompatService) tryStickySessionHit(
	ctx context.Context,
	groupID *int64,
	sessionHash, cacheKey, requestedModel string,
	excludedIDs map[int64]struct{},
	platform string,
	useMixedScheduling bool,
) *Account {
	if sessionHash == "" {
		return nil
	}

	accountID, err := getStickySessionAccountID(ctx, s.cache, derefGroupID(groupID), cacheKey)
	if err != nil || accountID <= 0 {
		return nil
	}

	if _, excluded := excludedIDs[accountID]; excluded {
		return nil
	}

	account, err := s.getSchedulableAccount(ctx, accountID)
	if err != nil {
		return nil
	}

	// 检查账号是否需要清理粘性会话
	// Check if sticky session should be cleared
	if shouldClearStickySession(account, requestedModel) {
		_ = deleteStickySessionAccountID(ctx, s.cache, derefGroupID(groupID), cacheKey)
		return nil
	}
	if !s.latestGeminiAccountMatchesGroup(ctx, account, groupID) {
		_ = deleteStickySessionAccountID(ctx, s.cache, derefGroupID(groupID), cacheKey)
		return nil
	}

	// 验证账号是否可用于当前请求
	// Verify account is usable for current request
	if !s.isAccountUsableForRequest(ctx, account, requestedModel, platform, useMixedScheduling) {
		return nil
	}

	// 刷新会话 TTL 并返回账号
	// Refresh session TTL and return account
	_ = refreshStickySessionTTL(ctx, s.cache, derefGroupID(groupID), cacheKey, geminiStickySessionTTL)
	return account
}

// isAccountUsableForRequest 检查账号是否可用于当前请求。
// 验证：模型调度、模型支持、平台匹配、速率限制预检。
//
// isAccountUsableForRequest checks if account is usable for current request.
// Validates: model scheduling, model support, platform matching, rate limit precheck.
func (s *GeminiMessagesCompatService) isAccountUsableForRequest(
	ctx context.Context,
	account *Account,
	requestedModel, platform string,
	useMixedScheduling bool,
) bool {
	return s.isAccountUsableForRequestWithPrecheck(ctx, account, requestedModel, platform, useMixedScheduling, nil)
}

func (s *GeminiMessagesCompatService) isAccountUsableForRequestWithPrecheck(
	ctx context.Context,
	account *Account,
	requestedModel, platform string,
	useMixedScheduling bool,
	precheckResult map[int64]bool,
) bool {
	requestedModel = geminiThinkingVariantSchedulingModel(ctx, account, requestedModel)
	ctx = withNonOpenAIPoolModelKind(ctx, account, requestedModel)
	// 检查模型调度能力
	// Check model scheduling capability
	if !account.IsSchedulableForModelWithContext(ctx, requestedModel) {
		return false
	}

	// 检查模型支持
	// Check model support
	if requestedModel != "" && !s.isModelSupportedByAccount(account, requestedModel) {
		return false
	}

	// 检查平台匹配
	// Check platform matching
	if !s.isAccountValidForPlatform(account, platform, useMixedScheduling) {
		return false
	}
	if s.nonOpenAIPoolRuntime != nil && s.nonOpenAIPoolRuntime.shouldSkip(ctx, nonOpenAIPoolSettings(ctx, s.settingService), account) {
		return false
	}

	// 速率限制预检
	// Rate limit precheck
	if !s.passesRateLimitPreCheckWithCache(ctx, account, requestedModel, precheckResult) {
		return false
	}

	return true
}

func (s *GeminiMessagesCompatService) latestGeminiAccountMatchesGroup(ctx context.Context, account *Account, groupID *int64) bool {
	if account == nil {
		return false
	}
	if groupID == nil {
		return accountMatchesGroup(account, groupID)
	}
	if !accountHasGroupMetadata(account) {
		return true
	}
	if s != nil && s.accountRepo != nil {
		latest, err := s.accountRepo.GetByID(ctx, account.ID)
		if err == nil && latest != nil {
			if !accountHasGroupMetadata(latest) {
				return true
			}
			return accountMatchesGroup(latest, groupID)
		}
	}
	return accountMatchesGroup(account, groupID)
}

// isAccountValidForPlatform 检查账号是否匹配目标平台。
// 原生平台直接匹配；混合调度模式下 antigravity 需要启用 mixed_scheduling。
//
// isAccountValidForPlatform checks if account matches target platform.
// Native platform matches directly; mixed scheduling mode requires antigravity to enable mixed_scheduling.
func (s *GeminiMessagesCompatService) isAccountValidForPlatform(account *Account, platform string, useMixedScheduling bool) bool {
	if account.Platform == platform {
		return true
	}
	if useMixedScheduling && account.Platform == PlatformAntigravity && account.IsMixedSchedulingEnabled() {
		return true
	}
	return false
}

func (s *GeminiMessagesCompatService) passesRateLimitPreCheckWithCache(ctx context.Context, account *Account, requestedModel string, precheckResult map[int64]bool) bool {
	if s.rateLimitService == nil || requestedModel == "" {
		return true
	}

	if precheckResult != nil {
		if ok, exists := precheckResult[account.ID]; exists {
			return ok
		}
	}

	ok, err := s.rateLimitService.PreCheckUsage(ctx, account, requestedModel)
	if err != nil {
		logger.LegacyPrintf("service.gemini_messages_compat", "[Gemini PreCheck] Account %d precheck error: %v", account.ID, err)
	}
	return ok
}

// selectBestGeminiAccount 从候选账号中选择最佳账号（优先级 + LRU + OAuth 优先）。
// 返回 nil 表示无可用账号。
//
// selectBestGeminiAccount selects best account from candidates (priority + LRU + OAuth preferred).
// Returns nil if no available account.
func (s *GeminiMessagesCompatService) selectBestGeminiAccount(
	ctx context.Context,
	groupID *int64,
	accounts []Account,
	requestedModel string,
	excludedIDs map[int64]struct{},
	platform string,
	useMixedScheduling bool,
	strategy string,
	stickyAccountID int64,
) *Account {
	precheckResult := s.buildPreCheckUsageResultMap(ctx, accounts, requestedModel)
	candidates := make([]*Account, 0, len(accounts))

	for i := range accounts {
		acc := &accounts[i]

		// 跳过被排除的账号
		if _, excluded := excludedIDs[acc.ID]; excluded {
			continue
		}
		if groupID != nil && accountHasGroupMetadata(acc) && !accountMatchesGroup(acc, groupID) {
			continue
		}

		// 检查账号是否可用于当前请求
		if !s.isAccountUsableForRequestWithPrecheck(ctx, acc, requestedModel, platform, useMixedScheduling, precheckResult) {
			continue
		}

		candidates = append(candidates, acc)
	}

	if len(candidates) == 0 {
		return nil
	}

	if IsAdaptiveHealthSchedulingStrategy(strategy) {
		policy := defaultAdaptiveTTFTSwitchPolicy()
		if group, ok := ctx.Value(ctxkey.Group).(*Group); ok && IsGroupContextValid(group) && (groupID == nil || group.ID == *groupID) {
			policy = adaptiveTTFTSwitchPolicyForGroup(group)
		} else if groupID != nil && s.groupRepo != nil {
			if group, err := s.groupRepo.GetByID(ctx, *groupID); err == nil {
				policy = adaptiveTTFTSwitchPolicyForGroup(group)
			}
		}
		history := map[int64]AccountTTFTHistory(nil)
		if s.accountTTFTHistory != nil {
			history = s.accountTTFTHistory.loadWithin(ctx, candidates, time.Now(), policy.sampleFreshness)
		}
		items := accountPointersToNeutralLoads(candidates)
		selected := selectAdaptiveAccountWithLoadForGroupStrategyWithPolicyAndHistory(
			items,
			s.getAccountHealthStats(),
			s.schedulingConfig(),
			true,
			time.Now(),
			derefGroupID(groupID),
			stickyAccountID,
			stickyAccountID > 0,
			strategy,
			true,
			history,
			policy,
		)
		if selected != nil {
			return selected.account
		}
		return nil
	}
	return s.selectBestGeminiCandidate(candidates)
}

func (s *GeminiMessagesCompatService) selectBestGeminiCandidate(candidates []*Account) *Account {
	if len(candidates) == 0 {
		return nil
	}
	selected := selectLayeredAccount(candidates, s.getAccountHealthStats(), s.schedulingConfig(), true, time.Now())
	if selected != nil {
		return selected
	}
	return candidates[0]
}

func (s *GeminiMessagesCompatService) schedulingConfig() config.GatewaySchedulingConfig {
	if s != nil && s.cfg != nil {
		return s.cfg.GatewayScheduling()
	}
	return config.GatewaySchedulingConfig{}
}

func (s *GeminiMessagesCompatService) buildPreCheckUsageResultMap(ctx context.Context, accounts []Account, requestedModel string) map[int64]bool {
	if s.rateLimitService == nil || requestedModel == "" || len(accounts) == 0 {
		return nil
	}

	candidates := make([]*Account, 0, len(accounts))
	for i := range accounts {
		candidates = append(candidates, &accounts[i])
	}

	result, err := s.rateLimitService.PreCheckUsageBatch(ctx, candidates, requestedModel)
	if err != nil {
		logger.LegacyPrintf("service.gemini_messages_compat", "[Gemini PreCheckBatch] failed: %v", err)
	}
	return result
}

// isBetterGeminiAccount 判断 candidate 是否比 current 更优。
// 规则：优先级更高（数值更小）优先；同优先级时，未使用过的优先（OAuth > 非 OAuth），其次是最久未使用的。
//
// isBetterGeminiAccount checks if candidate is better than current.
// Rules: higher priority (lower value) wins; same priority: never used (OAuth > non-OAuth) > least recently used.
func (s *GeminiMessagesCompatService) isBetterGeminiAccount(candidate, current *Account) bool {
	// 优先级更高（数值更小）
	if candidate.Priority < current.Priority {
		return true
	}
	if candidate.Priority > current.Priority {
		return false
	}

	// 同优先级，比较最后使用时间
	switch {
	case candidate.LastUsedAt == nil && current.LastUsedAt != nil:
		// candidate 从未使用，优先
		return true
	case candidate.LastUsedAt != nil && current.LastUsedAt == nil:
		// current 从未使用，保持
		return false
	case candidate.LastUsedAt == nil && current.LastUsedAt == nil:
		// 都未使用，优先选择 OAuth 账号（更兼容 Code Assist 流程）
		return candidate.Type == AccountTypeOAuth && current.Type != AccountTypeOAuth
	default:
		// 都使用过，选择最久未使用的
		return candidate.LastUsedAt.Before(*current.LastUsedAt)
	}
}

// isModelSupportedByAccount 根据账户平台检查模型支持
func (s *GeminiMessagesCompatService) isModelSupportedByAccount(account *Account, requestedModel string) bool {
	if account.Platform == PlatformAntigravity {
		if strings.TrimSpace(requestedModel) == "" {
			return true
		}
		return mapAntigravityModel(account, requestedModel) != ""
	}
	return account.IsModelSupported(requestedModel)
}

// GetAntigravityGatewayService 返回 AntigravityGatewayService
func (s *GeminiMessagesCompatService) GetAntigravityGatewayService() *AntigravityGatewayService {
	return s.antigravityGatewayService
}

func (s *GeminiMessagesCompatService) getSchedulableAccount(ctx context.Context, accountID int64) (*Account, error) {
	if s.schedulerSnapshot != nil {
		return getSchedulerAccountForRequest(ctx, s.schedulerSnapshot, accountID)
	}
	return s.accountRepo.GetByID(ctx, accountID)
}

func (s *GeminiMessagesCompatService) hydrateSelectedAccount(ctx context.Context, account *Account) (*Account, error) {
	if account == nil || s.schedulerSnapshot == nil {
		return account, nil
	}
	hydrated, err := getSchedulerAccountForRequest(ctx, s.schedulerSnapshot, account.ID)
	if err != nil {
		if s.nonOpenAIPoolRuntime != nil {
			s.nonOpenAIPoolRuntime.releaseProbe(account)
		}
		return nil, err
	}
	if hydrated == nil {
		if s.nonOpenAIPoolRuntime != nil {
			s.nonOpenAIPoolRuntime.releaseProbe(account)
		}
		return nil, fmt.Errorf("selected gemini account %d not found during hydration", account.ID)
	}
	copyNonOpenAIPoolProbeToken(account, hydrated)
	return hydrated, nil
}

func (s *GeminiMessagesCompatService) listSchedulableAccountsOnce(ctx context.Context, groupID *int64, platform string, hasForcePlatform bool) ([]Account, error) {
	if s.schedulerSnapshot != nil {
		accounts, _, err := listSchedulableAccountsForRequest(ctx, s.schedulerSnapshot, groupID, platform, hasForcePlatform)
		return accounts, err
	}

	useMixedScheduling := platform == PlatformGemini && !hasForcePlatform
	queryPlatforms := []string{platform}
	if useMixedScheduling {
		queryPlatforms = []string{platform, PlatformAntigravity}
	}

	if groupID != nil {
		return s.accountRepo.ListSchedulableByGroupIDAndPlatforms(ctx, *groupID, queryPlatforms)
	}
	if s.cfg != nil && s.cfg.RunMode == config.RunModeSimple {
		return s.accountRepo.ListSchedulableByPlatforms(ctx, queryPlatforms)
	}
	return s.accountRepo.ListSchedulableUngroupedByPlatforms(ctx, queryPlatforms)
}

func (s *GeminiMessagesCompatService) validateUpstreamBaseURL(raw string) (string, error) {
	if s.cfg != nil && !s.cfg.Security.URLAllowlist.Enabled {
		normalized, err := urlvalidator.ValidateURLFormat(raw, s.cfg.Security.URLAllowlist.AllowInsecureHTTP)
		if err != nil {
			return "", fmt.Errorf("invalid base_url: %w", err)
		}
		return normalized, nil
	}
	normalized, err := urlvalidator.ValidateHTTPSURL(raw, urlvalidator.ValidationOptions{
		AllowedHosts:     s.cfg.Security.URLAllowlist.UpstreamHosts,
		RequireAllowlist: true,
		AllowPrivate:     s.cfg.Security.URLAllowlist.AllowPrivateHosts,
	})
	if err != nil {
		return "", fmt.Errorf("invalid base_url: %w", err)
	}
	return normalized, nil
}

// HasAntigravityAccounts 检查是否有可用的 antigravity 账户
func (s *GeminiMessagesCompatService) HasAntigravityAccounts(ctx context.Context, groupID *int64) (bool, error) {
	accounts, err := s.listSchedulableAccountsOnce(ctx, groupID, PlatformAntigravity, false)
	if err != nil {
		return false, err
	}
	return len(accounts) > 0, nil
}

// SelectAccountForAIStudioEndpoints selects an account that is likely to succeed against
// generativelanguage.googleapis.com (e.g. GET /v1beta/models).
//
// Preference order:
// 1) API key accounts (AI Studio)
// 2) OAuth accounts without project_id (AI Studio OAuth)
// 3) OAuth accounts explicitly marked as ai_studio
// 4) Any remaining Gemini accounts (fallback)
func (s *GeminiMessagesCompatService) SelectAccountForAIStudioEndpoints(ctx context.Context, groupID *int64) (*Account, error) {
	accounts, err := s.listSchedulableAccountsOnce(ctx, groupID, PlatformGemini, true)
	if err != nil {
		return nil, fmt.Errorf("query accounts failed: %w", err)
	}
	if len(accounts) == 0 {
		return nil, errors.New("no available Gemini accounts")
	}

	rank := func(a *Account) int {
		if a == nil {
			return 999
		}
		switch a.Type {
		case AccountTypeAPIKey:
			if strings.TrimSpace(a.GetCredential("api_key")) != "" {
				return 0
			}
			return 9
		case AccountTypeOAuth:
			if strings.TrimSpace(a.GetCredential("project_id")) == "" {
				return 1
			}
			if strings.TrimSpace(a.GetCredential("oauth_type")) == "ai_studio" {
				return 2
			}
			// Code Assist OAuth tokens often lack AI Studio scopes for models listing.
			return 3
		case AccountTypeServiceAccount:
			// Vertex service accounts use aiplatform.googleapis.com, not the AI Studio
			// endpoint (generativelanguage.googleapis.com), so they cannot serve these requests.
			return 999
		default:
			return 10
		}
	}

	var selected *Account
	for i := range accounts {
		acc := &accounts[i]
		if acc.Platform != PlatformGemini || len(acc.GetModelMapping()) > 0 {
			continue
		}
		if selected == nil {
			selected = acc
			continue
		}

		r1, r2 := rank(acc), rank(selected)
		if r1 < r2 {
			selected = acc
			continue
		}
		if r1 > r2 {
			continue
		}

		if acc.Priority < selected.Priority {
			selected = acc
		} else if acc.Priority == selected.Priority {
			switch {
			case acc.LastUsedAt == nil && selected.LastUsedAt != nil:
				selected = acc
			case acc.LastUsedAt != nil && selected.LastUsedAt == nil:
				// keep selected
			case acc.LastUsedAt == nil && selected.LastUsedAt == nil:
				if acc.Type == AccountTypeOAuth && selected.Type != AccountTypeOAuth {
					selected = acc
				}
			default:
				if acc.LastUsedAt.Before(*selected.LastUsedAt) {
					selected = acc
				}
			}
		}
	}

	if selected == nil {
		return nil, errors.New("no available Gemini accounts")
	}
	return s.hydrateSelectedAccount(ctx, selected)
}

func (s *GeminiMessagesCompatService) Forward(ctx context.Context, c *gin.Context, account *Account, body []byte) (*ForwardResult, error) {
	resetGeminiResponseSignal(c)
	startTime := time.Now()

	var req struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, fmt.Errorf("parse request: %w", err)
	}
	if strings.TrimSpace(req.Model) == "" {
		return nil, fmt.Errorf("missing model")
	}
	if isImageGenerationModel(req.Model) {
		ctx = WithNonOpenAIPoolRequestKind(ctx, NonOpenAIPoolRequestKindImage)
	}

	originalModel := req.Model
	mappedModel := req.Model
	if account.Type == AccountTypeAPIKey || account.Type == AccountTypeServiceAccount {
		mappedModel = account.GetMappedModel(req.Model)
	}
	if isImageGenerationModel(mappedModel) {
		ctx = WithNonOpenAIPoolRequestKind(ctx, NonOpenAIPoolRequestKindImage)
	}

	geminiReq, err := convertClaudeMessagesToGeminiGenerateContent(body, account.Type == AccountTypeServiceAccount)
	if err != nil {
		return nil, s.writeClaudeError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
	}
	if geminiImageGenerationDenied(c, geminiReq, originalModel, mappedModel) {
		return nil, s.writeClaudeError(c, http.StatusBadRequest, "invalid_request_error", ImageGenerationPermissionMessage())
	}
	geminiReq = ensureGeminiFunctionCallThoughtSignatures(geminiReq)
	includeThoughts := req.Stream && claudeRequestEnablesThinking(body)
	geminiReq = applyGeminiCompatThinkingConfig(geminiReq, body, mappedModel, includeThoughts)
	originalClaudeBody := body

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}

	var requestIDHeader string
	var buildReq func(ctx context.Context) (*http.Request, string, error)
	useUpstreamStream := req.Stream
	if account.Type == AccountTypeOAuth && !req.Stream && strings.TrimSpace(account.GetCredential("project_id")) != "" {
		// Code Assist's non-streaming generateContent may return no content; use streaming upstream and aggregate.
		useUpstreamStream = true
	}

	switch account.Type {
	case AccountTypeAPIKey:
		buildReq = func(ctx context.Context) (*http.Request, string, error) {
			apiKey := account.GetCredential("api_key")
			if strings.TrimSpace(apiKey) == "" {
				return nil, "", errors.New("gemini api_key not configured")
			}

			baseURL := account.GetGeminiBaseURL(geminicli.AIStudioBaseURL)
			normalizedBaseURL, err := s.validateUpstreamBaseURL(baseURL)
			if err != nil {
				return nil, "", err
			}

			action := "generateContent"
			if req.Stream {
				action = "streamGenerateContent"
			}
			fullURL, err := buildGeminiAIStudioModelActionURL(normalizedBaseURL, mappedModel, action, req.Stream)
			if err != nil {
				return nil, "", err
			}

			restGeminiReq := normalizeGeminiRequestForAIStudio(geminiReq)
			upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(restGeminiReq))
			if err != nil {
				return nil, "", err
			}
			upstreamReq.Header.Set("Content-Type", "application/json")
			upstreamReq.Header.Set("x-goog-api-key", apiKey)
			return upstreamReq, "x-request-id", nil
		}
		requestIDHeader = "x-request-id"

	case AccountTypeOAuth:
		buildReq = func(ctx context.Context) (*http.Request, string, error) {
			if s.tokenProvider == nil {
				return nil, "", errors.New("gemini token provider not configured")
			}
			accessToken, err := s.tokenProvider.GetAccessToken(ctx, account)
			if err != nil {
				return nil, "", err
			}

			projectID := strings.TrimSpace(account.GetCredential("project_id"))

			action := "generateContent"
			if useUpstreamStream {
				action = "streamGenerateContent"
			}

			// Two modes for OAuth:
			// 1. With project_id -> Code Assist API (wrapped request)
			// 2. Without project_id -> AI Studio API (direct OAuth, like API key but with Bearer token)
			if projectID != "" {
				// Mode 1: Code Assist API
				baseURL, err := s.validateUpstreamBaseURL(geminicli.GeminiCliBaseURL)
				if err != nil {
					return nil, "", err
				}
				fullURL := fmt.Sprintf("%s/v1internal:%s", strings.TrimRight(baseURL, "/"), action)
				if useUpstreamStream {
					fullURL += "?alt=sse"
				}

				wrapped := map[string]any{
					"model":   mappedModel,
					"project": projectID,
				}
				var inner any
				if err := json.Unmarshal(geminiReq, &inner); err != nil {
					return nil, "", fmt.Errorf("failed to parse gemini request: %w", err)
				}
				wrapped["request"] = inner
				wrappedBytes, _ := json.Marshal(wrapped)

				upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(wrappedBytes))
				if err != nil {
					return nil, "", err
				}
				upstreamReq.Header.Set("Content-Type", "application/json")
				upstreamReq.Header.Set("Authorization", "Bearer "+accessToken)
				upstreamReq.Header.Set("User-Agent", geminicli.GeminiCLIUserAgent)
				return upstreamReq, "x-request-id", nil
			} else {
				// Mode 2: AI Studio API with OAuth (like API key mode, but using Bearer token)
				baseURL := account.GetGeminiBaseURL(geminicli.AIStudioBaseURL)
				normalizedBaseURL, err := s.validateUpstreamBaseURL(baseURL)
				if err != nil {
					return nil, "", err
				}

				fullURL, err := buildGeminiAIStudioModelActionURL(normalizedBaseURL, mappedModel, action, useUpstreamStream)
				if err != nil {
					return nil, "", err
				}

				restGeminiReq := normalizeGeminiRequestForAIStudio(geminiReq)
				upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(restGeminiReq))
				if err != nil {
					return nil, "", err
				}
				upstreamReq.Header.Set("Content-Type", "application/json")
				upstreamReq.Header.Set("Authorization", "Bearer "+accessToken)
				return upstreamReq, "x-request-id", nil
			}
		}
		requestIDHeader = "x-request-id"

	case AccountTypeServiceAccount:
		buildReq = func(ctx context.Context) (*http.Request, string, error) {
			action := "generateContent"
			if req.Stream {
				action = "streamGenerateContent"
			}
			fullURL, err := buildVertexGeminiAccountURL(account, mappedModel, action, req.Stream)
			if err != nil {
				return nil, "", err
			}

			restGeminiReq := normalizeGeminiRequestForAIStudio(geminiReq)
			upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(restGeminiReq))
			if err != nil {
				return nil, "", err
			}
			upstreamReq.Header.Set("Content-Type", "application/json")
			if err := setVertexGeminiAuth(ctx, upstreamReq, account, s.tokenProvider); err != nil {
				return nil, "", err
			}
			return upstreamReq, "x-request-id", nil
		}
		requestIDHeader = "x-request-id"

	default:
		return nil, fmt.Errorf("unsupported account type: %s", account.Type)
	}

	var resp *http.Response
	// checkedPolicy 是循环内对当前 resp 的错误策略检查结果，未检查时为 nil。
	var checkedPolicy *ErrorPolicyResult
	signatureRetryStage := 0
	maxAttempts := geminiSameAccountMaxAttempts(s.cfg)
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		checkedPolicy = nil
		upstreamReq, idHeader, err := buildReq(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			if failoverErr := s.handleVertexServiceAccountNotFound(ctx, c, account, err); failoverErr != nil {
				return nil, failoverErr
			}
			// Local build error: don't retry.
			if strings.Contains(err.Error(), "missing project_id") {
				return nil, s.writeClaudeError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
			}
			return nil, s.writeClaudeError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
		}
		requestIDHeader = idHeader

		upstreamReq, transportSent := trackGeminiTransportAttempt(upstreamReq)
		resp, err = s.httpUpstream.DoWithTLS(upstreamReq, proxyURL, account.ID, account.Concurrency, s.resolveTLSProfile(account))
		if err != nil {
			safeErr := sanitizeUpstreamErrorMessage(err.Error())
			appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
				ProxyID:            opsUpstreamProxyID(account),
				ProxyName:          opsUpstreamProxyName(account),
				Platform:           account.Platform,
				AccountID:          account.ID,
				AccountName:        account.Name,
				UpstreamStatusCode: 0,
				Kind:               "request_error",
				Message:            safeErr,
			})
			if geminiTransportCanFailover(ctx, transportSent, err) {
				if s.nonOpenAIPoolRuntime != nil {
					s.nonOpenAIPoolRuntime.markFailure(ctx, nonOpenAIPoolSettings(ctx, s.settingService), account, 0, safeErr, "transport_error")
				}
				return nil, &UpstreamFailoverError{StatusCode: http.StatusBadGateway, ResponseBody: []byte(`{"error":{"message":"Upstream connection failed"}}`)}
			}
			if s.nonOpenAIPoolRuntime != nil {
				s.nonOpenAIPoolRuntime.markFailure(ctx, nonOpenAIPoolSettings(ctx, s.settingService), account, 0, safeErr, "transport_error")
			}
			setOpsUpstreamError(c, 0, safeErr, "")
			return nil, s.writeClaudeError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
		}

		// Special-case: signature/thought_signature validation errors are not transient, but may be fixed by
		// downgrading Claude thinking/tool history to plain text (conservative two-stage retry).
		if resp.StatusCode == http.StatusBadRequest && signatureRetryStage < 2 && attempt < maxAttempts {
			respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
			_ = resp.Body.Close()

			if isGeminiSignatureRelatedError(respBody) {
				upstreamReqID := resp.Header.Get(requestIDHeader)
				if upstreamReqID == "" {
					upstreamReqID = resp.Header.Get("x-goog-request-id")
				}
				upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(respBody))
				upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
				upstreamDetail := ""
				if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
					maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
					if maxBytes <= 0 {
						maxBytes = 2048
					}
					upstreamDetail = truncateString(string(respBody), maxBytes)
				}
				appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
					ProxyID:            opsUpstreamProxyID(account),
					ProxyName:          opsUpstreamProxyName(account),
					Platform:           account.Platform,
					AccountID:          account.ID,
					AccountName:        account.Name,
					UpstreamStatusCode: resp.StatusCode,
					UpstreamRequestID:  upstreamReqID,
					Kind:               "signature_error",
					Message:            upstreamMsg,
					Detail:             upstreamDetail,
				})

				var strippedClaudeBody []byte
				stageName := ""
				retrySourceBody := dropClaudeHistoryThinkingBlocks(originalClaudeBody)
				switch signatureRetryStage {
				case 0:
					// Stage 1: disable thinking + thinking->text
					strippedClaudeBody = FilterThinkingBlocksForRetry(retrySourceBody, originalModel)
					stageName = "thinking-only"
					signatureRetryStage = 1
				default:
					// Stage 2: additionally downgrade tool_use/tool_result blocks to text
					strippedClaudeBody = FilterSignatureSensitiveBlocksForRetry(retrySourceBody)
					stageName = "thinking+tools"
					signatureRetryStage = 2
				}
				retryGeminiReq, txErr := convertClaudeMessagesToGeminiGenerateContent(strippedClaudeBody, account.Type == AccountTypeServiceAccount)
				if txErr == nil {
					logger.LegacyPrintf("service.gemini_messages_compat", "Gemini account %d: detected signature-related 400, retrying with downgraded Claude blocks (%s)", account.ID, stageName)
					geminiReq = applyGeminiCompatThinkingConfig(retryGeminiReq, originalClaudeBody, mappedModel, includeThoughts)
					// Consume one retry budget attempt and continue with the updated request payload.
					if err := sleepGeminiBackoff(ctx, 1); err != nil {
						return nil, err
					}
					continue
				}
			}

			// Restore body for downstream error handling.
			resp = &http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     resp.Header.Clone(),
				Body:       io.NopCloser(bytes.NewReader(respBody)),
			}
			break
		}

		// 错误策略优先：匹配则跳过重试直接处理。
		checkedPolicy, resp = s.checkErrorPolicyInLoop(ctx, account, resp, mappedModel)
		if checkedPolicy != nil && *checkedPolicy != ErrorPolicyNone {
			break
		}

		if resp.StatusCode >= 400 && s.shouldRetryGeminiUpstreamErrorForRequest(ctx, account, resp.StatusCode) {
			respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
			_ = resp.Body.Close()
			// Don't treat insufficient-scope as transient.
			if resp.StatusCode == 403 && isGeminiInsufficientScope(resp.Header, respBody) {
				resp = &http.Response{
					StatusCode: resp.StatusCode,
					Header:     resp.Header.Clone(),
					Body:       io.NopCloser(bytes.NewReader(respBody)),
				}
				break
			}
			if resp.StatusCode == 429 && !account.IsPoolMode() {
				// Mark as rate-limited early so concurrent requests avoid this account.
				s.handleGeminiUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody, mappedModel)
			}
			if attempt < maxAttempts {
				upstreamReqID := resp.Header.Get(requestIDHeader)
				if upstreamReqID == "" {
					upstreamReqID = resp.Header.Get("x-goog-request-id")
				}
				upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(respBody))
				upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
				upstreamDetail := ""
				if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
					maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
					if maxBytes <= 0 {
						maxBytes = 2048
					}
					upstreamDetail = truncateString(string(respBody), maxBytes)
				}
				appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
					ProxyID:            opsUpstreamProxyID(account),
					ProxyName:          opsUpstreamProxyName(account),
					Platform:           account.Platform,
					AccountID:          account.ID,
					AccountName:        account.Name,
					UpstreamStatusCode: resp.StatusCode,
					UpstreamRequestID:  upstreamReqID,
					Kind:               "retry",
					Message:            upstreamMsg,
					Detail:             upstreamDetail,
				})

				logger.LegacyPrintf("service.gemini_messages_compat", "Gemini account %d: upstream status %d, retry %d/%d", account.ID, resp.StatusCode, attempt, maxAttempts)
				if err := sleepGeminiBackoff(ctx, attempt); err != nil {
					return nil, err
				}
				continue
			}
			// Final attempt: surface the upstream error body (mapped below) instead of a generic retry error.
			resp = &http.Response{
				StatusCode: resp.StatusCode,
				Header:     resp.Header.Clone(),
				Body:       io.NopCloser(bytes.NewReader(respBody)),
			}
			break
		}

		break
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if isGeminiCachedContentNotFound(resp.StatusCode, respBody) {
			return nil, s.writeClaudeError(c, http.StatusForbidden, "permission_error", "CachedContent not found (or permission denied)")
		}
		// 统一错误策略：自定义错误码 + 临时不可调度
		if s.rateLimitService != nil {
			policy := s.finalErrorPolicy(ctx, account, resp.StatusCode, respBody, mappedModel, checkedPolicy)
			switch policy {
			case ErrorPolicySkipped:
				upstreamReqID := resp.Header.Get(requestIDHeader)
				if upstreamReqID == "" {
					upstreamReqID = resp.Header.Get("x-goog-request-id")
				}
				if failoverErr := s.poolModeSkippedFailoverError(c, account, resp.StatusCode, respBody, upstreamReqID); failoverErr != nil {
					return nil, failoverErr
				}
				return nil, s.writeGeminiMappedError(c, account, http.StatusInternalServerError, upstreamReqID, respBody)
			case ErrorPolicyMatched, ErrorPolicyTempUnscheduled:
				if policy == ErrorPolicyMatched {
					s.handleGeminiUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody, mappedModel)
				}
				upstreamReqID := resp.Header.Get(requestIDHeader)
				if upstreamReqID == "" {
					upstreamReqID = resp.Header.Get("x-goog-request-id")
				}
				upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(respBody))
				upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
				upstreamDetail := ""
				if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
					maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
					if maxBytes <= 0 {
						maxBytes = 2048
					}
					upstreamDetail = truncateString(string(respBody), maxBytes)
				}
				appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
					ProxyID:            opsUpstreamProxyID(account),
					ProxyName:          opsUpstreamProxyName(account),
					Platform:           account.Platform,
					AccountID:          account.ID,
					AccountName:        account.Name,
					UpstreamStatusCode: resp.StatusCode,
					UpstreamRequestID:  upstreamReqID,
					Kind:               "failover",
					Message:            upstreamMsg,
					Detail:             upstreamDetail,
				})
				return nil, &UpstreamFailoverError{StatusCode: resp.StatusCode, ResponseBody: respBody}
			}
		}

		// ErrorPolicyNone → 原有逻辑
		s.handleGeminiUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody, mappedModel)
		// 精确匹配服务端配置类 400 错误，触发 failover + 临时封禁
		if resp.StatusCode == http.StatusBadRequest {
			msg400 := strings.ToLower(strings.TrimSpace(extractUpstreamErrorMessage(respBody)))
			if isGoogleProjectConfigError(msg400) {
				upstreamReqID := resp.Header.Get(requestIDHeader)
				if upstreamReqID == "" {
					upstreamReqID = resp.Header.Get("x-goog-request-id")
				}
				upstreamMsg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(respBody)))
				upstreamDetail := ""
				if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
					maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
					if maxBytes <= 0 {
						maxBytes = 2048
					}
					upstreamDetail = truncateString(string(respBody), maxBytes)
				}
				log.Printf("[Gemini] status=400 google_config_error failover=true upstream_message=%q account=%d", upstreamMsg, account.ID)
				appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
					ProxyID:            opsUpstreamProxyID(account),
					ProxyName:          opsUpstreamProxyName(account),
					Platform:           account.Platform,
					AccountID:          account.ID,
					AccountName:        account.Name,
					UpstreamStatusCode: resp.StatusCode,
					UpstreamRequestID:  upstreamReqID,
					Kind:               "failover",
					Message:            upstreamMsg,
					Detail:             upstreamDetail,
				})
				return nil, &UpstreamFailoverError{StatusCode: resp.StatusCode, ResponseBody: respBody, RetryableOnSameAccount: true}
			}
		}
		if s.shouldFailoverGeminiUpstreamError(resp.StatusCode) {
			upstreamReqID := resp.Header.Get(requestIDHeader)
			if upstreamReqID == "" {
				upstreamReqID = resp.Header.Get("x-goog-request-id")
			}
			upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(respBody))
			upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
			upstreamDetail := ""
			if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
				maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
				if maxBytes <= 0 {
					maxBytes = 2048
				}
				upstreamDetail = truncateString(string(respBody), maxBytes)
			}
			appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
				ProxyID:            opsUpstreamProxyID(account),
				ProxyName:          opsUpstreamProxyName(account),
				Platform:           account.Platform,
				AccountID:          account.ID,
				AccountName:        account.Name,
				UpstreamStatusCode: resp.StatusCode,
				UpstreamRequestID:  upstreamReqID,
				Kind:               "failover",
				Message:            upstreamMsg,
				Detail:             upstreamDetail,
			})
			return nil, &UpstreamFailoverError{StatusCode: resp.StatusCode, ResponseBody: respBody}
		}
		upstreamReqID := resp.Header.Get(requestIDHeader)
		if upstreamReqID == "" {
			upstreamReqID = resp.Header.Get("x-goog-request-id")
		}
		return nil, s.writeGeminiMappedError(c, account, resp.StatusCode, upstreamReqID, respBody)
	}

	requestID := resp.Header.Get(requestIDHeader)
	if requestID == "" {
		requestID = resp.Header.Get("x-goog-request-id")
	}
	if publicID := responseheaders.PublicRequestID(requestID); publicID != "" {
		c.Header("x-request-id", publicID)
	}

	var usage *ClaudeUsage
	var firstTokenMs *int
	clientDisconnect := false
	failedOutcome := false
	neutralOutcome := false
	if req.Stream {
		streamRes, err := s.handleStreamingResponse(c, resp, startTime, originalModel)
		if err != nil {
			return nil, err
		}
		usage = streamRes.usage
		firstTokenMs = streamRes.firstTokenMs
		clientDisconnect = streamRes.clientDisconnect
		failedOutcome = streamRes.failedOutcome
		neutralOutcome = streamRes.neutralOutcome
	} else {
		if useUpstreamStream {
			collected, usageObj, collectedNeutral, collectErr := s.collectGeminiSSEWithResourceLimits(c, resp, true, false, func(payload []byte) { s.observeGeminiCollectedPayload(c, payload) })
			usage = usageObj
			if collectErr != nil || collectedNeutral {
				_ = s.writeClaudeError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
				neutralOutcome = collectedNeutral
				failedOutcome = !collectedNeutral
			} else {
				collectedBytes, _ := json.Marshal(collected)
				claudeResp, usageObj2 := convertGeminiToClaudeMessage(collected, originalModel, collectedBytes, false)
				if usageObj != nil {
					usageObj2 = usageObj
					claudeResp["usage"] = geminiClaudeUsagePayload(usageObj)
				}
				c.JSON(http.StatusOK, claudeResp)
				usage = usageObj2
			}
		} else {
			usage, neutralOutcome, err = s.handleNonStreamingResponse(c, resp, originalModel)
			if err != nil {
				return nil, err
			}
		}
	}

	// 图片生成计费
	imageCount := 0
	imageInputSize := s.extractImageInputSize(body)
	imageSize := normalizeOpenAIImageSizeTier(imageInputSize)
	if (isImageGenerationModel(originalModel) || isGeminiNanoBanana3Model(originalModel) || isGeminiNanoBanana3Model(mappedModel)) && !failedOutcome && !neutralOutcome && !clientDisconnect {
		imageCount = c.GetInt(geminiObservedImageCountKey)
	}

	return &ForwardResult{
		RequestID:        requestID,
		Usage:            *usage,
		Model:            originalModel,
		UpstreamModel:    mappedModel,
		ReasoningEffort:  geminiForwardedReasoningEffort(geminiReq),
		Stream:           req.Stream,
		Duration:         time.Since(startTime),
		FirstTokenMs:     firstTokenMs,
		ClientDisconnect: clientDisconnect,
		FailedOutcome:    failedOutcome,
		NeutralOutcome:   neutralOutcome,
		ImageCount:       imageCount,
		SearchCount:      geminiNanoSearchCount(c, mappedModel),
		ImageSize:        imageSize,
		ImageInputSize:   imageInputSize,
	}, nil
}

func isGeminiSignatureRelatedError(respBody []byte) bool {
	msg := strings.ToLower(strings.TrimSpace(extractAntigravityErrorMessage(respBody)))
	if msg == "" {
		msg = strings.ToLower(string(respBody))
	}
	return strings.Contains(msg, "thought_signature") || strings.Contains(msg, "signature")
}

func (s *GeminiMessagesCompatService) ForwardNative(ctx context.Context, c *gin.Context, account *Account, originalModel string, action string, stream bool, body []byte) (*ForwardResult, error) {
	resetGeminiResponseSignal(c)
	startTime := time.Now()
	if isImageGenerationModel(originalModel) {
		ctx = WithNonOpenAIPoolRequestKind(ctx, NonOpenAIPoolRequestKindImage)
	}

	if strings.TrimSpace(originalModel) == "" {
		return nil, s.writeGoogleError(c, http.StatusBadRequest, "Missing model in URL")
	}
	if !IsSafeGeminiModelPathSegment(originalModel) {
		return nil, s.writeGoogleError(c, http.StatusBadRequest, "Invalid model in URL")
	}
	if strings.TrimSpace(action) == "" {
		return nil, s.writeGoogleError(c, http.StatusBadRequest, "Missing action in URL")
	}
	if len(body) == 0 {
		return nil, s.writeGoogleError(c, http.StatusBadRequest, "Request body is empty")
	}

	// 过滤掉 parts 为空的消息（Gemini API 不接受空 parts）
	if action != "interactions" {
		if filteredBody, err := filterEmptyPartsFromGeminiRequest(body); err == nil {
			body = filteredBody
		}
	}

	switch action {
	case "interactions", "generateContent", "streamGenerateContent", "countTokens":
		// ok
	default:
		return nil, s.writeGoogleError(c, http.StatusNotFound, "Unsupported action: "+action)
	}

	// Some Gemini upstreams validate tool call parts strictly; ensure any `functionCall` part includes a
	// `thoughtSignature` to avoid frequent INVALID_ARGUMENT 400s.
	if action != "interactions" {
		body = ensureGeminiFunctionCallThoughtSignatures(body)
	}

	mappedModel := originalModel
	if action == "interactions" || account.Type == AccountTypeAPIKey || account.Type == AccountTypeServiceAccount {
		mappedModel = account.GetMappedModel(originalModel)
	}
	if action == "interactions" {
		if !IsGeminiInteractionsSupportedAccount(account) || !IsSafeGeminiModelPathSegment(mappedModel) {
			return nil, s.writeGoogleError(c, 400, "Unsupported interaction request")
		}
		if gjson.GetBytes(body, "model").String() != mappedModel {
			rewritten, e := sjson.SetBytes(body, "model", mappedModel)
			if e != nil {
				return nil, e
			}
			body = rewritten
		}
		c.Set(geminiObservedImageCountKey, 0)
	}
	if isImageGenerationModel(mappedModel) || isGeminiNanoBanana3Model(mappedModel) {
		ctx = WithNonOpenAIPoolRequestKind(ctx, NonOpenAIPoolRequestKindImage)
	}

	if action != "countTokens" && geminiImageGenerationDenied(c, body, originalModel, mappedModel) {
		return nil, s.writeGoogleError(c, http.StatusBadRequest, ImageGenerationPermissionMessage())
	}

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}

	useUpstreamStream := stream
	upstreamAction := action
	if account.Type == AccountTypeOAuth && !stream && action == "generateContent" && strings.TrimSpace(account.GetCredential("project_id")) != "" {
		// Code Assist's non-streaming generateContent may return no content; use streaming upstream and aggregate.
		useUpstreamStream = true
		upstreamAction = "streamGenerateContent"
	}
	forceAIStudio := action == "countTokens"

	var requestIDHeader string
	var buildReq func(ctx context.Context) (*http.Request, string, error)

	switch account.Type {
	case AccountTypeAPIKey:
		buildReq = func(ctx context.Context) (*http.Request, string, error) {
			apiKey := account.GetCredential("api_key")
			if strings.TrimSpace(apiKey) == "" {
				return nil, "", errors.New("gemini api_key not configured")
			}

			baseURL := account.GetGeminiBaseURL(geminicli.AIStudioBaseURL)
			normalizedBaseURL, err := s.validateUpstreamBaseURL(baseURL)
			if err != nil {
				return nil, "", err
			}

			fullURL, err := geminiNativeActionURL(normalizedBaseURL, mappedModel, upstreamAction, useUpstreamStream)
			if err != nil {
				return nil, "", err
			}

			upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(body))
			if err != nil {
				return nil, "", err
			}
			upstreamReq.Header.Set("Content-Type", "application/json")
			upstreamReq.Header.Set("x-goog-api-key", apiKey)
			return upstreamReq, "x-request-id", nil
		}
		requestIDHeader = "x-request-id"

	case AccountTypeOAuth:
		buildReq = func(ctx context.Context) (*http.Request, string, error) {
			if s.tokenProvider == nil {
				return nil, "", errors.New("gemini token provider not configured")
			}
			accessToken, err := s.tokenProvider.GetAccessToken(ctx, account)
			if err != nil {
				return nil, "", err
			}

			projectID := strings.TrimSpace(account.GetCredential("project_id"))

			// Two modes for OAuth:
			// 1. With project_id -> Code Assist API (wrapped request)
			// 2. Without project_id -> AI Studio API (direct OAuth, like API key but with Bearer token)
			if projectID != "" && !forceAIStudio {
				// Mode 1: Code Assist API
				baseURL, err := s.validateUpstreamBaseURL(geminicli.GeminiCliBaseURL)
				if err != nil {
					return nil, "", err
				}
				fullURL := fmt.Sprintf("%s/v1internal:%s", strings.TrimRight(baseURL, "/"), upstreamAction)
				if useUpstreamStream {
					fullURL += "?alt=sse"
				}

				wrapped := map[string]any{
					"model":   mappedModel,
					"project": projectID,
				}
				var inner any
				if err := json.Unmarshal(body, &inner); err != nil {
					return nil, "", fmt.Errorf("failed to parse gemini request: %w", err)
				}
				wrapped["request"] = inner
				wrappedBytes, _ := json.Marshal(wrapped)

				upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(wrappedBytes))
				if err != nil {
					return nil, "", err
				}
				upstreamReq.Header.Set("Content-Type", "application/json")
				upstreamReq.Header.Set("Authorization", "Bearer "+accessToken)
				upstreamReq.Header.Set("User-Agent", geminicli.GeminiCLIUserAgent)
				return upstreamReq, "x-request-id", nil
			} else {
				// Mode 2: AI Studio API with OAuth (like API key mode, but using Bearer token)
				baseURL := account.GetGeminiBaseURL(geminicli.AIStudioBaseURL)
				normalizedBaseURL, err := s.validateUpstreamBaseURL(baseURL)
				if err != nil {
					return nil, "", err
				}

				fullURL, err := geminiNativeActionURL(normalizedBaseURL, mappedModel, upstreamAction, useUpstreamStream)
				if err != nil {
					return nil, "", err
				}

				upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(body))
				if err != nil {
					return nil, "", err
				}
				upstreamReq.Header.Set("Content-Type", "application/json")
				upstreamReq.Header.Set("Authorization", "Bearer "+accessToken)
				return upstreamReq, "x-request-id", nil
			}
		}
		requestIDHeader = "x-request-id"

	case AccountTypeServiceAccount:
		buildReq = func(ctx context.Context) (*http.Request, string, error) {
			fullURL, err := vertexNativeActionURL(account, mappedModel, upstreamAction, useUpstreamStream)
			if err != nil {
				return nil, "", err
			}

			upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(body))
			if err != nil {
				return nil, "", err
			}
			upstreamReq.Header.Set("Content-Type", "application/json")
			if err := setVertexGeminiAuth(ctx, upstreamReq, account, s.tokenProvider); err != nil {
				return nil, "", err
			}
			return upstreamReq, "x-request-id", nil
		}
		requestIDHeader = "x-request-id"

	default:
		return nil, s.writeGoogleError(c, http.StatusBadGateway, "Unsupported account type: "+account.Type)
	}

	var resp *http.Response
	// checkedPolicy 是循环内对当前 resp 的错误策略检查结果，未检查时为 nil。
	var checkedPolicy *ErrorPolicyResult
	maxAttempts := geminiSameAccountMaxAttempts(s.cfg)
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		checkedPolicy = nil
		upstreamReq, idHeader, err := buildReq(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			if failoverErr := s.handleVertexServiceAccountNotFound(ctx, c, account, err); failoverErr != nil {
				return nil, failoverErr
			}
			// Local build error: don't retry.
			if strings.Contains(err.Error(), "missing project_id") {
				return nil, s.writeGoogleError(c, http.StatusBadRequest, err.Error())
			}
			return nil, s.writeGoogleError(c, http.StatusBadGateway, safeUpstreamErrorMessage)
		}
		requestIDHeader = idHeader

		upstreamReq, transportSent := trackGeminiTransportAttempt(upstreamReq)
		resp, err = s.httpUpstream.DoWithTLS(upstreamReq, proxyURL, account.ID, account.Concurrency, s.resolveTLSProfile(account))
		if err != nil {
			safeErr := sanitizeUpstreamErrorMessage(err.Error())
			appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
				ProxyID:            opsUpstreamProxyID(account),
				ProxyName:          opsUpstreamProxyName(account),
				Platform:           account.Platform,
				AccountID:          account.ID,
				AccountName:        account.Name,
				UpstreamStatusCode: 0,
				Kind:               "request_error",
				Message:            safeErr,
			})
			if geminiTransportCanFailover(ctx, transportSent, err) {
				if s.nonOpenAIPoolRuntime != nil {
					s.nonOpenAIPoolRuntime.markFailure(ctx, nonOpenAIPoolSettings(ctx, s.settingService), account, 0, safeErr, "transport_error")
				}
				return nil, &UpstreamFailoverError{StatusCode: http.StatusBadGateway, ResponseBody: []byte(`{"error":{"message":"Upstream connection failed"}}`)}
			}
			if s.nonOpenAIPoolRuntime != nil {
				s.nonOpenAIPoolRuntime.markFailure(ctx, nonOpenAIPoolSettings(ctx, s.settingService), account, 0, safeErr, "transport_error")
			}
			if action == "countTokens" && !isGeminiCacheBoundRequest(ctx) {
				estimated := estimateGeminiCountTokens(body)
				c.JSON(http.StatusOK, map[string]any{"totalTokens": estimated})
				return &ForwardResult{
					RequestID:     "",
					Usage:         ClaudeUsage{},
					Model:         originalModel,
					UpstreamModel: mappedModel,
					Stream:        false,
					Duration:      time.Since(startTime),
					FirstTokenMs:  nil,
				}, nil
			}
			setOpsUpstreamError(c, 0, safeErr, "")
			return nil, s.writeGoogleError(c, http.StatusBadGateway, safeUpstreamErrorMessage)
		}

		// Read interaction errors once below. Rebuilding the body here would
		// lose read failures and hide truncation before the replay decision.
		if action == "interactions" && resp.StatusCode >= 400 {
			break
		}
		checkedPolicy, resp = s.checkErrorPolicyInLoop(ctx, account, resp, mappedModel)
		if checkedPolicy != nil && *checkedPolicy != ErrorPolicyNone {
			break
		}

		if resp.StatusCode >= 400 && s.shouldRetryGeminiUpstreamErrorForRequest(ctx, account, resp.StatusCode) {
			respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
			_ = resp.Body.Close()
			// Don't treat insufficient-scope as transient.
			if resp.StatusCode == 403 && isGeminiInsufficientScope(resp.Header, respBody) {
				resp = &http.Response{
					StatusCode: resp.StatusCode,
					Header:     resp.Header.Clone(),
					Body:       io.NopCloser(bytes.NewReader(respBody)),
				}
				break
			}
			if resp.StatusCode == 429 && !account.IsPoolMode() {
				s.handleGeminiUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody, mappedModel)
			}
			if attempt < maxAttempts {
				upstreamReqID := resp.Header.Get(requestIDHeader)
				if upstreamReqID == "" {
					upstreamReqID = resp.Header.Get("x-goog-request-id")
				}
				upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(respBody))
				upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
				upstreamDetail := ""
				if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
					maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
					if maxBytes <= 0 {
						maxBytes = 2048
					}
					upstreamDetail = truncateString(string(respBody), maxBytes)
				}
				appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
					ProxyID:            opsUpstreamProxyID(account),
					ProxyName:          opsUpstreamProxyName(account),
					Platform:           account.Platform,
					AccountID:          account.ID,
					AccountName:        account.Name,
					UpstreamStatusCode: resp.StatusCode,
					UpstreamRequestID:  upstreamReqID,
					Kind:               "retry",
					Message:            upstreamMsg,
					Detail:             upstreamDetail,
				})

				logger.LegacyPrintf("service.gemini_messages_compat", "Gemini account %d: upstream status %d, retry %d/%d", account.ID, resp.StatusCode, attempt, maxAttempts)
				if err := sleepGeminiBackoff(ctx, attempt); err != nil {
					return nil, err
				}
				continue
			}
			if action == "countTokens" && !isGeminiCacheBoundRequest(ctx) {
				estimated := estimateGeminiCountTokens(body)
				c.JSON(http.StatusOK, map[string]any{"totalTokens": estimated})
				return &ForwardResult{
					RequestID:     "",
					Usage:         ClaudeUsage{},
					Model:         originalModel,
					UpstreamModel: mappedModel,
					Stream:        false,
					Duration:      time.Since(startTime),
					FirstTokenMs:  nil,
				}, nil
			}
			// Final attempt: surface the upstream error body (passed through below) instead of a generic retry error.
			resp = &http.Response{
				StatusCode: resp.StatusCode,
				Header:     resp.Header.Clone(),
				Body:       io.NopCloser(bytes.NewReader(respBody)),
			}
			break
		}

		break
	}
	defer func() { _ = resp.Body.Close() }()

	requestID := resp.Header.Get(requestIDHeader)
	if requestID == "" {
		requestID = resp.Header.Get("x-goog-request-id")
	}
	if publicID := responseheaders.PublicRequestID(requestID); publicID != "" {
		c.Header("x-request-id", publicID)
	}

	isOAuth := account.Type == AccountTypeOAuth

	if resp.StatusCode >= 400 {
		const errorBodyLimit = 2 << 20
		limit := int64(errorBodyLimit)
		if action == "interactions" {
			limit++ // distinguish an exact fit from a truncated rejection
		}
		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, limit))
		if action == "interactions" {
			complete := readErr == nil && len(respBody) <= errorBodyLimit && gjson.ValidBytes(respBody)
			respBody = respBody[:min(len(respBody), errorBodyLimit)]
			if !geminiBoundPoolRetryable(ctx, account, resp.StatusCode) {
				checkedPolicy = s.checkGeminiErrorBody(ctx, account, resp.StatusCode, respBody, mappedModel)
			}
			// Only a complete rejection without usage may be replayed.
			usage, hasUsage := geminiInteractionErrorUsage(respBody)
			status := resp.StatusCode
			if !complete || hasUsage || !geminiInteractionRejected(status, respBody) {
				if checkedPolicy == nil || *checkedPolicy == ErrorPolicyNone || *checkedPolicy == ErrorPolicyMatched {
					s.handleGeminiUpstreamError(ctx, account, status, resp.Header, respBody, mappedModel)
				}
				setOpsUpstreamError(c, status, safeUpstreamErrorMessage, "")
				if status >= 500 || status == http.StatusRequestTimeout {
					status = http.StatusBadGateway
				}
				_ = s.writeGoogleError(c, status, safeUpstreamErrorMessage)
				result := &ForwardResult{RequestID: requestID, Model: originalModel, UpstreamModel: mappedModel, Stream: stream, Duration: time.Since(startTime), FailedOutcome: true, NeutralOutcome: status == http.StatusBadRequest}
				if usage != nil {
					result.Usage = *usage
				}
				return result, nil
			}
		}
		if isGeminiCachedContentNotFound(resp.StatusCode, respBody) {
			return nil, s.writeGoogleError(c, http.StatusForbidden, "CachedContent not found (or permission denied)")
		}
		// Best-effort fallback for OAuth tokens missing AI Studio scopes when calling countTokens.
		// This avoids Gemini SDKs failing hard during preflight token counting.
		// Checked before error policy so it always works regardless of custom error codes.
		if action == "countTokens" && !isGeminiCacheBoundRequest(ctx) && isOAuth && isGeminiInsufficientScope(resp.Header, respBody) {
			estimated := estimateGeminiCountTokens(body)
			c.JSON(http.StatusOK, map[string]any{"totalTokens": estimated})
			return &ForwardResult{
				RequestID:     requestID,
				Usage:         ClaudeUsage{},
				Model:         originalModel,
				UpstreamModel: mappedModel,
				Stream:        false,
				Duration:      time.Since(startTime),
				FirstTokenMs:  nil,
			}, nil
		}

		if geminiBoundPoolRetryable(ctx, account, resp.StatusCode) {
			return nil, s.writeGoogleError(c, resp.StatusCode, safeUpstreamErrorMessage)
		}

		// 统一错误策略：自定义错误码 + 临时不可调度
		if s.rateLimitService != nil {
			policy := s.finalErrorPolicy(ctx, account, resp.StatusCode, respBody, mappedModel, checkedPolicy)
			switch policy {
			case ErrorPolicySkipped:
				if failoverErr := s.poolModeSkippedFailoverError(c, account, resp.StatusCode, respBody, requestID); failoverErr != nil {
					return nil, failoverErr
				}
				// Error-policy matching is an internal routing decision. Do not
				// expose the original upstream body (it may be an HTML/CDN page).
				s.writeGoogleError(c, http.StatusInternalServerError, safeUpstreamErrorMessage)
				return nil, fmt.Errorf("gemini upstream error: %d (skipped by error policy)", resp.StatusCode)
			case ErrorPolicyMatched, ErrorPolicyTempUnscheduled:
				if policy == ErrorPolicyMatched {
					s.handleGeminiUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody, mappedModel)
				}
				evBody := unwrapIfNeeded(isOAuth, respBody)
				upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(evBody))
				upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
				upstreamDetail := ""
				if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
					maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
					if maxBytes <= 0 {
						maxBytes = 2048
					}
					upstreamDetail = truncateString(string(evBody), maxBytes)
				}
				appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
					ProxyID:            opsUpstreamProxyID(account),
					ProxyName:          opsUpstreamProxyName(account),
					Platform:           account.Platform,
					AccountID:          account.ID,
					AccountName:        account.Name,
					UpstreamStatusCode: resp.StatusCode,
					UpstreamRequestID:  requestID,
					Kind:               "failover",
					Message:            upstreamMsg,
					Detail:             upstreamDetail,
				})
				return nil, &UpstreamFailoverError{StatusCode: resp.StatusCode, ResponseBody: respBody}
			}
		}

		// ErrorPolicyNone → 原有逻辑
		s.handleGeminiUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody, mappedModel)
		// 精确匹配服务端配置类 400 错误，触发 failover + 临时封禁
		if resp.StatusCode == http.StatusBadRequest {
			msg400 := strings.ToLower(strings.TrimSpace(extractUpstreamErrorMessage(respBody)))
			if isGoogleProjectConfigError(msg400) {
				evBody := unwrapIfNeeded(isOAuth, respBody)
				upstreamMsg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(evBody)))
				upstreamDetail := ""
				if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
					maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
					if maxBytes <= 0 {
						maxBytes = 2048
					}
					upstreamDetail = truncateString(string(evBody), maxBytes)
				}
				log.Printf("[Gemini] status=400 google_config_error failover=true upstream_message=%q account=%d", upstreamMsg, account.ID)
				appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
					ProxyID:            opsUpstreamProxyID(account),
					ProxyName:          opsUpstreamProxyName(account),
					Platform:           account.Platform,
					AccountID:          account.ID,
					AccountName:        account.Name,
					UpstreamStatusCode: resp.StatusCode,
					UpstreamRequestID:  requestID,
					Kind:               "failover",
					Message:            upstreamMsg,
					Detail:             upstreamDetail,
				})
				return nil, &UpstreamFailoverError{StatusCode: resp.StatusCode, ResponseBody: evBody, RetryableOnSameAccount: true}
			}
		}
		if s.shouldFailoverGeminiUpstreamError(resp.StatusCode) {
			evBody := unwrapIfNeeded(isOAuth, respBody)
			upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(evBody))
			upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
			upstreamDetail := ""
			if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
				maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
				if maxBytes <= 0 {
					maxBytes = 2048
				}
				upstreamDetail = truncateString(string(evBody), maxBytes)
			}
			appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
				ProxyID:            opsUpstreamProxyID(account),
				ProxyName:          opsUpstreamProxyName(account),
				Platform:           account.Platform,
				AccountID:          account.ID,
				AccountName:        account.Name,
				UpstreamStatusCode: resp.StatusCode,
				UpstreamRequestID:  requestID,
				Kind:               "failover",
				Message:            upstreamMsg,
				Detail:             upstreamDetail,
			})
			return nil, &UpstreamFailoverError{StatusCode: resp.StatusCode, ResponseBody: evBody}
		}

		respBody = unwrapIfNeeded(isOAuth, respBody)
		upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(respBody))
		upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
		upstreamDetail := ""
		if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
			maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
			if maxBytes <= 0 {
				maxBytes = 2048
			}
			upstreamDetail = truncateString(string(respBody), maxBytes)
			logger.LegacyPrintf("service.gemini_messages_compat", "[Gemini] native upstream error %d: %s", resp.StatusCode, truncateForLog(respBody, s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes))
		}
		setOpsUpstreamError(c, resp.StatusCode, upstreamMsg, upstreamDetail)
		appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
			ProxyID:            opsUpstreamProxyID(account),
			ProxyName:          opsUpstreamProxyName(account),
			Platform:           account.Platform,
			AccountID:          account.ID,
			AccountName:        account.Name,
			UpstreamStatusCode: resp.StatusCode,
			UpstreamRequestID:  requestID,
			Kind:               "http_error",
			Message:            upstreamMsg,
			Detail:             upstreamDetail,
		})

		MarkResponseCommitted(c)
		c.JSON(resp.StatusCode, gin.H{
			"error": gin.H{
				"code":    resp.StatusCode,
				"message": safeUpstreamErrorMessage,
				"status":  googleapi.HTTPStatusToGoogleStatus(resp.StatusCode),
			},
		})
		if upstreamMsg == "" {
			return nil, fmt.Errorf("gemini upstream error: %d", resp.StatusCode)
		}
		return nil, fmt.Errorf("gemini upstream error: %d message=%s", resp.StatusCode, upstreamMsg)
	}

	var usage *ClaudeUsage
	var firstTokenMs *int
	clientDisconnect := false
	failedOutcome := false
	neutralOutcome := false

	if action == "interactions" {
		res, e := s.readInteraction(c, resp, stream, startTime)
		if e != nil {
			return nil, e
		}
		usage = res.usage
		firstTokenMs = res.firstTokenMs
		clientDisconnect = res.clientDisconnect
		failedOutcome = res.failedOutcome
		neutralOutcome = res.neutralOutcome
	} else if stream {
		streamRes, err := s.handleNativeStreamingResponse(c, resp, startTime, isOAuth)
		if err != nil {
			return nil, err
		}
		usage = streamRes.usage
		firstTokenMs = streamRes.firstTokenMs
		clientDisconnect = streamRes.clientDisconnect
		failedOutcome = streamRes.failedOutcome
		neutralOutcome = streamRes.neutralOutcome
	} else {
		if useUpstreamStream {
			collected, usageObj, collectedNeutral, collectErr := s.collectGeminiSSEWithResourceLimits(c, resp, isOAuth, true, func(payload []byte) { s.observeGeminiCollectedPayload(c, payload) })
			usage = usageObj
			if collectErr != nil {
				_ = s.writeGoogleError(c, http.StatusBadGateway, safeUpstreamErrorMessage)
				neutralOutcome = collectedNeutral
				failedOutcome = !collectedNeutral
			} else {
				b, _ := json.Marshal(collected)
				if sig, ok := detectGeminiResponseSignalInBody(b); ok {
					s.markGeminiResponseSignal(c, account, sig, false, requestID)
				} else if isGeminiEmptyResponseBody(b) {
					s.markGeminiEmptyResponse(c, account, false, requestID)
				}
				c.Data(http.StatusOK, "application/json", b)
				neutralOutcome = collectedNeutral
			}
		} else {
			usageResp, responseNeutral, err := s.handleNativeNonStreamingResponse(c, resp, isOAuth)
			if err != nil {
				return nil, err
			}
			usage = usageResp
			neutralOutcome = responseNeutral
		}
	}

	if usage == nil {
		usage = &ClaudeUsage{}
	}

	// 图片生成计费
	imageCount := 0
	imageInputSize := s.extractImageInputSize(body)
	imageSize := normalizeOpenAIImageSizeTier(imageInputSize)
	if (action == "interactions" || isImageGenerationModel(originalModel) || isGeminiImageOutputModel(mappedModel) || isGeminiNanoBanana3Model(originalModel)) && !failedOutcome && !neutralOutcome && !clientDisconnect {
		imageCount = c.GetInt(geminiObservedImageCountKey)
	}

	return &ForwardResult{
		RequestID:        requestID,
		Usage:            *usage,
		Model:            originalModel,
		UpstreamModel:    mappedModel,
		ReasoningEffort:  geminiForwardedReasoningEffort(body),
		Stream:           stream,
		Duration:         time.Since(startTime),
		FirstTokenMs:     firstTokenMs,
		ClientDisconnect: clientDisconnect,
		FailedOutcome:    failedOutcome,
		NeutralOutcome:   neutralOutcome,
		ImageCount:       imageCount,
		SearchCount:      geminiNanoSearchCount(c, mappedModel),
		ImageSize:        imageSize,
		ImageInputSize:   imageInputSize,
	}, nil
}

// checkErrorPolicyInLoop evaluates a response once and preserves cached-content failures.
func (s *GeminiMessagesCompatService) checkErrorPolicyInLoop(ctx context.Context, account *Account, resp *http.Response, requestedModel ...string) (*ErrorPolicyResult, *http.Response) {
	if resp != nil && geminiBoundPoolRetryable(ctx, account, resp.StatusCode) {
		return nil, resp
	}
	if resp.StatusCode < 400 {
		return nil, resp
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	_ = resp.Body.Close()
	rebuilt := new(http.Response)
	*rebuilt = *resp
	rebuilt.Body = io.NopCloser(bytes.NewReader(body))
	return s.checkGeminiErrorBody(ctx, account, resp.StatusCode, body, requestedModel...), rebuilt
}

func (s *GeminiMessagesCompatService) checkGeminiErrorBody(ctx context.Context, account *Account, status int, body []byte, requestedModel ...string) *ErrorPolicyResult {
	if isGeminiCachedContentNotFound(status, body) {
		policy := ErrorPolicySkipped
		return &policy
	}
	if s.rateLimitService == nil {
		return nil
	}
	policy := s.rateLimitService.CheckErrorPolicy(ctx, account, status, body, requestedModel...)
	return &policy
}

func (s *GeminiMessagesCompatService) finalErrorPolicy(ctx context.Context, account *Account, status int, body []byte, model string, checked *ErrorPolicyResult) ErrorPolicyResult {
	if checked != nil {
		return *checked
	}
	return s.rateLimitService.CheckErrorPolicy(ctx, account, status, body, model)
}

func (s *GeminiMessagesCompatService) shouldRetryGeminiUpstreamError(account *Account, statusCode int) bool {
	switch statusCode {
	case 429, 500, 502, 503, 504, 529:
		return true
	case 403:
		// GeminiCli OAuth occasionally returns 403 transiently (activation/quota propagation); allow retry.
		if account == nil || account.Type != AccountTypeOAuth {
			return false
		}
		oauthType := strings.ToLower(strings.TrimSpace(account.GetCredential("oauth_type")))
		if oauthType == "" && strings.TrimSpace(account.GetCredential("project_id")) != "" {
			// Legacy/implicit Code Assist OAuth accounts.
			oauthType = "code_assist"
		}
		return oauthType == "code_assist"
	default:
		return false
	}
}

func (s *GeminiMessagesCompatService) shouldFailoverGeminiUpstreamError(statusCode int) bool {
	switch statusCode {
	case 401, 403, 429, 529:
		return true
	default:
		return statusCode >= 500
	}
}

func (s *GeminiMessagesCompatService) poolModeSkippedFailoverError(c *gin.Context, account *Account, statusCode int, respBody []byte, upstreamRequestID string) *UpstreamFailoverError {
	if account == nil || !account.IsPoolMode() || !s.shouldFailoverGeminiUpstreamError(statusCode) {
		return nil
	}
	if s.nonOpenAIPoolRuntime != nil {
		failureCtx := context.Background()
		if c != nil && c.Request != nil {
			failureCtx = c.Request.Context()
		}
		s.nonOpenAIPoolRuntime.markFailure(failureCtx, nonOpenAIPoolSettings(failureCtx, s.settingService), account, statusCode, extractUpstreamErrorMessage(respBody), "failover")
	}
	upstreamMsg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(respBody)))
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID:            opsUpstreamProxyID(account),
		ProxyName:          opsUpstreamProxyName(account),
		Platform:           account.Platform,
		AccountID:          account.ID,
		AccountName:        account.Name,
		UpstreamStatusCode: statusCode,
		UpstreamRequestID:  upstreamRequestID,
		Kind:               "failover",
		Message:            upstreamMsg,
	})
	return &UpstreamFailoverError{
		StatusCode:             statusCode,
		ResponseBody:           respBody,
		RetryableOnSameAccount: account.IsPoolModeRetryableStatus(statusCode),
	}
}

func sleepGeminiBackoff(ctx context.Context, attempt int) error {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 10 {
		attempt = 10
	}
	delay := geminiRetryBaseDelay * time.Duration(1<<uint(attempt-1))
	if delay > geminiRetryMaxDelay {
		delay = geminiRetryMaxDelay
	}

	// +/- 20% jitter
	r := mathrand.New(mathrand.NewSource(time.Now().UnixNano()))
	jitter := time.Duration(float64(delay) * 0.2 * (r.Float64()*2 - 1))
	sleepFor := delay + jitter
	if sleepFor < 0 {
		sleepFor = 0
	}
	timer := time.NewTimer(sleepFor)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

var (
	sensitiveQueryParamRegex = regexp.MustCompile(`(?i)([?&](?:key|client_secret|access_token|refresh_token)=)[^&"\s]+`)
	upstreamEndpointRegex    = regexp.MustCompile(`(?i)(?:https?|wss?)://[^\s"'<>]+|(?:[a-z0-9-]+\.)+[a-z]{2,24}(?::\d+)?(?:/[^\s"'<>]*)?`)
	upstreamIPAddressRegex   = regexp.MustCompile(`(?i)(?:\b(?:\d{1,3}\.){3}\d{1,3}(?::\d{1,5})?(?:/[^\s"'<>]*)?|\[[0-9a-f:]+\](?::\d{1,5})?|\blocalhost(?::\d{1,5})?\b)`)
	upstreamHTMLTagRegex     = regexp.MustCompile(`(?i)<[[:space:]]*/?[[:space:]]*[a-z][^>]*>`)
	upstreamIdentityRegex    = regexp.MustCompile(`(?i)(^|[^a-z0-9])(openai|chatgpt|anthropic|claude|gemini|vertex|google|antigravity|grok|xai|x\.ai|groq|openrouter|kimi|moonshot|deepseek|minimax|bigmodel|zhipu|ollama|智谱|月之暗面|cloudflare|cloudfront|fastly|akamai|envoy|nginx|bedrock|aws|amazon|azure)([^a-z0-9]|$)`)
	retryInRegex             = regexp.MustCompile(`Please retry in ([0-9.]+)s`)
)

const safeUpstreamErrorMessage = "Upstream request failed"

// SanitizeUpstreamErrorMessageForClient applies the gateway's common client
// error policy to messages supplied by configurable failover rules.
func SanitizeUpstreamErrorMessageForClient(msg string) string {
	return sanitizeUpstreamErrorMessage(msg)
}

func sanitizeUpstreamErrorMessage(msg string) string {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return msg
	}
	msg = redactOpsPlainTextSecrets(msg)

	// Never return an HTML error page or an endpoint/host extracted from an
	// upstream error. In particular, CDN 5xx pages can contain the provider's
	// hostname, Cloudflare landing URLs, request IDs, and diagnostic markup.
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "<!doctype html") ||
		strings.Contains(lower, "<html") ||
		strings.Contains(lower, "</html") ||
		strings.Contains(lower, "cloudflare") ||
		strings.Contains(lower, "cf-ray") ||
		upstreamHTMLTagRegex.MatchString(msg) ||
		upstreamEndpointRegex.MatchString(msg) ||
		upstreamIPAddressRegex.MatchString(msg) ||
		upstreamIdentityRegex.MatchString(msg) {
		return safeUpstreamErrorMessage
	}
	return sensitiveQueryParamRegex.ReplaceAllString(msg, `$1***`)
}

func sanitizeUpstreamErrorMessageForOps(msg string) string {
	return sanitizeUpstreamErrorMessage(msg)
}

func (s *GeminiMessagesCompatService) writeGeminiMappedError(c *gin.Context, account *Account, upstreamStatus int, upstreamRequestID string, body []byte) error {
	if isGeminiCachedContentNotFound(upstreamStatus, body) {
		return s.writeClaudeError(c, http.StatusForbidden, "permission_error", "CachedContent not found (or permission denied)")
	}
	upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(body))
	upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
	upstreamDetail := ""
	if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
		maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
		if maxBytes <= 0 {
			maxBytes = 2048
		}
		upstreamDetail = truncateString(string(body), maxBytes)
	}
	setOpsUpstreamError(c, upstreamStatus, upstreamMsg, upstreamDetail)
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID:            opsUpstreamProxyID(account),
		ProxyName:          opsUpstreamProxyName(account),
		Platform:           account.Platform,
		AccountID:          account.ID,
		AccountName:        account.Name,
		UpstreamStatusCode: upstreamStatus,
		UpstreamRequestID:  upstreamRequestID,
		Kind:               "http_error",
		Message:            upstreamMsg,
		Detail:             upstreamDetail,
	})

	if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
		logger.LegacyPrintf("service.gemini_messages_compat", "[Gemini] upstream error %d: %s", upstreamStatus, truncateForLog(body, s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes))
	}

	if status, errType, errMsg, matched := applyErrorPassthroughRule(
		c,
		PlatformGemini,
		upstreamStatus,
		body,
		http.StatusBadGateway,
		"upstream_error",
		"Upstream request failed",
	); matched {
		c.JSON(status, gin.H{
			"type":  "error",
			"error": gin.H{"type": errType, "message": errMsg},
		})
		if upstreamMsg == "" {
			upstreamMsg = errMsg
		}
		if upstreamMsg == "" {
			return fmt.Errorf("upstream error: %d (passthrough rule matched)", upstreamStatus)
		}
		return fmt.Errorf("upstream error: %d (passthrough rule matched) message=%s", upstreamStatus, upstreamMsg)
	}

	var statusCode int
	var errType, errMsg string

	if mapped := mapGeminiErrorBodyToClaudeError(body); mapped != nil {
		errType = mapped.Type
		if mapped.StatusCode > 0 {
			statusCode = mapped.StatusCode
		}
	}

	switch upstreamStatus {
	case 400:
		if statusCode == 0 {
			statusCode = http.StatusBadRequest
		}
		if errType == "" {
			errType = "invalid_request_error"
		}
		if errMsg == "" {
			errMsg = "Invalid request"
		}
	case 401:
		if statusCode == 0 {
			statusCode = http.StatusBadGateway
		}
		if errType == "" {
			errType = "authentication_error"
		}
		if errMsg == "" {
			errMsg = "Upstream authentication failed, please contact administrator"
		}
	case 403:
		if statusCode == 0 {
			statusCode = http.StatusBadGateway
		}
		if errType == "" {
			errType = "permission_error"
		}
		if errMsg == "" {
			errMsg = "Upstream access forbidden, please contact administrator"
		}
	case 404:
		if statusCode == 0 {
			statusCode = http.StatusNotFound
		}
		if errType == "" {
			errType = "not_found_error"
		}
		if errMsg == "" {
			errMsg = "Resource not found"
		}
	case 429:
		if statusCode == 0 {
			statusCode = http.StatusTooManyRequests
		}
		if errType == "" {
			errType = "rate_limit_error"
		}
		if errMsg == "" {
			errMsg = "Upstream rate limit exceeded, please retry later"
		}
	case 529:
		if statusCode == 0 {
			statusCode = http.StatusServiceUnavailable
		}
		if errType == "" {
			errType = "overloaded_error"
		}
		if errMsg == "" {
			errMsg = "Upstream service overloaded, please retry later"
		}
	case 500, 502, 503, 504:
		if statusCode == 0 {
			statusCode = http.StatusBadGateway
		}
		if errType == "" {
			switch upstreamStatus {
			case 504:
				errType = "timeout_error"
			case 503:
				errType = "overloaded_error"
			default:
				errType = "api_error"
			}
		}
		if errMsg == "" {
			errMsg = "Upstream service temporarily unavailable"
		}
	default:
		if statusCode == 0 {
			statusCode = http.StatusBadGateway
		}
		if errType == "" {
			errType = "upstream_error"
		}
		if errMsg == "" {
			errMsg = "Upstream request failed"
		}
	}

	c.JSON(statusCode, gin.H{
		"type":  "error",
		"error": gin.H{"type": errType, "message": errMsg},
	})
	if upstreamMsg == "" {
		return fmt.Errorf("upstream error: %d", upstreamStatus)
	}
	return fmt.Errorf("upstream error: %d message=%s", upstreamStatus, upstreamMsg)
}

type claudeErrorMapping struct {
	Type       string
	Message    string
	StatusCode int
}

func mapGeminiErrorBodyToClaudeError(body []byte) *claudeErrorMapping {
	if len(body) == 0 {
		return nil
	}

	var parsed struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil
	}
	if strings.TrimSpace(parsed.Error.Status) == "" && parsed.Error.Code == 0 && strings.TrimSpace(parsed.Error.Message) == "" {
		return nil
	}

	mapped := &claudeErrorMapping{
		Type:    mapGeminiStatusToClaudeErrorType(parsed.Error.Status),
		Message: "",
	}
	if mapped.Type == "" {
		mapped.Type = "upstream_error"
	}

	switch strings.ToUpper(strings.TrimSpace(parsed.Error.Status)) {
	case "INVALID_ARGUMENT":
		mapped.StatusCode = http.StatusBadRequest
	case "NOT_FOUND":
		mapped.StatusCode = http.StatusNotFound
	case "RESOURCE_EXHAUSTED":
		mapped.StatusCode = http.StatusTooManyRequests
	default:
		// Keep StatusCode unset and let HTTP status mapping decide.
	}

	// Keep messages generic by default; upstream error message can be long or include sensitive fragments.
	return mapped
}

func mapGeminiStatusToClaudeErrorType(status string) string {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "INVALID_ARGUMENT":
		return "invalid_request_error"
	case "PERMISSION_DENIED":
		return "permission_error"
	case "NOT_FOUND":
		return "not_found_error"
	case "RESOURCE_EXHAUSTED":
		return "rate_limit_error"
	case "UNAUTHENTICATED":
		return "authentication_error"
	case "UNAVAILABLE":
		return "overloaded_error"
	case "INTERNAL":
		return "api_error"
	case "DEADLINE_EXCEEDED":
		return "timeout_error"
	default:
		return ""
	}
}

type geminiStreamResult struct {
	usage            *ClaudeUsage
	firstTokenMs     *int
	clientDisconnect bool
	failedOutcome    bool
	neutralOutcome   bool
}

type stickyErrorWriter struct {
	writer io.Writer
	err    error
}

func (w *stickyErrorWriter) Write(p []byte) (int, error) {
	if w == nil {
		return 0, io.ErrClosedPipe
	}
	if w.err != nil {
		return 0, w.err
	}
	if w.writer == nil {
		w.err = io.ErrClosedPipe
		return 0, w.err
	}
	n, err := w.writer.Write(p)
	if err != nil {
		w.err = err
	}
	return n, err
}

func geminiFinishReasonAllowsSuccessSideEffects(reason string) bool {
	switch strings.ToUpper(strings.TrimSpace(reason)) {
	case "STOP", "STOP_SEQUENCE", "MAX_TOKENS", "TOOL_CALL", "FUNCTION_CALL":
		return true
	default:
		return false
	}
}

func geminiResponseAllowsSuccessSideEffects(response map[string]any) bool {
	if response == nil {
		return false
	}
	return geminiFinishReasonAllowsSuccessSideEffects(extractGeminiFinishReason(response))
}

func (s *GeminiMessagesCompatService) handleNonStreamingResponse(c *gin.Context, resp *http.Response, originalModel string) (*ClaudeUsage, bool, error) {
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, false, s.writeClaudeError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
	}

	unwrappedBody, err := unwrapGeminiResponse(body)
	if err != nil {
		return nil, false, s.writeClaudeError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
	}
	s.observeGeminiPayload(c, unwrappedBody, false)
	if !geminiNativeResponseIsValid(unwrappedBody) {
		return nil, false, s.writeClaudeError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
	}

	var geminiResp map[string]any
	if err := json.Unmarshal(unwrappedBody, &geminiResp); err != nil {
		return nil, false, s.writeClaudeError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
	}

	claudeResp, usage := convertGeminiToClaudeMessage(geminiResp, originalModel, unwrappedBody, false)
	if !geminiResponseAllowsSuccessSideEffects(geminiResp) {
		_ = s.writeClaudeError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
		return usage, true, nil
	}
	c.JSON(http.StatusOK, claudeResp)

	return usage, false, nil
}

func (s *GeminiMessagesCompatService) handleStreamingResponse(c *gin.Context, resp *http.Response, startTime time.Time, originalModel string) (retResult *geminiStreamResult, retErr error) {
	guard := newStreamResourceGuard(resp, c, s.cfg, true, false)
	defer func() {
		if guard.Err() != nil {
			retErr = guard.Err()
			if retResult != nil {
				retResult.failedOutcome = true
				// The caller already uses FailedOutcome to preserve real usage
				// and suppress success side effects without a replayable error.
				retErr = nil
			}
		}
		guard.Finish()
	}()

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		return nil, errors.New("streaming not supported")
	}
	streamWriter := &stickyErrorWriter{writer: c.Writer}

	messageID := generateAnthropicMsgID()
	messageStart := map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            messageID,
			"type":          "message",
			"role":          "assistant",
			"model":         originalModel,
			"content":       []any{},
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage": map[string]any{
				"input_tokens":  0,
				"output_tokens": 0,
			},
		},
	}
	writeSSE(streamWriter, "message_start", messageStart)
	flusher.Flush()
	if streamWriter.err != nil {
		return &geminiStreamResult{
			usage:            &ClaudeUsage{},
			clientDisconnect: true,
			neutralOutcome:   true,
		}, nil
	}

	var firstTokenMs *int
	var usage ClaudeUsage
	var geminiUsage geminiUsageSnapshot
	finishReason := ""
	sawToolUse := false

	nextBlockIndex := 0
	openBlockIndex := -1
	openBlockType := ""
	var seenText geminiTextAccumulator
	var seenThought geminiTextAccumulator
	openToolIndex := -1
	openToolID := ""
	openToolName := ""
	var seenToolJSON geminiTextAccumulator
	var toolBoundary geminiToolCallBoundary

	reader := bufio.NewReader(resp.Body)
	sawPayload := false
	sawTerminal := false
	neutralOutcome := false
	streamResult := func() *geminiStreamResult {
		clientDisconnect := streamWriter.err != nil || (c != nil && c.Request != nil && c.Request.Context().Err() != nil)
		return &geminiStreamResult{
			usage:            &usage,
			firstTokenMs:     firstTokenMs,
			clientDisconnect: clientDisconnect,
			neutralOutcome:   neutralOutcome || clientDisconnect,
		}
	}
	writeSafeStreamError := func() {
		if c != nil && c.Request != nil && c.Request.Context().Err() != nil {
			return
		}
		writeSSE(streamWriter, "error", map[string]any{
			"type": "error",
			"error": map[string]string{
				"type":    "upstream_error",
				"message": safeUpstreamErrorMessage,
			},
		})
		flusher.Flush()
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			result := streamResult()
			if result.clientDisconnect {
				result.neutralOutcome = true
				return result, nil
			}
			writeSafeStreamError()
			result.failedOutcome = true
			return result, nil
		}

		if !strings.HasPrefix(line, "data:") {
			if errors.Is(err, io.EOF) {
				break
			}
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			if errors.Is(err, io.EOF) {
				break
			}
			continue
		}
		if payload == "[DONE]" {
			sawTerminal = true
			if errors.Is(err, io.EOF) {
				break
			}
			continue
		}

		s.observeGeminiPayload(c, []byte(payload), true)
		unwrappedBytes, err := unwrapGeminiResponse([]byte(payload))
		s.observeGeminiPayload(c, unwrappedBytes, true)
		if err != nil || !geminiNativeResponseIsValid(unwrappedBytes) {
			writeSafeStreamError()
			result := streamResult()
			result.failedOutcome = true
			return result, nil
		}

		var geminiResp map[string]any
		if err := json.Unmarshal(unwrappedBytes, &geminiResp); err != nil {
			writeSafeStreamError()
			result := streamResult()
			result.failedOutcome = true
			return result, nil
		}
		sawPayload = true

		if fr := extractGeminiFinishReason(geminiResp); fr != "" {
			finishReason = fr
			sawTerminal = true
			if !geminiFinishReasonAllowsSuccessSideEffects(fr) {
				neutralOutcome = true
			}
		}

		parts := extractGeminiParts(geminiResp)
		for _, part := range parts {
			if text, ok := part["text"].(string); ok && isGeminiThoughtPart(part) {
				delta := seenThought.delta(text)
				if delta == "" {
					continue
				}
				if openToolIndex >= 0 {
					writeSSE(streamWriter, "content_block_stop", map[string]any{
						"type":  "content_block_stop",
						"index": openToolIndex,
					})
					openToolIndex = -1
					openToolName = ""
					seenToolJSON.reset()
					toolBoundary = geminiToolCallBoundary{}
				}
				if openBlockType != "thinking" {
					if openBlockIndex >= 0 {
						writeSSE(streamWriter, "content_block_stop", map[string]any{
							"type":  "content_block_stop",
							"index": openBlockIndex,
						})
					}
					openBlockType = "thinking"
					openBlockIndex = nextBlockIndex
					nextBlockIndex++
					writeSSE(streamWriter, "content_block_start", map[string]any{
						"type":  "content_block_start",
						"index": openBlockIndex,
						"content_block": map[string]any{
							"type":      "thinking",
							"thinking":  "",
							"signature": "",
						},
					})
				}
				if firstTokenMs == nil {
					ms := int(time.Since(startTime).Milliseconds())
					firstTokenMs = &ms
				}
				writeSSE(streamWriter, "content_block_delta", map[string]any{
					"type":  "content_block_delta",
					"index": openBlockIndex,
					"delta": map[string]any{
						"type":     "thinking_delta",
						"thinking": delta,
					},
				})
				flusher.Flush()
				continue
			}
			if text, ok := part["text"].(string); ok && text != "" {
				// Close an open tool_use block before starting text, mirroring
				// the functionCall branch (which closes open text blocks) and
				// the chat-completions sibling's closeOpenTool(). Otherwise a
				// tool→text sequence keeps the tool_use block open while the
				// text block starts, emitting overlapping Anthropic content
				// blocks that violate the SSE contract.
				if openToolIndex >= 0 {
					writeSSE(streamWriter, "content_block_stop", map[string]any{
						"type":  "content_block_stop",
						"index": openToolIndex,
					})
					openToolIndex = -1
					openToolName = ""
					seenToolJSON.reset()
					toolBoundary = geminiToolCallBoundary{}
				}

				delta := seenText.delta(text)
				if delta == "" {
					continue
				}

				if openBlockType != "text" {
					if openBlockIndex >= 0 {
						writeSSE(streamWriter, "content_block_stop", map[string]any{
							"type":  "content_block_stop",
							"index": openBlockIndex,
						})
					}
					openBlockType = "text"
					openBlockIndex = nextBlockIndex
					nextBlockIndex++
					writeSSE(streamWriter, "content_block_start", map[string]any{
						"type":  "content_block_start",
						"index": openBlockIndex,
						"content_block": map[string]any{
							"type": "text",
							"text": "",
						},
					})
				}

				if firstTokenMs == nil {
					ms := int(time.Since(startTime).Milliseconds())
					firstTokenMs = &ms
				}
				writeSSE(streamWriter, "content_block_delta", map[string]any{
					"type":  "content_block_delta",
					"index": openBlockIndex,
					"delta": map[string]any{
						"type": "text_delta",
						"text": delta,
					},
				})
				flusher.Flush()
				continue
			}

			if fc, ok := part["functionCall"].(map[string]any); ok && fc != nil {
				name, _ := fc["name"].(string)
				args := fc["args"]
				if strings.TrimSpace(name) == "" {
					name = "tool"
				}

				// Close any open text block before tool_use.
				if openBlockIndex >= 0 {
					writeSSE(streamWriter, "content_block_stop", map[string]any{
						"type":  "content_block_stop",
						"index": openBlockIndex,
					})
					openBlockIndex = -1
					openBlockType = ""
				}

				// If we receive streamed tool args in pieces, keep a single tool block open and emit deltas.
				argsJSONText := geminiToolCallArgsJSON(args)
				if openToolIndex >= 0 && toolBoundary.startsNewBlock(openToolName, seenToolJSON.seen, argsJSONText, fc) {
					writeSSE(streamWriter, "content_block_stop", map[string]any{
						"type":  "content_block_stop",
						"index": openToolIndex,
					})
					openToolIndex = -1
					openToolName = ""
					seenToolJSON.reset()
					toolBoundary = geminiToolCallBoundary{}
				}

				if openToolIndex < 0 {
					openToolID = "toolu_" + randomHex(8)
					openToolIndex = nextBlockIndex
					openToolName = name
					nextBlockIndex++
					sawToolUse = true

					writeSSE(streamWriter, "content_block_start", map[string]any{
						"type":  "content_block_start",
						"index": openToolIndex,
						"content_block": map[string]any{
							"type":  "tool_use",
							"id":    openToolID,
							"name":  name,
							"input": map[string]any{},
						},
					})
				}

				delta := seenToolJSON.delta(argsJSONText)
				toolBoundary.observe(fc)
				if delta != "" {
					writeSSE(streamWriter, "content_block_delta", map[string]any{
						"type":  "content_block_delta",
						"index": openToolIndex,
						"delta": map[string]any{
							"type":         "input_json_delta",
							"partial_json": delta,
						},
					})
				}
				flusher.Flush()
			}
		}

		if u := geminiUsage.observe(unwrappedBytes); u != nil {
			usage = *u
		}
		if streamWriter.err != nil {
			return streamResult(), nil
		}

		// Process the final unterminated line at EOF as well.
		if errors.Is(err, io.EOF) {
			break
		}
	}

	if c != nil && c.Request != nil && c.Request.Context().Err() != nil {
		result := streamResult()
		result.clientDisconnect = true
		result.neutralOutcome = true
		return result, nil
	}
	if !sawPayload || !sawTerminal {
		if !sawPayload {
			s.markGeminiEmptyResponse(c, nil, true, "")
		}
		writeSafeStreamError()
		neutralOutcome = true
		result := streamResult()
		result.neutralOutcome = true
		return result, nil
	}
	if neutralOutcome {
		writeSafeStreamError()
		return streamResult(), nil
	}

	if openBlockIndex >= 0 {
		writeSSE(streamWriter, "content_block_stop", map[string]any{
			"type":  "content_block_stop",
			"index": openBlockIndex,
		})
	}
	if openToolIndex >= 0 {
		writeSSE(streamWriter, "content_block_stop", map[string]any{
			"type":  "content_block_stop",
			"index": openToolIndex,
		})
	}

	stopReason := mapGeminiFinishReasonToClaudeStopReason(finishReason)
	if sawToolUse {
		stopReason = "tool_use"
	}

	usageObj := map[string]any{
		"output_tokens": usage.OutputTokens,
	}
	if usage.InputTokens > 0 {
		usageObj["input_tokens"] = usage.InputTokens
	}
	writeSSE(streamWriter, "message_delta", map[string]any{
		"type": "message_delta",
		"delta": map[string]any{
			"stop_reason":   stopReason,
			"stop_sequence": nil,
		},
		"usage": usageObj,
	})
	writeSSE(streamWriter, "message_stop", map[string]any{
		"type": "message_stop",
	})
	flusher.Flush()
	if streamWriter.err != nil {
		return streamResult(), nil
	}

	return streamResult(), nil
}

func writeSSE(w io.Writer, event string, data any) {
	if event != "" {
		_, _ = fmt.Fprintf(w, "event: %s\n", event)
	}
	b, _ := json.Marshal(data)
	_, _ = fmt.Fprintf(w, "data: %s\n\n", string(b))
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func generateAnthropicMsgID() string {
	const charset = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	const idLen = 22
	randomBytes := make([]byte, idLen)
	if _, err := rand.Read(randomBytes); err != nil {
		return "msg_01" + randomHex(11)
	}
	b := make([]byte, idLen)
	for i := range b {
		b[i] = charset[int(randomBytes[i])%len(charset)]
	}
	return "msg_01" + string(b)
}

func (s *GeminiMessagesCompatService) writeClaudeError(c *gin.Context, status int, errType, message string) error {
	MarkResponseCommitted(c)
	c.JSON(status, gin.H{
		"type":  "error",
		"error": gin.H{"type": errType, "message": message},
	})
	return fmt.Errorf("%s", message)
}

func (s *GeminiMessagesCompatService) writeGoogleError(c *gin.Context, status int, message string) error {
	MarkResponseCommitted(c)
	c.JSON(status, gin.H{
		"error": gin.H{
			"code":    status,
			"message": message,
			"status":  googleapi.HTTPStatusToGoogleStatus(status),
		},
	})
	return fmt.Errorf("%s", message)
}

func unwrapIfNeeded(isOAuth bool, raw []byte) []byte {
	if !isOAuth {
		return raw
	}
	inner, err := unwrapGeminiResponse(raw)
	if err != nil {
		return raw
	}
	return inner
}

func collectGeminiSSE(body io.Reader, isOAuth bool, observers ...func([]byte)) (map[string]any, *ClaudeUsage, bool, error) {
	reader := bufio.NewReader(body)

	var last map[string]any
	var lastWithParts map[string]any
	var collectedTextParts []string // Collect all text parts for aggregation
	usage := &ClaudeUsage{}
	var geminiUsage geminiUsageSnapshot
	sawTerminal := false
	neutralOutcome := false

	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimRight(line, "\r\n")
			if strings.HasPrefix(trimmed, "data:") {
				payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
				switch payload {
				case "", "[DONE]":
					if payload == "[DONE]" {
						sawTerminal = true
						if last == nil && lastWithParts == nil {
							for _, observe := range observers {
								observe(nil)
							}
							return nil, usage, false, errors.New(safeUpstreamErrorMessage)
						}
						return mergeCollectedTextParts(pickGeminiCollectResult(last, lastWithParts), collectedTextParts), usage, neutralOutcome, nil
					}
				default:
					var parsed map[string]any
					var rawBytes []byte
					for _, observe := range observers {
						observe([]byte(payload))
					}
					if isOAuth {
						innerBytes, unwrapErr := unwrapGeminiResponse([]byte(payload))
						if unwrapErr != nil {
							return nil, usage, false, errors.New(safeUpstreamErrorMessage)
						}
						rawBytes = innerBytes
					} else {
						rawBytes = []byte(payload)
					}
					if !geminiNativeResponseIsValid(rawBytes) || json.Unmarshal(rawBytes, &parsed) != nil {
						return nil, usage, false, errors.New(safeUpstreamErrorMessage)
					}
					last = parsed
					if finishReason := extractGeminiFinishReason(parsed); finishReason != "" {
						sawTerminal = true
						if !geminiFinishReasonAllowsSuccessSideEffects(finishReason) {
							neutralOutcome = true
						}
					}
					if u := geminiUsage.observe(rawBytes); u != nil {
						usage = u
					}
					if parts := extractGeminiParts(parsed); len(parts) > 0 {
						lastWithParts = parsed
						// Collect text from each part for aggregation
						for _, part := range parts {
							if text, ok := part["text"].(string); ok && text != "" {
								collectedTextParts = append(collectedTextParts, text)
							}
						}
					}
				}
			}
		}

		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, usage, false, errors.New(safeUpstreamErrorMessage)
		}
	}

	if last == nil && lastWithParts == nil {
		for _, observe := range observers {
			observe(nil)
		}
		return nil, usage, false, errors.New(safeUpstreamErrorMessage)
	}
	if !sawTerminal {
		return nil, usage, true, errors.New(safeUpstreamErrorMessage)
	}
	return mergeCollectedTextParts(pickGeminiCollectResult(last, lastWithParts), collectedTextParts), usage, neutralOutcome, nil
}

func pickGeminiCollectResult(last map[string]any, lastWithParts map[string]any) map[string]any {
	if lastWithParts != nil {
		return lastWithParts
	}
	if last != nil {
		return last
	}
	return map[string]any{}
}

// mergeCollectedTextParts merges all collected text chunks into the final response.
// This fixes the issue where non-streaming responses only returned the last chunk
// instead of the complete aggregated text.
func mergeCollectedTextParts(response map[string]any, textParts []string) map[string]any {
	if len(textParts) == 0 {
		return response
	}

	// Join all text parts
	mergedText := strings.Join(textParts, "")

	// Deep copy response
	result := make(map[string]any)
	for k, v := range response {
		result[k] = v
	}

	// Get or create candidates
	candidates, ok := result["candidates"].([]any)
	if !ok || len(candidates) == 0 {
		candidates = []any{map[string]any{}}
	}

	// Get first candidate
	candidate, ok := candidates[0].(map[string]any)
	if !ok {
		candidate = make(map[string]any)
		candidates[0] = candidate
	}

	// Get or create content
	content, ok := candidate["content"].(map[string]any)
	if !ok {
		content = map[string]any{"role": "model"}
		candidate["content"] = content
	}

	// Get existing parts
	existingParts, ok := content["parts"].([]any)
	if !ok {
		existingParts = []any{}
	}

	// Find and update first text part, or create new one
	newParts := make([]any, 0, len(existingParts)+1)
	textUpdated := false

	for _, p := range existingParts {
		pm, ok := p.(map[string]any)
		if !ok {
			newParts = append(newParts, p)
			continue
		}
		if _, hasText := pm["text"]; hasText && !textUpdated {
			// Replace with merged text
			newPart := make(map[string]any)
			for k, v := range pm {
				newPart[k] = v
			}
			newPart["text"] = mergedText
			newParts = append(newParts, newPart)
			textUpdated = true
		} else {
			newParts = append(newParts, pm)
		}
	}

	if !textUpdated {
		newParts = append([]any{map[string]any{"text": mergedText}}, newParts...)
	}

	content["parts"] = newParts
	result["candidates"] = candidates

	return result
}

type geminiNativeStreamResult struct {
	usage            *ClaudeUsage
	firstTokenMs     *int
	clientDisconnect bool
	failedOutcome    bool
	neutralOutcome   bool
}

func geminiNativeResponseIsValid(body []byte) bool {
	return !openAIPassthroughResponseIsUnsafe(body)
}

func isGeminiInsufficientScope(headers http.Header, body []byte) bool {
	if strings.Contains(strings.ToLower(headers.Get("Www-Authenticate")), "insufficient_scope") {
		return true
	}
	lower := strings.ToLower(string(body))
	return strings.Contains(lower, "insufficient authentication scopes") || strings.Contains(lower, "access_token_scope_insufficient")
}

func estimateGeminiCountTokens(reqBody []byte) int {
	total := 0

	// systemInstruction.parts[].text
	gjson.GetBytes(reqBody, "systemInstruction.parts").ForEach(func(_, part gjson.Result) bool {
		if t := strings.TrimSpace(part.Get("text").String()); t != "" {
			total += estimateTokensForText(t)
		}
		return true
	})

	// contents[].parts[].text
	gjson.GetBytes(reqBody, "contents").ForEach(func(_, content gjson.Result) bool {
		content.Get("parts").ForEach(func(_, part gjson.Result) bool {
			if t := strings.TrimSpace(part.Get("text").String()); t != "" {
				total += estimateTokensForText(t)
			}
			return true
		})
		return true
	})

	if total < 0 {
		return 0
	}
	return total
}

func estimateTokensForText(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	runes := []rune(s)
	if len(runes) == 0 {
		return 0
	}
	ascii := 0
	for _, r := range runes {
		if r <= 0x7f {
			ascii++
		}
	}
	asciiRatio := float64(ascii) / float64(len(runes))
	if asciiRatio >= 0.8 {
		// Roughly 4 chars per token for English-like text.
		return (len(runes) + 3) / 4
	}
	// For CJK-heavy text, approximate 1 rune per token.
	return len(runes)
}

type UpstreamHTTPResult struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
}

func (s *GeminiMessagesCompatService) handleNativeNonStreamingResponse(c *gin.Context, resp *http.Response, isOAuth bool) (*ClaudeUsage, bool, error) {
	if s.cfg != nil && s.cfg.Gateway.GeminiDebugResponseHeaders {
		logger.LegacyPrintf("service.gemini_messages_compat", "[GeminiAPI] ========== Response Headers ==========")
		for key, values := range resp.Header {
			if strings.HasPrefix(strings.ToLower(key), "x-ratelimit") {
				logger.LegacyPrintf("service.gemini_messages_compat", "[GeminiAPI] %s: %v", key, values)
			}
		}
		logger.LegacyPrintf("service.gemini_messages_compat", "[GeminiAPI] ========================================")
	}

	respBody, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
	if err != nil {
		return nil, false, err
	}

	if isOAuth {
		unwrappedBody, uwErr := unwrapGeminiResponse(respBody)
		if uwErr != nil {
			return nil, false, &UpstreamFailoverError{
				StatusCode:   http.StatusBadGateway,
				ResponseBody: respBody,
				Message:      safeUpstreamErrorMessage,
			}
		}
		respBody = unwrappedBody
	}

	s.observeGeminiPayload(c, respBody, false)
	if !geminiNativeResponseIsValid(respBody) {
		return nil, false, &UpstreamFailoverError{
			StatusCode:   http.StatusBadGateway,
			ResponseBody: respBody,
			Message:      safeUpstreamErrorMessage,
		}
	}
	if sig, ok := detectGeminiResponseSignalInBody(respBody); ok {
		s.markGeminiResponseSignal(c, nil, sig, false, "")
	} else if isGeminiEmptyResponseBody(respBody) {
		s.markGeminiEmptyResponse(c, nil, false, "")
	}

	responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)

	contentType := responseheaders.SafeContentType(resp.Header.Get("Content-Type"), "application/json")
	c.Data(resp.StatusCode, contentType, respBody)

	if u := extractGeminiUsage(respBody); u != nil {
		return u, !geminiFinishReasonAllowsSuccessSideEffects(strings.TrimSpace(gjson.GetBytes(respBody, "candidates.0.finishReason").String())), nil
	}
	return &ClaudeUsage{}, !geminiFinishReasonAllowsSuccessSideEffects(strings.TrimSpace(gjson.GetBytes(respBody, "candidates.0.finishReason").String())), nil
}

func (s *GeminiMessagesCompatService) handleNativeStreamingResponse(c *gin.Context, resp *http.Response, startTime time.Time, isOAuth bool) (retResult *geminiNativeStreamResult, retErr error) {
	guard := newStreamResourceGuard(resp, c, s.cfg, true, true)
	defer func() {
		if guard.Err() != nil {
			retErr = guard.Err()
			if retResult != nil {
				retResult.failedOutcome = true
				// The caller already uses FailedOutcome to preserve real usage
				// and suppress success side effects without a replayable error.
				retErr = nil
			}
		}
		guard.Finish()
	}()

	if s.cfg != nil && s.cfg.Gateway.GeminiDebugResponseHeaders {
		logger.LegacyPrintf("service.gemini_messages_compat", "[GeminiAPI] ========== Streaming Response Headers ==========")
		for key, values := range resp.Header {
			if strings.HasPrefix(strings.ToLower(key), "x-ratelimit") {
				logger.LegacyPrintf("service.gemini_messages_compat", "[GeminiAPI] %s: %v", key, values)
			}
		}
		logger.LegacyPrintf("service.gemini_messages_compat", "[GeminiAPI] ====================================================")
	}

	if s.responseHeaderFilter != nil {
		responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	}

	c.Status(resp.StatusCode)
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	contentType := responseheaders.SafeContentType(resp.Header.Get("Content-Type"), "text/event-stream; charset=utf-8")
	c.Header("Content-Type", contentType)

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		return nil, errors.New("streaming not supported")
	}

	reader := bufio.NewReader(resp.Body)
	usage := &ClaudeUsage{}
	var geminiUsage geminiUsageSnapshot
	var firstTokenMs *int
	clientDisconnected := false
	sawPayload := false
	sawTerminal := false
	neutralOutcome := false
	var bestSignal geminiResponseSignal
	var fallback geminiSSEFallbackBody
	streamResult := func() *geminiNativeStreamResult {
		return &geminiNativeStreamResult{
			usage:            usage,
			firstTokenMs:     firstTokenMs,
			clientDisconnect: clientDisconnected,
			neutralOutcome:   neutralOutcome,
		}
	}
	writeDownstream := func(value string) {
		if clientDisconnected {
			return
		}
		if _, err := io.WriteString(c.Writer, value); err != nil {
			clientDisconnected = true
			return
		}
		flusher.Flush()
	}
	writeSafeStreamError := func() {
		if clientDisconnected {
			return
		}
		MarkResponseCommitted(c)
		writeDownstream("data: {\"error\":{\"code\":502,\"message\":\"Upstream request failed\",\"status\":\"BAD_GATEWAY\"}}\n\n")
	}

	for {
		line, err := reader.ReadString('\n')
		// A non-EOF read error may return an incomplete line; never bill or forward it.
		if len(line) > 0 && (err == nil || errors.Is(err, io.EOF)) {
			trimmed := strings.TrimRight(line, "\r\n")
			if strings.HasPrefix(trimmed, "data:") {
				payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
				// Keepalive / done markers
				if payload == "" {
					writeDownstream(line)
				} else if payload == "[DONE]" {
					sawTerminal = true
					writeDownstream(line)
				} else {
					var rawToWrite string
					rawToWrite = payload

					var rawBytes []byte
					if isOAuth {
						innerBytes, err := unwrapGeminiResponse([]byte(payload))
						if err != nil {
							writeSafeStreamError()
							result := streamResult()
							result.failedOutcome = true
							return result, nil
						}
						rawToWrite = string(innerBytes)
						rawBytes = innerBytes
					} else {
						rawBytes = []byte(payload)
					}
					s.observeGeminiPayload(c, rawBytes, true)
					if !geminiNativeResponseIsValid(rawBytes) {
						writeSafeStreamError()
						result := streamResult()
						result.failedOutcome = true
						return result, nil
					}
					if sig, ok := detectGeminiResponseSignal(rawBytes); ok && sig.Kind > bestSignal.Kind {
						bestSignal = sig
					}
					sawPayload = true
					if finishReason := strings.TrimSpace(gjson.GetBytes(rawBytes, "candidates.0.finishReason").String()); finishReason != "" {
						sawTerminal = true
						if !geminiFinishReasonAllowsSuccessSideEffects(finishReason) {
							neutralOutcome = true
						}
					}

					if u := geminiUsage.observe(rawBytes); u != nil {
						usage = u
					}

					if firstTokenMs == nil {
						ms := int(time.Since(startTime).Milliseconds())
						firstTokenMs = &ms
					}

					if isOAuth {
						// SSE format requires double newline (\n\n) to separate events
						writeDownstream("data: " + rawToWrite + "\n\n")
					} else {
						// Pass-through for AI Studio responses.
						writeDownstream(line)
					}
				}
			} else if strings.TrimSpace(trimmed) == "" {
				writeDownstream(line)
			} else if strings.HasPrefix(strings.TrimSpace(trimmed), ":") {
				if !downstreamRejectsSSEComments(c) {
					writeDownstream(":\n")
				}
			} else {
				if !sawPayload {
					fallback.AddLine(trimmed)
				}
				writeSafeStreamError()
				result := streamResult()
				result.failedOutcome = true
				return result, nil
			}
		}

		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if clientDisconnected || (c != nil && c.Request != nil && c.Request.Context().Err() != nil) {
				clientDisconnected = true
				neutralOutcome = true
				return streamResult(), nil
			}
			writeSafeStreamError()
			result := streamResult()
			result.failedOutcome = true
			return result, nil
		}
	}
	if bestSignal.Kind != geminiSignalNone {
		s.markGeminiResponseSignal(c, nil, bestSignal, true, "")
	} else if !sawPayload {
		s.finalizeGeminiSSESignal(c, nil, true, "", bestSignal, false, &fallback)
	}

	if clientDisconnected || (c != nil && c.Request != nil && c.Request.Context().Err() != nil) {
		clientDisconnected = true
		neutralOutcome = true
		return streamResult(), nil
	}
	if !sawPayload || !sawTerminal {
		writeSafeStreamError()
		neutralOutcome = true
		return streamResult(), nil
	}
	return streamResult(), nil
}

// ForwardAIStudioGET forwards a GET request to AI Studio (generativelanguage.googleapis.com) for
// endpoints like /v1beta/models and /v1beta/models/{model}.
//
// This is used to support Gemini SDKs that call models listing endpoints before generation.
func (s *GeminiMessagesCompatService) ForwardAIStudioGET(ctx context.Context, account *Account, path string) (*UpstreamHTTPResult, error) {
	if account == nil {
		return nil, errors.New("account is nil")
	}
	path = strings.TrimSpace(path)
	if path == "" || !strings.HasPrefix(path, "/") {
		return nil, errors.New("invalid path")
	}

	baseURL := account.GetGeminiBaseURL(geminicli.AIStudioBaseURL)
	normalizedBaseURL, err := s.validateUpstreamBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	fullURL := strings.TrimRight(normalizedBaseURL, "/") + path

	var proxyURL string
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, err
	}

	switch account.Type {
	case AccountTypeAPIKey:
		apiKey := strings.TrimSpace(account.GetCredential("api_key"))
		if apiKey == "" {
			return nil, errors.New("gemini api_key not configured")
		}
		req.Header.Set("x-goog-api-key", apiKey)
	case AccountTypeOAuth:
		if s.tokenProvider == nil {
			return nil, errors.New("gemini token provider not configured")
		}
		accessToken, err := s.tokenProvider.GetAccessToken(ctx, account)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+accessToken)
	default:
		return nil, fmt.Errorf("unsupported account type: %s", account.Type)
	}

	resp, err := s.httpUpstream.DoWithTLS(req, proxyURL, account.ID, account.Concurrency, s.resolveTLSProfile(account))
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	wwwAuthenticate := resp.Header.Get("Www-Authenticate")
	filteredHeaders := responseheaders.FilterHeaders(resp.Header, s.responseHeaderFilter)
	if wwwAuthenticate != "" {
		filteredHeaders.Set("Www-Authenticate", wwwAuthenticate)
	}
	return &UpstreamHTTPResult{
		StatusCode: resp.StatusCode,
		Headers:    filteredHeaders,
		Body:       body,
	}, nil
}

// unwrapGeminiResponse 解包 Gemini OAuth 响应中的 response 字段
// 使用 gjson 零拷贝提取，避免完整 Unmarshal+Marshal
func unwrapGeminiResponse(raw []byte) ([]byte, error) {
	result := gjson.GetBytes(raw, "response")
	if result.Exists() && result.Type == gjson.JSON {
		return []byte(result.Raw), nil
	}
	return raw, nil
}

func convertGeminiToClaudeMessage(geminiResp map[string]any, originalModel string, rawData []byte, includeInlineData bool, observeTool ...func(string, string)) (map[string]any, *ClaudeUsage) {
	usage := extractGeminiUsage(rawData)
	if usage == nil {
		usage = &ClaudeUsage{}
	}

	contentBlocks := make([]any, 0)
	sawToolUse := false
	if candidates, ok := geminiResp["candidates"].([]any); ok && len(candidates) > 0 {
		if cand, ok := candidates[0].(map[string]any); ok {
			if content, ok := cand["content"].(map[string]any); ok {
				if parts, ok := content["parts"].([]any); ok {
					for _, part := range parts {
						pm, ok := part.(map[string]any)
						if !ok {
							continue
						}
						if text, ok := pm["text"].(string); ok && text != "" && !isGeminiThoughtPart(pm) {
							contentBlocks = append(contentBlocks, map[string]any{
								"type": "text",
								"text": text,
							})
						}
						if inlineData, ok := pm["inlineData"].(map[string]any); includeInlineData && ok {
							mimeType, _ := inlineData["mimeType"].(string)
							data, _ := inlineData["data"].(string)
							if isGeminiInlineImageMIMEType(mimeType) && isValidGeminiInlineBase64(data) {
								contentBlocks = append(contentBlocks, map[string]any{
									"type": "text",
									"text": fmt.Sprintf("![image](data:%s;base64,%s)", mimeType, data),
								})
							}
						}
						if fc, ok := pm["functionCall"].(map[string]any); ok {
							name, _ := fc["name"].(string)
							if strings.TrimSpace(name) == "" {
								name = "tool"
							}
							args := fc["args"]
							sawToolUse = true
							toolID := "toolu_" + randomHex(8)
							if len(observeTool) > 0 {
								signature, _ := pm["thoughtSignature"].(string)
								observeTool[0](toolID, signature)
							}
							contentBlocks = append(contentBlocks, map[string]any{
								"type":  "tool_use",
								"id":    toolID,
								"name":  name,
								"input": args,
							})
						}
					}
				}
			}
		}
	}

	stopReason := mapGeminiFinishReasonToClaudeStopReason(extractGeminiFinishReason(geminiResp))
	if sawToolUse {
		stopReason = "tool_use"
	}

	resp := map[string]any{
		"id":            generateAnthropicMsgID(),
		"type":          "message",
		"role":          "assistant",
		"model":         originalModel,
		"content":       contentBlocks,
		"stop_reason":   stopReason,
		"stop_sequence": nil,
		"usage":         geminiClaudeUsagePayload(usage),
	}

	return resp, usage
}

func geminiClaudeUsagePayload(usage *ClaudeUsage) map[string]any {
	return map[string]any{"input_tokens": usage.InputTokens, "output_tokens": usage.OutputTokens}
}

func isGeminiInlineImageMIMEType(mimeType string) bool {
	switch mimeType {
	case "image/gif", "image/jpeg", "image/png", "image/webp":
		return true
	default:
		return false
	}
}

func isValidGeminiInlineBase64(data string) bool {
	if data == "" {
		return false
	}
	_, err := base64.StdEncoding.DecodeString(data)
	return err == nil
}

func extractGeminiUsage(data []byte) *ClaudeUsage {
	var usage geminiUsageSnapshot
	return usage.observe(data)
}

type geminiUsageSnapshot struct {
	antigravity.GeminiUsageSnapshot
}

func (snapshot *geminiUsageSnapshot) observe(data []byte) *ClaudeUsage {
	return snapshot.observeUsagePaths(data, false, "usageMetadata", "usage_metadata", "usage", "interaction.usage", "interaction.usage_metadata", "interaction.usageMetadata")
}

var geminiInteractionUsagePaths = [...]string{
	"usageMetadata", "usage_metadata", "usage",
	"interaction.usageMetadata", "interaction.usage_metadata", "interaction.usage",
}

// Even an unknown usage format prevents replay. A broken response can still
// contain a complete usage object, but a cut-off number is not a usage count.
func geminiInteractionErrorUsage(data []byte) (*ClaudeUsage, bool) {
	var valid []string
	present := false
	for _, path := range geminiInteractionUsagePaths {
		v := gjson.GetBytes(data, path)
		if v.Type == gjson.Null {
			continue
		}
		present = true
		if v.IsObject() && gjson.Valid(v.Raw) {
			valid = append(valid, path)
		}
	}
	var snapshot geminiUsageSnapshot
	return snapshot.observeUsagePaths(data, true, valid...), present
}

// A relay may include only input counters on the envelope and final output
// counters inside the interaction. Overlay cumulative fields, never add them.
func (snapshot *geminiUsageSnapshot) observeInteraction(data []byte) *ClaudeUsage {
	return snapshot.observeUsagePaths(data, true, geminiInteractionUsagePaths[:]...)
}

func (snapshot *geminiUsageSnapshot) observeUsagePaths(data []byte, merge bool, paths ...string) *ClaudeUsage {
	var usage antigravity.ClaudeUsage
	var updated bool
	for _, path := range paths {
		if v := gjson.GetBytes(data, path); v.IsObject() {
			if next, ok := snapshot.Observe(v); ok {
				usage, updated = next, true
				if !merge {
					break
				}
			}
		}
	}
	if !updated {
		return nil
	}
	return &ClaudeUsage{
		InputTokens:          usage.InputTokens,
		OutputTokens:         usage.OutputTokens,
		CacheReadInputTokens: usage.CacheReadInputTokens,
		ImageOutputTokens:    usage.ImageOutputTokens,
	}
}

func asInt(v any) (int, bool) {
	switch t := v.(type) {
	case float64:
		return int(t), true
	case int:
		return t, true
	case int64:
		return int(t), true
	case json.Number:
		i, err := t.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	default:
		return 0, false
	}
}

func (s *GeminiMessagesCompatService) handleGeminiUpstreamError(ctx context.Context, account *Account, statusCode int, headers http.Header, body []byte, requestedModel ...string) {
	if geminiBoundPoolRetryable(ctx, account, statusCode) {
		return
	}
	if isGeminiCachedContentNotFound(statusCode, body) {
		return
	}
	if matchedTempUnschedulableScope(account, statusCode, body) == "model" {
		if s.rateLimitService != nil {
			s.rateLimitService.HandleUpstreamError(ctx, account, statusCode, headers, body, requestedModel...)
		}
		return
	}
	if account != nil && account.IsPoolMode() && nonOpenAIPoolPlatform(account.Platform) {
		if s.nonOpenAIPoolRuntime != nil && shouldNonOpenAIPoolFailoverStatus(statusCode) {
			// Gemini/Antigravity failures are isolated from the existing daily quota state.
			s.nonOpenAIPoolRuntime.markFailure(ctx, nonOpenAIPoolSettings(ctx, s.settingService), account, statusCode, extractUpstreamErrorMessage(body), "upstream_failure")
		}
		// Match the established OpenAI pool-mode contract: keep the current
		// request's retry/failover budget, but do not persist the provider's
		// ordinary hard rate-limit or error state for this pool account.
		return
	}
	// 遵守自定义错误码策略：未命中则跳过所有限流处理
	if !account.ShouldHandleErrorCode(statusCode) {
		return
	}
	if s.rateLimitService != nil && (statusCode == 401 || statusCode == 403 || statusCode == 529) {
		s.rateLimitService.HandleUpstreamError(ctx, account, statusCode, headers, body, requestedModel...)
		return
	}
	if statusCode != 429 {
		return
	}

	oauthType := account.GeminiOAuthType()
	tierID := account.GeminiTierID()
	projectID := strings.TrimSpace(account.GetCredential("project_id"))
	isCodeAssist := account.IsGeminiCodeAssist()

	resetAt := ParseGeminiRateLimitResetTime(body)
	if resetAt == nil && account.IsGemini() && account.Type == AccountTypeAPIKey {
		resetAt = parseGeminiSubsecondRetryResetTime(body)
	}
	if resetAt == nil {
		// 根据账号类型使用不同的默认重置时间
		var ra time.Time
		if isCodeAssist || oauthType == "google_one" {
			// Gemini CLI / Google One: fallback cooldown by tier
			cooldown := geminiCooldownForTier(tierID)
			if s.rateLimitService != nil {
				cooldown = s.rateLimitService.GeminiCooldown(ctx, account)
			}
			ra = time.Now().Add(cooldown)
			if isCodeAssist {
				logger.LegacyPrintf("service.gemini_messages_compat", "[Gemini 429] Account %d (Code Assist, tier=%s, project=%s) rate limited, cooldown=%v", account.ID, tierID, projectID, time.Until(ra).Truncate(time.Second))
			} else {
				logger.LegacyPrintf("service.gemini_messages_compat", "[Gemini 429] Account %d (Google One OAuth, tier=%s, project=%s) rate limited, cooldown=%v", account.ID, tierID, projectID, time.Until(ra).Truncate(time.Second))
			}
		} else if account.IsVertexServiceAccount() || account.IsThirdPartyGeminiAPIKey() {
			if account.IsVertexServiceAccount() && isVertexSharedCapacity429(body) {
				return
			}
			ra = time.Now().Add(geminiVertexFallbackCooldown)
		} else {
			// API Key / AI Studio OAuth: PST 午夜
			if ts := nextGeminiDailyResetUnix(); ts != nil {
				ra = time.Unix(*ts, 0)
				logger.LegacyPrintf("service.gemini_messages_compat", "[Gemini 429] Account %d (API Key/AI Studio, type=%s) rate limited, reset at PST midnight (%v)", account.ID, account.Type, ra)
			} else {
				// 兜底：5 分钟
				ra = time.Now().Add(5 * time.Minute)
				logger.LegacyPrintf("service.gemini_messages_compat", "[Gemini 429] Account %d rate limited, fallback to 5min", account.ID)
			}
		}
		_ = s.accountRepo.SetRateLimited(ctx, account.ID, ra)
		return
	}

	// 使用解析到的重置时间
	resetTime := time.Unix(*resetAt, 0)
	_ = s.accountRepo.SetRateLimited(ctx, account.ID, resetTime)
	logger.LegacyPrintf("service.gemini_messages_compat", "[Gemini 429] Account %d rate limited until %v (oauth_type=%s, tier=%s)",
		account.ID, resetTime, oauthType, tierID)
}

// ParseGeminiRateLimitResetTime 解析 Gemini 格式的 429 响应，返回重置时间的 Unix 时间戳
func ParseGeminiRateLimitResetTime(body []byte) *int64 {
	// 第一阶段：gjson 结构化提取
	errMsg := gjson.GetBytes(body, "error.message").String()
	if looksLikeGeminiDailyQuota(errMsg) {
		if ts := nextGeminiDailyResetUnix(); ts != nil {
			return ts
		}
	}

	// 遍历 error.details 查找 quotaResetDelay
	var found *int64
	gjson.GetBytes(body, "error.details").ForEach(func(_, detail gjson.Result) bool {
		if detail.Get("@type").String() == geminiRetryInfoTypeURL {
			if delay, err := time.ParseDuration(detail.Get("retryDelay").String()); err == nil && delay > 0 {
				if delay > geminiRetryInfoMaxDelay {
					delay = geminiRetryInfoMaxDelay
				}
				ts := time.Now().Unix() + int64(math.Ceil(delay.Seconds()))
				found = &ts
				return false
			}
		}
		v := detail.Get("metadata.quotaResetDelay").String()
		if v == "" {
			return true
		}
		if dur, err := time.ParseDuration(v); err == nil {
			// Use ceil to avoid undercounting fractional seconds (e.g. 10.1s should not become 10s),
			// which can affect scheduling decisions around thresholds (like 10s).
			ts := time.Now().Unix() + int64(math.Ceil(dur.Seconds()))
			found = &ts
			return false
		}
		return true
	})
	if found != nil {
		return found
	}

	// 第二阶段：regex 回退匹配 "Please retry in Xs"
	matches := retryInRegex.FindStringSubmatch(string(body))
	if len(matches) == 2 {
		if dur, err := time.ParseDuration(matches[1] + "s"); err == nil {
			ts := time.Now().Unix() + int64(math.Ceil(dur.Seconds()))
			return &ts
		}
	}

	return nil
}

func looksLikeGeminiDailyQuota(message string) bool {
	m := strings.ToLower(message)
	if strings.Contains(m, "per day") || strings.Contains(m, "requests per day") || strings.Contains(m, "quota") && strings.Contains(m, "per day") {
		return true
	}
	return false
}

func nextGeminiDailyResetUnix() *int64 {
	reset := geminiDailyResetTime(time.Now())
	ts := reset.Unix()
	return &ts
}

func ensureGeminiFunctionCallThoughtSignatures(body []byte) []byte {
	// Fast path: only run when functionCall is present.
	if !bytes.Contains(body, []byte(`"functionCall"`)) {
		return body
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return body
	}

	contentsAny, ok := payload["contents"].([]any)
	if !ok || len(contentsAny) == 0 {
		return body
	}

	modified := false
	for _, c := range contentsAny {
		cm, ok := c.(map[string]any)
		if !ok {
			continue
		}
		partsAny, ok := cm["parts"].([]any)
		if !ok || len(partsAny) == 0 {
			continue
		}
		for _, p := range partsAny {
			pm, ok := p.(map[string]any)
			if !ok || pm == nil {
				continue
			}
			if fc, ok := pm["functionCall"].(map[string]any); !ok || fc == nil {
				continue
			}
			ts, _ := pm["thoughtSignature"].(string)
			if strings.TrimSpace(ts) == "" {
				pm["thoughtSignature"] = geminiDummyThoughtSignature
				modified = true
			}
		}
	}

	if !modified {
		return body
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return body
	}
	return b
}

func extractGeminiFinishReason(geminiResp map[string]any) string {
	if candidates, ok := geminiResp["candidates"].([]any); ok && len(candidates) > 0 {
		if cand, ok := candidates[0].(map[string]any); ok {
			if fr, ok := cand["finishReason"].(string); ok {
				return fr
			}
		}
	}
	return ""
}

func extractGeminiParts(geminiResp map[string]any) []map[string]any {
	if candidates, ok := geminiResp["candidates"].([]any); ok && len(candidates) > 0 {
		if cand, ok := candidates[0].(map[string]any); ok {
			if content, ok := cand["content"].(map[string]any); ok {
				if partsAny, ok := content["parts"].([]any); ok && len(partsAny) > 0 {
					out := make([]map[string]any, 0, len(partsAny))
					for _, p := range partsAny {
						pm, ok := p.(map[string]any)
						if !ok {
							continue
						}
						out = append(out, pm)
					}
					return out
				}
			}
		}
	}
	return nil
}

func computeGeminiTextDelta(seen, incoming string) (delta, newSeen string) {
	incoming = strings.TrimSuffix(incoming, "\u0000")
	if incoming == "" {
		return "", seen
	}

	// Cumulative mode: incoming contains full text so far.
	if strings.HasPrefix(incoming, seen) {
		return strings.TrimPrefix(incoming, seen), incoming
	}
	// Duplicate/rewind: ignore.
	if strings.HasPrefix(seen, incoming) {
		return "", seen
	}
	// Delta mode: treat incoming as incremental chunk.
	return incoming, seen + incoming
}

func mapGeminiFinishReasonToClaudeStopReason(finishReason string) string {
	switch strings.ToUpper(strings.TrimSpace(finishReason)) {
	case "MAX_TOKENS":
		return "max_tokens"
	case "STOP":
		return "end_turn"
	default:
		return "end_turn"
	}
}

var geminiSubsecondRetryRE = regexp.MustCompile(`Please retry in ([0-9.]+(?:ms|us|µs|μs|ns))[.,]?(?:\s|$)`)

func parseGeminiSubsecondRetryResetTime(body []byte) *int64 {
	msg := gjson.GetBytes(body, "error.message")
	match := geminiSubsecondRetryRE.FindStringSubmatch(msg.Str)
	if match == nil {
		return nil
	}
	dur, err := time.ParseDuration(match[1])
	if err != nil || dur <= 0 {
		return nil
	}
	deadline := time.Now().Add(min(dur, geminiRetryInfoMaxDelay))
	ts := deadline.Unix()
	if deadline.Nanosecond() != 0 {
		ts++
	}
	return &ts
}

func convertClaudeMessagesToGeminiGenerateContent(body []byte, vertex ...bool) ([]byte, error) {
	return buildGeminiGenerateContent(body, stripClaudeBillingHeaderLine, vertex...)
}

func buildGeminiGenerateContent(body []byte, filter func(string) string, vertex ...bool) ([]byte, error) {
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}

	toolUseIDToName := make(map[string]string)

	systemText := extractClaudeSystemText(req["system"], filter)
	contents, err := convertClaudeMessagesToGeminiContents(req["messages"], toolUseIDToName, gemini.SupportsMultimodalFunctionResponses(fmt.Sprint(req["model"])))
	if err != nil {
		return nil, err
	}

	out := make(map[string]any)
	if systemText != "" {
		out["systemInstruction"] = map[string]any{
			"parts": []any{map[string]any{"text": systemText}},
		}
	}
	out["contents"] = contents

	if tools := convertClaudeToolsToGeminiTools(req["tools"], vertex...); tools != nil {
		out["tools"] = tools
	}

	generationConfig := convertClaudeGenerationConfig(req)
	if generationConfig != nil {
		out["generationConfig"] = generationConfig
	}

	stripGeminiFunctionIDs(out)
	return json.Marshal(out)
}

func stripGeminiFunctionIDs(req map[string]any) {
	// Defensive cleanup: some upstreams reject unexpected `id` fields in functionCall/functionResponse.
	contents, ok := req["contents"].([]any)
	if !ok {
		return
	}
	for _, c := range contents {
		cm, ok := c.(map[string]any)
		if !ok {
			continue
		}
		contentParts, ok := cm["parts"].([]any)
		if !ok {
			continue
		}
		for _, p := range contentParts {
			pm, ok := p.(map[string]any)
			if !ok {
				continue
			}
			if fc, ok := pm["functionCall"].(map[string]any); ok && fc != nil {
				delete(fc, "id")
			}
			if fr, ok := pm["functionResponse"].(map[string]any); ok && fr != nil {
				delete(fr, "id")
			}
		}
	}
}

func stripClaudeBillingHeaderLine(text string) string {
	if !strings.HasPrefix(text, claudeCodeBillingHeaderPrefix+": ") {
		return text
	}
	end := strings.IndexAny(text, "\r\n")
	if end < 0 {
		return ""
	}
	if strings.HasPrefix(text[end:], "\r\n") {
		end++
	}
	return text[end+1:]
}

func extractClaudeSystemText(system any, filter func(string) string) string {
	switch v := system.(type) {
	case string:
		if filter != nil {
			v = filter(v)
		}
		return strings.TrimSpace(v)
	case []any:
		var parts []string
		for _, p := range v {
			pm, ok := p.(map[string]any)
			if !ok {
				continue
			}
			if t, _ := pm["type"].(string); t != "text" {
				continue
			}
			text, _ := pm["text"].(string)
			if filter != nil {
				text = filter(text)
			}
			if strings.TrimSpace(text) != "" {
				parts = append(parts, text)
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	default:
		return ""
	}
}

func convertClaudeMessagesToGeminiContents(messages any, toolUseIDToName map[string]string, multimodal ...bool) ([]any, error) {
	arr, ok := messages.([]any)
	if !ok {
		return nil, errors.New("messages must be an array")
	}

	out := make([]any, 0, len(arr))
	for _, m := range arr {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		role, _ := mm["role"].(string)
		role = strings.ToLower(strings.TrimSpace(role))
		gRole := "user"
		if role == "assistant" {
			gRole = "model"
		}

		parts := make([]any, 0)
		droppedThinking := false
		switch content := mm["content"].(type) {
		case string:
			// 字符串形式的 content，保留所有内容（包括空白）
			parts = append(parts, map[string]any{"text": content})
		case []any:
			// 如果只有一个 block，不过滤空白（让上游 API 报错）
			singleBlock := len(content) == 1

			for _, block := range content {
				bm, ok := block.(map[string]any)
				if !ok {
					continue
				}
				// 历史思考块不回传给 Gemini：Gemini 的思考连续性由 thoughtSignature 承载。
				if bt, _ := bm["type"].(string); bt == "thinking" || bt == "redacted_thinking" {
					droppedThinking = true
					continue
				}
				bt, _ := bm["type"].(string)
				switch bt {
				case "text":
					if text, ok := bm["text"].(string); ok {
						// 单个 block 时保留所有内容（包括空白）
						// 多个 blocks 时过滤掉空白
						if singleBlock || strings.TrimSpace(text) != "" {
							parts = append(parts, map[string]any{"text": text})
						}
					}
				case "tool_use":
					id, _ := bm["id"].(string)
					name, _ := bm["name"].(string)
					if strings.TrimSpace(id) != "" && strings.TrimSpace(name) != "" {
						toolUseIDToName[id] = name
					}
					signature, _ := bm["signature"].(string)
					signature = strings.TrimSpace(signature)
					if signature == "" {
						signature = geminiDummyThoughtSignature
					}
					parts = append(parts, map[string]any{
						"thoughtSignature": signature,
						"functionCall": map[string]any{
							"name": name,
							"args": bm["input"],
						},
					})
				case "tool_result":
					toolUseID, _ := bm["tool_use_id"].(string)
					name := toolUseIDToName[toolUseID]
					if name == "" {
						name = "tool"
					}
					response := map[string]any{
						"name": name,
						"response": map[string]any{
							"content": extractClaudeContentText(bm["content"]),
						},
					}
					parts = append(parts, map[string]any{"functionResponse": response})
					if blocks, ok := bm["content"].([]any); ok {
						for _, block := range blocks {
							image, ok := block.(map[string]any)
							if !ok || (image["type"] != "image" && image["type"] != "document" && image["type"] != "audio") {
								continue
							}
							source, ok := image["source"].(map[string]any)
							if !ok || source["type"] != "base64" {
								return nil, fmt.Errorf("Gemini tool result requires inline base64 images")
							}
							mime, _ := source["media_type"].(string)
							data, _ := source["data"].(string)
							allowedMIME := isGeminiInlineImageMIMEType(mime)
							if image["type"] == "document" {
								allowedMIME = mime == "application/pdf" || mime == "text/plain"
							}
							if image["type"] == "audio" {
								switch mime {
								case "audio/wav", "audio/x-wav", "audio/mpeg", "audio/mp3", "audio/aiff", "audio/aac", "audio/ogg", "audio/flac":
									allowedMIME = true
								}
							}
							if !allowedMIME || len(data) > 16<<20 || !isValidGeminiInlineBase64(data) {
								return nil, fmt.Errorf("invalid Gemini tool result image")
							}
							media := map[string]any{"inlineData": map[string]any{"mimeType": mime, "data": data}}
							if len(multimodal) > 0 && multimodal[0] {
								existing, _ := response["parts"].([]any)
								response["parts"] = append(existing, media)
							} else {
								parts = append(parts, media)
							}
						}
					}
				case "image", "document", "audio":
					if src, ok := bm["source"].(map[string]any); ok {
						if srcType, _ := src["type"].(string); srcType == "base64" {
							mediaType, _ := src["media_type"].(string)
							data, _ := src["data"].(string)
							if bt == "document" && (mediaType != "application/pdf" || len(data) > 16<<20 || !isValidGeminiInlineBase64(data)) {
								return nil, fmt.Errorf("invalid Gemini PDF document")
							}
							if bt == "audio" && (!isGeminiInlineAudioMIMEType(mediaType) || len(data) > 24<<20 || !isValidGeminiInlineBase64(data)) {
								return nil, fmt.Errorf("invalid Gemini inline audio")
							}
							if mediaType != "" && data != "" {
								parts = append(parts, map[string]any{
									"inlineData": map[string]any{
										"mimeType": mediaType,
										"data":     data,
									},
								})
							}
						}
					}
				default:
					// best-effort: preserve unknown blocks as text
					if b, err := json.Marshal(bm); err == nil {
						parts = append(parts, map[string]any{"text": string(b)})
					}
				}
			}
		default:
			// ignore
		}
		// 只含思考块的消息去掉思考后为空，整条跳过（Gemini 拒收空 parts）。
		if droppedThinking && len(parts) == 0 {
			continue
		}

		out = append(out, map[string]any{
			"role":  gRole,
			"parts": parts,
		})
	}
	// Gemini requires the final tool-result turn to end with a function response.
	if len(out) > 0 {
		last, _ := out[len(out)-1].(map[string]any)
		parts, _ := last["parts"].([]any)
		for i := len(parts) - 1; i >= 0; i-- {
			part, _ := parts[i].(map[string]any)
			if _, found := part["functionResponse"]; !found {
				continue
			}
			if i+1 < len(parts) {
				last["parts"] = parts[:i+1]
				out = append(out, map[string]any{"role": "user", "parts": parts[i+1:]})
			}
			break
		}
	}
	return out, nil
}

func isGeminiInlineAudioMIMEType(mediaType string) bool {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "audio/wav", "audio/x-wav", "audio/mpeg", "audio/mp3", "audio/aiff", "audio/aac", "audio/ogg", "audio/flac", "audio/mp4":
		return true
	default:
		return false
	}
}

func extractClaudeContentText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var sb strings.Builder
		for _, part := range t {
			pm, ok := part.(map[string]any)
			if !ok {
				continue
			}
			if pm["type"] == "text" {
				if text, ok := pm["text"].(string); ok {
					_, _ = sb.WriteString(text)
				}
			}
		}
		return sb.String()
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

func convertClaudeToolsToGeminiTools(tools any, vertex ...bool) []any {
	arr, ok := tools.([]any)
	if !ok || len(arr) == 0 {
		return nil
	}

	hasWebSearch := false
	funcDecls := make([]any, 0, len(arr))
	for _, t := range arr {
		tm, ok := t.(map[string]any)
		if !ok {
			continue
		}
		if isClaudeWebSearchToolMap(tm) {
			hasWebSearch = true
			continue
		}

		var name, desc string
		var params any

		// 检查是否为 custom 类型工具 (MCP)
		toolType, _ := tm["type"].(string)
		if toolType == "custom" {
			// Custom 格式: 从 custom 字段获取 description 和 input_schema
			custom, ok := tm["custom"].(map[string]any)
			if !ok {
				continue
			}
			name, _ = tm["name"].(string)
			desc, _ = custom["description"].(string)
			params = custom["input_schema"]
		} else {
			// 标准格式: 从顶层字段获取
			name, _ = tm["name"].(string)
			desc, _ = tm["description"].(string)
			params = tm["input_schema"]
		}

		if name == "" {
			continue
		}

		// 为 nil params 提供默认值
		if params == nil {
			params = map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			}
		}
		// 清理 JSON Schema
		cleanedParams := cleanToolSchema(params)
		if len(vertex) > 0 && vertex[0] {
			filterVertexToolSchema(cleanedParams)
		}

		funcDecls = append(funcDecls, map[string]any{
			"name":        name,
			"description": desc,
			"parameters":  cleanedParams,
		})
	}

	out := make([]any, 0, 2)
	if len(funcDecls) > 0 {
		out = append(out, map[string]any{
			"functionDeclarations": funcDecls,
		})
	}
	if hasWebSearch {
		out = append(out, map[string]any{
			"googleSearch": map[string]any{},
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeGeminiRequestForAIStudio(body []byte) []byte {
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return body
	}

	tools, ok := payload["tools"].([]any)
	if !ok || len(tools) == 0 {
		return body
	}

	modified := false
	for _, rawTool := range tools {
		tool, ok := rawTool.(map[string]any)
		if !ok {
			continue
		}
		googleSearch, ok := tool["googleSearch"]
		if !ok {
			continue
		}
		if _, exists := tool["google_search"]; exists {
			continue
		}
		tool["google_search"] = googleSearch
		delete(tool, "googleSearch")
		modified = true
	}

	if !modified {
		return body
	}

	normalized, err := json.Marshal(payload)
	if err != nil {
		return body
	}
	return normalized
}

func isClaudeWebSearchToolMap(tool map[string]any) bool {
	toolType, _ := tool["type"].(string)
	// A function merely named web_search is a client-side function (Hermes
	// uses this form). Promote only explicitly typed server-side search tools.
	return strings.HasPrefix(toolType, "web_search") || toolType == "google_search"
}

var vertexToolSchemaFields = map[string]bool{
	"type": true, "format": true, "title": true, "description": true,
	"nullable": true, "default": true, "items": true, "enum": true,
	"properties": true, "propertyOrdering": true, "required": true, "minItems": true,
	"maxItems": true, "minProperties": true, "maxProperties": true, "minimum": true,
	"maximum": true, "minLength": true, "maxLength": true, "pattern": true,
	"example": true, "anyOf": true, "additionalProperties": true,
}

func filterVertexToolSchema(value any) {
	schema, ok := value.(map[string]any)
	if !ok {
		return
	}
	for key, child := range schema {
		if !vertexToolSchemaFields[key] {
			delete(schema, key)
			continue
		}
		switch key {
		case "properties":
			properties, _ := child.(map[string]any)
			for _, property := range properties {
				filterVertexToolSchema(property)
			}
		case "items", "additionalProperties":
			filterVertexToolSchema(child)
		case "anyOf":
			choices, _ := child.([]any)
			for _, choice := range choices {
				filterVertexToolSchema(choice)
			}
		case "format":
			format, _ := child.(string)
			var supported bool
			switch schema["type"] {
			case "INTEGER":
				supported = format == "int32" || format == "int64"
			case "NUMBER":
				supported = format == "float" || format == "double"
			case "STRING":
				supported = format == "date" || format == "date-time" || format == "duration" || format == "byte" || format == "enum"
			}
			if !supported {
				delete(schema, key)
			}
		}
	}
}

// cleanToolSchema 清理工具的 JSON Schema，移除 Gemini 不支持的字段
func cleanToolSchema(schema any) any {
	return cleanToolSchemaNode(schema, true)
}

func cleanToolSchemaNode(schema any, schemaNode bool) any {
	if schema == nil {
		return nil
	}

	switch v := schema.(type) {
	case map[string]any:
		if !schemaNode {
			cleaned := make(map[string]any, len(v))
			for key, value := range v {
				cleaned[key] = cleanToolSchemaNode(value, false)
			}
			return cleaned
		}

		cleaned := make(map[string]any)
		for key, value := range v {
			// 跳过不支持的字段
			if key == "$schema" || key == "$id" || key == "$ref" ||
				key == "$defs" || key == "definitions" ||
				key == "additionalProperties" || key == "patternProperties" || key == "minLength" ||
				key == "maxLength" || key == "minItems" || key == "maxItems" || key == "exclusiveMinimum" ||
				key == "deprecated" || key == "examples" {
				continue
			}

			switch key {
			case "properties", "dependentSchemas":
				if propertySchemas, ok := value.(map[string]any); ok {
					cleanedProperties := make(map[string]any, len(propertySchemas))
					for propertyName, propertySchema := range propertySchemas {
						cleanedProperties[propertyName] = cleanToolSchemaNode(propertySchema, true)
					}
					cleaned[key] = cleanedProperties
				} else {
					cleaned[key] = cleanToolSchemaNode(value, false)
				}
			case "items", "contains", "propertyNames", "if", "then", "else", "not", "contentSchema",
				"additionalItems", "unevaluatedItems", "unevaluatedProperties":
				cleaned[key] = cleanToolSchemaNode(value, true)
			case "dependencies":
				if dependencies, ok := value.(map[string]any); ok {
					cleanedDependencies := make(map[string]any, len(dependencies))
					for propertyName, dependency := range dependencies {
						if dependencySchema, ok := dependency.(map[string]any); ok {
							cleanedDependencies[propertyName] = cleanToolSchemaNode(dependencySchema, true)
						} else {
							cleanedDependencies[propertyName] = cleanToolSchemaNode(dependency, false)
						}
					}
					cleaned[key] = cleanedDependencies
				} else {
					cleaned[key] = cleanToolSchemaNode(value, false)
				}
			case "anyOf", "allOf", "oneOf", "prefixItems":
				if schemas, ok := value.([]any); ok {
					cleanedSchemas := make([]any, len(schemas))
					for i, childSchema := range schemas {
						cleanedSchemas[i] = cleanToolSchemaNode(childSchema, true)
					}
					cleaned[key] = cleanedSchemas
				} else {
					cleaned[key] = cleanToolSchemaNode(value, false)
				}
			default:
				cleaned[key] = cleanToolSchemaNode(value, false)
			}
		}
		if constValue, exists := v["const"]; exists {
			if stringValue, ok := constValue.(string); ok {
				if originalEnum, hasEnum := v["enum"].([]any); hasEnum {
					intersection := make([]any, 0, 1)
					for _, value := range originalEnum {
						if enumString, ok := value.(string); ok && enumString == stringValue {
							intersection = append(intersection, stringValue)
							break
						}
					}
					cleaned["enum"] = intersection
				} else {
					cleaned["enum"] = []any{stringValue}
				}
				if _, hasType := cleaned["type"]; !hasType {
					cleaned["type"] = "STRING"
				}
			}
			// Non-string constants are unsupported: omit the constant, retain the
			// original type, and do not stringify the constant or infer a type.
			delete(cleaned, "const")
		}
		if enum, ok := cleaned["enum"].([]any); ok {
			if normalized, ok := normalizeGeminiEnum(enum); ok {
				cleaned["enum"] = normalized
			} else {
				delete(cleaned, "enum")
			}
		}
		// 规范化 type 字段为大写
		if typeVal, ok := cleaned["type"].(string); ok {
			cleaned["type"] = strings.ToUpper(typeVal)
		} else if typeValues, ok := cleaned["type"].([]any); ok {
			for _, typeValue := range typeValues {
				typeName, ok := typeValue.(string)
				if ok && !strings.EqualFold(typeName, "null") {
					cleaned["type"] = strings.ToUpper(typeName)
					break
				}
			}
			if _, ok := cleaned["type"].([]any); ok {
				delete(cleaned, "type")
			}
		}
		if cleaned["type"] == "INTEGER" {
			if minimum, ok := incrementIntegralSchemaBound(v["exclusiveMinimum"]); ok {
				if existing, exists := cleaned["minimum"]; !exists || schemaNumberLess(existing, minimum) {
					cleaned["minimum"] = minimum
				}
			}
		}
		return cleaned
	case []any:
		cleaned := make([]any, len(v))
		for i, item := range v {
			cleaned[i] = cleanToolSchemaNode(item, schemaNode)
		}
		return cleaned
	default:
		return v
	}
}

func incrementIntegralSchemaBound(value any) (any, bool) {
	switch v := value.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) || v+1 <= v {
			return nil, false
		}
		return v + 1, true
	case int:
		if v == math.MaxInt {
			return nil, false
		}
		return v + 1, true
	case int64:
		if v == math.MaxInt64 {
			return nil, false
		}
		return v + 1, true
	case json.Number:
		i, err := v.Int64()
		if err != nil || i == math.MaxInt64 {
			return nil, false
		}
		return json.Number(fmt.Sprintf("%d", i+1)), true
	default:
		return nil, false
	}
}

func schemaNumberLess(left, right any) bool {
	leftNumber, leftOK := schemaNumberFloat64(left)
	rightNumber, rightOK := schemaNumberFloat64(right)
	return leftOK && rightOK && leftNumber < rightNumber
}

func schemaNumberFloat64(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, !math.IsNaN(v) && !math.IsInf(v, 0)
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	default:
		return 0, false
	}
}

func normalizeGeminiEnum(values []any) ([]any, bool) {
	normalized := make([]any, len(values))
	for i, value := range values {
		if stringValue, ok := value.(string); ok {
			normalized[i] = stringValue
			continue
		}

		switch value.(type) {
		case nil, bool, float32, float64, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, json.Number:
			encoded, err := json.Marshal(value)
			if err != nil {
				return nil, false
			}
			normalized[i] = string(encoded)
		default:
			return nil, false
		}
	}
	return normalized, true
}

func convertClaudeGenerationConfig(req map[string]any) map[string]any {
	out := make(map[string]any)
	if mt, ok := asInt(req["max_tokens"]); ok && mt > 0 {
		out["maxOutputTokens"] = mt
	}
	if temp, ok := req["temperature"].(float64); ok {
		out["temperature"] = temp
	}
	if topP, ok := req["top_p"].(float64); ok {
		out["topP"] = topP
	}
	if stopSeq, ok := req["stop_sequences"].([]any); ok && len(stopSeq) > 0 {
		out["stopSequences"] = stopSeq
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *GeminiMessagesCompatService) extractImageInputSize(body []byte) string {
	var size, highest string
	var visit func(gjson.Result)
	visit = func(r gjson.Result) {
		if r.IsArray() {
			r.ForEach(func(_, v gjson.Result) bool { visit(v); return true })
			return
		}
		if !r.IsObject() {
			return
		}
		r.ForEach(func(k, v gjson.Result) bool {
			switch k.Str {
			case "generationConfig", "generation_config", "imageConfig", "image_config", "responseFormat", "response_format", "image":
				visit(v)
			case "imageSize", "image_size", "resolution":
				if tier, ok := ClassifyImageBillingTier(v.String()); ok && imageTierRank(tier) > imageTierRank(highest) {
					highest = tier
					size = strings.TrimSpace(v.String())
				}
			}
			return true
		})
	}
	visit(gjson.ParseBytes(body))
	return size
}

// isVertexSharedCapacity429 判断 Vertex 429 是否为按量付费共享容量不足：RESOURCE_EXHAUSTED、
// 不带任何错误明细（RetryInfo / QuotaFailure / ErrorInfo），文案为 "Resource exhausted ... try again later"
// 且不涉及项目配额或预留吞吐。其他形态的 429 按账号自身限速处理。
func isVertexSharedCapacity429(body []byte) bool {
	errObj := gjson.GetBytes(body, "error")
	if !errObj.Exists() {
		errObj = gjson.GetBytes(body, "0.error")
	}
	if !errObj.IsObject() {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(errObj.Get("status").String()), "RESOURCE_EXHAUSTED") {
		return false
	}
	if len(errObj.Get("details").Array()) > 0 {
		return false
	}
	msg := strings.ToLower(errObj.Get("message").String())
	if !strings.Contains(msg, "resource exhausted") || !strings.Contains(msg, "try again later") {
		return false
	}
	return !strings.Contains(msg, "quota") && !strings.Contains(msg, "provisioned throughput")
}
