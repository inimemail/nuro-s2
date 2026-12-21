// Package service provides business logic and domain services for the application.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
)

type Account struct {
	ID                      int64
	Name                    string
	Notes                   *string
	Platform                string
	Type                    string
	Credentials             map[string]any
	Extra                   map[string]any
	ProxyID                 *int64
	ProxyFallbackOriginID   *int64
	ProxyFallbackOriginName *string
	Concurrency             int
	Priority                int
	// RateMultiplier 账号计费倍率（>=0，允许 0 表示该账号计费为 0）。
	// 使用指针用于兼容旧版本调度缓存（Redis）中缺字段的情况：nil 表示按 1.0 处理。
	RateMultiplier     *float64
	LoadFactor         *int // 调度负载因子；nil 表示使用 Concurrency
	Status             string
	ErrorMessage       string
	LastUsedAt         *time.Time
	ExpiresAt          *time.Time
	AutoPauseOnExpired bool
	CreatedAt          time.Time
	UpdatedAt          time.Time

	Schedulable bool

	UpstreamBillingGuardEnabled            bool
	UpstreamBillingGuardMaxMultiplier      float64
	UpstreamBillingGuardBlocked            bool
	UpstreamBillingGuardObservedMultiplier *float64
	UpstreamBillingGuardEvaluatedAt        *time.Time
	// Runtime-only, per scheduler bucket. It is derived from the matching
	// AccountGroup binding and never persisted on accounts.
	UpstreamBillingGuardGroupBlocked bool

	RateLimitedAt    *time.Time
	RateLimitResetAt *time.Time
	OverloadUntil    *time.Time

	TempUnschedulableUntil  *time.Time
	TempUnschedulableReason string

	OpenAIPoolSoftCooldownUntil      *time.Time
	OpenAIPoolSoftCooldownDue        bool
	OpenAIPoolSoftCooldownStatusCode int
	OpenAIPoolSoftCooldownReason     string
	OpenAIPoolSoftCooldownProbeModel string
	OpenAIPoolSoftCooldownProbeKind  string
	OpenAIPoolSoftCooldownSource     string
	OpenAIPoolLastProbeStatusCode    int
	OpenAIPoolLastProbeReason        string
	OpenAIPoolRecoveryProbeInFlight  bool

	AnthropicPoolSoftCooldownUntil      *time.Time
	AnthropicPoolSoftCooldownDue        bool
	AnthropicPoolSoftCooldownStatusCode int
	AnthropicPoolSoftCooldownReason     string
	AnthropicPoolSoftCooldownProbeModel string
	AnthropicPoolSoftCooldownProbeKind  string
	AnthropicPoolSoftCooldownSource     string
	AnthropicPoolLastProbeStatusCode    int
	AnthropicPoolLastProbeReason        string
	AnthropicPoolRecoveryProbeInFlight  bool
	nonOpenAIPoolProbeToken             uint64
	nonOpenAIPoolProbeKind              string
	// Request-local; scheduler hydration copies it with the probe token.
	nonOpenAIPoolRequestKind string

	NonOpenAIPoolSoftCooldownUntil      *time.Time
	NonOpenAIPoolSoftCooldownDue        bool
	NonOpenAIPoolSoftCooldownStatusCode int
	NonOpenAIPoolSoftCooldownReason     string
	NonOpenAIPoolSoftCooldownProbeModel string
	NonOpenAIPoolSoftCooldownProbeKind  string
	NonOpenAIPoolSoftCooldownSource     string
	NonOpenAIPoolLastProbeStatusCode    int
	NonOpenAIPoolLastProbeReason        string
	NonOpenAIPoolRecoveryProbeInFlight  bool

	SessionWindowStart  *time.Time
	SessionWindowEnd    *time.Time
	SessionWindowStatus string

	ParentAccountID *int64
	QuotaDimension  string

	Proxy         *Proxy
	AccountGroups []AccountGroup
	GroupIDs      []int64
	Groups        []*Group

	// Request-local Composite target for the provider protocol adapters.
	additionalProviderRoutedModel string

	// model_mapping 热路径缓存（非持久化字段）
	modelMappingCache               map[string]string
	modelMappingCacheReady          bool
	modelMappingCacheCredentialsPtr uintptr
	modelMappingCacheRawPtr         uintptr
	modelMappingCacheRawLen         int
	modelMappingCacheRawSig         uint64

	// header_overrides 热路径缓存（非持久化字段，同 model_mapping 缓存先例）
	headerOverrideCache               map[string]string
	headerOverrideCacheReady          bool
	headerOverrideCacheCredentialsPtr uintptr
	headerOverrideCacheRawPtr         uintptr
	headerOverrideCacheRawLen         int
	headerOverrideCacheRawSig         uint64

	// Runtime-only: compatibility retry copies preserve C/D downstream usage
	// presentation while disabling only the unsupported upstream request fields.
	openAIDownstreamCacheUsageModeOverride string
}

type OpenAIEndpointCapability string

const openAILongContextBillingEnabledKey = "openai_long_context_billing_enabled"
const OpenAIIgnoreDefaultServiceTierDowngradeExtraKey = "openai_ignore_default_service_tier_downgrade"

const (
	OpenAIEndpointCapabilityChatCompletions OpenAIEndpointCapability = "chat_completions"
	OpenAIEndpointCapabilityEmbeddings      OpenAIEndpointCapability = "embeddings"
	OpenAIEndpointCapabilityAlphaSearch     OpenAIEndpointCapability = "alpha_search"
	OpenAIEndpointCapabilityLive            OpenAIEndpointCapability = "live"
	// GrokMediaGeneration filters only new image/video generation requests.
	// Video status lookups intentionally do not require this capability because
	// request IDs are account-local and must remain queryable on their owner.
	OpenAIEndpointCapabilityGrokMediaGeneration OpenAIEndpointCapability = "grok_media_generation"
	// Responses is used only for image-intent routing. It prevents a known
	// Responses-incompatible API-key account from silently falling back to Chat.
	OpenAIEndpointCapabilityResponses      OpenAIEndpointCapability = "responses"
	OpenAIEndpointCapabilityCodexVideoRead OpenAIEndpointCapability = "codex_video_read"
)

const openAIEndpointCapabilitiesCredentialKey = "openai_capabilities"

// GrokMediaEligibleExtraKey is an optional per-account override. A missing
// value uses billing observations; true/false explicitly enables/disables
// media generation routing without changing the account's global status.
const GrokMediaEligibleExtraKey = "grok_media_eligible"
const openAIOAuthChatGPTPreambleFlushExtraKey = "openai_oauth_chatgpt_preamble_flush_enabled"
const openAIAPIKeyPreambleFlushExtraKey = "openai_apikey_preamble_flush_enabled"
const openAIOAuthChatGPTSSECommentPreflushExtraKey = "openai_oauth_chatgpt_sse_comment_preflush_enabled"
const openAIAPIKeySSECommentPreflushExtraKey = "openai_apikey_sse_comment_preflush_enabled"
const openAIOAuthChatGPTSafeTokenPlaceholderExtraKey = "openai_oauth_chatgpt_safe_token_placeholder_enabled"
const openAIAPIKeySafeTokenPlaceholderExtraKey = "openai_apikey_safe_token_placeholder_enabled"
const openAIOAuthChatGPTFirstTokenTimeoutPlaceholderEnabledExtraKey = "openai_oauth_chatgpt_first_token_timeout_placeholder_enabled"
const openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey = "openai_oauth_chatgpt_first_token_timeout_placeholder_ms"
const openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabledExtraKey = "openai_oauth_chatgpt_first_token_timeout_placeholder_guard_enabled"
const openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey = "openai_oauth_chatgpt_first_token_timeout_placeholder_guard_max_ms"
const openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey = "openai_oauth_chatgpt_first_token_timeout_placeholder_stages"
const openAIAPIKeyFirstTokenTimeoutPlaceholderEnabledExtraKey = "openai_apikey_first_token_timeout_placeholder_enabled"
const openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey = "openai_apikey_first_token_timeout_placeholder_ms"
const openAIAPIKeyFirstTokenTimeoutPlaceholderGuardEnabledExtraKey = "openai_apikey_first_token_timeout_placeholder_guard_enabled"
const openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey = "openai_apikey_first_token_timeout_placeholder_guard_max_ms"
const openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey = "openai_apikey_first_token_timeout_placeholder_stages"
const openAIOAuthFirstTokenTimeoutPlaceholderUseGatewayDefaultExtraKey = "openai_oauth_chatgpt_first_token_timeout_placeholder_use_gateway_default"
const openAIAPIKeyFirstTokenTimeoutPlaceholderUseGatewayDefaultExtraKey = "openai_apikey_first_token_timeout_placeholder_use_gateway_default"

const openAIFirstTokenTimeoutPlaceholderDefaultMs = 1000
const openAIFirstTokenTimeoutPlaceholderMinMs = 1

// Legacy OAuth scalar remains capped at 3000ms; staged OAuth policies use the
// API-key-compatible 100000ms range through the staged normalizer.
const openAIFirstTokenTimeoutPlaceholderMaxMs = 3000
const openAIAPIKeyFirstTokenTimeoutPlaceholderMaxMs = 100000
const openAIFirstTokenTimeoutPlaceholderGuardDefaultMaxMs = 3000
const openAIFirstTokenTimeoutPlaceholderGuardMinMs = 1
const openAIFirstTokenTimeoutPlaceholderGuardMaxMs = 30000

// OpenAIFirstTokenTimeoutPlaceholderStage is the API-key-only staged timeout
// placeholder policy. It is independent from the safe-token placeholder.
// Stage one remains compatible with the legacy timeout scalar fields. Runtime
// selection is based on the latest observed real first-token latency.
type OpenAIFirstTokenTimeoutPlaceholderStage struct {
	Stage         int `json:"stage"`
	PlaceholderMS int `json:"placeholder_ms"`
	GuardMaxMS    int `json:"guard_max_ms"`
}

const openAIFirstTokenTimeoutPlaceholderMaxStages = 10

func defaultOpenAIAPIKeyFirstTokenTimeoutPlaceholderStages() []OpenAIFirstTokenTimeoutPlaceholderStage {
	return []OpenAIFirstTokenTimeoutPlaceholderStage{
		{Stage: 1, PlaceholderMS: 800, GuardMaxMS: 5000},
		{Stage: 2, PlaceholderMS: 3000, GuardMaxMS: 10000},
		{Stage: 3, PlaceholderMS: 5000, GuardMaxMS: 15000},
		{Stage: 4, PlaceholderMS: 10000, GuardMaxMS: 30000},
	}
}

// NormalizeOpenAIFirstTokenTimeoutPlaceholderStageSlice validates a complete
// stage template outside an Account.Extra payload (for example, the global
// gateway default). It returns a canonical copy so callers cannot mutate the
// stored policy through a shared slice.
func NormalizeOpenAIFirstTokenTimeoutPlaceholderStageSlice(stages []OpenAIFirstTokenTimeoutPlaceholderStage) ([]OpenAIFirstTokenTimeoutPlaceholderStage, error) {
	items := make([]any, len(stages))
	for i, stage := range stages {
		items[i] = map[string]any{
			"stage":          stage.Stage,
			"placeholder_ms": stage.PlaceholderMS,
			"guard_max_ms":   stage.GuardMaxMS,
		}
	}
	canonical, err := NormalizeOpenAIFirstTokenTimeoutPlaceholderStages(map[string]any{
		openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey: items,
	})
	if err != nil {
		return nil, err
	}
	return append([]OpenAIFirstTokenTimeoutPlaceholderStage(nil), canonical...), nil
}

// NormalizeOpenAIFirstTokenTimeoutPlaceholderStages validates and canonicalizes a
// staged API-key policy. Saved legacy scalars remain a single-stage policy;
// accounts without either representation receive the current default stages.
func NormalizeOpenAIFirstTokenTimeoutPlaceholderStages(extra map[string]any) ([]OpenAIFirstTokenTimeoutPlaceholderStage, error) {
	if extra == nil {
		return nil, nil
	}
	raw, exists := extra[openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey]
	if !exists {
		_, hasPlaceholderScalar := extra[openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey]
		_, hasGuardScalar := extra[openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey]
		if !hasPlaceholderScalar && !hasGuardScalar {
			return defaultOpenAIAPIKeyFirstTokenTimeoutPlaceholderStages(), nil
		}
		placeholderMS := normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderMs(accountExtraInt(extra[openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey]))
		guardMaxMS := normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMs(accountExtraInt(extra[openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey]))
		if guardMaxMS < placeholderMS {
			guardMaxMS = placeholderMS
		}
		return []OpenAIFirstTokenTimeoutPlaceholderStage{{
			Stage:         1,
			PlaceholderMS: placeholderMS,
			GuardMaxMS:    guardMaxMS,
		}}, nil
	}
	items, ok := raw.([]any)
	if !ok {
		if typed, typedOK := raw.([]map[string]any); typedOK {
			items = make([]any, len(typed))
			for i := range typed {
				items[i] = typed[i]
			}
		} else {
			return nil, errors.New("openai_apikey_first_token_timeout_placeholder_stages must be an array")
		}
	}
	if len(items) == 0 || len(items) > openAIFirstTokenTimeoutPlaceholderMaxStages {
		return nil, errors.New("openai_apikey_first_token_timeout_placeholder_stages must contain 1-10 stages")
	}
	stages := make([]OpenAIFirstTokenTimeoutPlaceholderStage, len(items))
	for i, item := range items {
		obj, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("stage %d must be an object", i+1)
		}
		stage, stageOK := strictInt(obj["stage"])
		placeholder, placeholderOK := strictInt(obj["placeholder_ms"])
		guard, guardOK := strictInt(obj["guard_max_ms"])
		if !stageOK || !placeholderOK || !guardOK {
			return nil, fmt.Errorf("stage %d fields must be integers", i+1)
		}
		// The original scalar fields stay authoritative for stage one. This
		// preserves existing bulk-edit and rolling-deployment behavior.
		if i == 0 {
			if scalar, ok := strictInt(extra[openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey]); ok {
				placeholder = normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderMs(scalar)
			}
			if scalar, ok := strictInt(extra[openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey]); ok {
				guard = normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMs(scalar)
			}
		}
		if stage != i+1 {
			return nil, fmt.Errorf("stage numbers must be consecutive starting at 1 (stage %d)", i+1)
		}
		if placeholder < openAIFirstTokenTimeoutPlaceholderMinMs || placeholder > openAIAPIKeyFirstTokenTimeoutPlaceholderMaxMs {
			return nil, fmt.Errorf("stage %d placeholder_ms must be between 1 and 100000", stage)
		}
		if guard < openAIFirstTokenTimeoutPlaceholderGuardMinMs {
			return nil, fmt.Errorf("stage %d guard_max_ms must be a positive integer", stage)
		}
		if guard < placeholder {
			return nil, fmt.Errorf("stage %d guard_max_ms must be >= placeholder_ms", stage)
		}
		if i > 0 && (placeholder <= stages[i-1].PlaceholderMS || guard <= stages[i-1].GuardMaxMS) {
			return nil, fmt.Errorf("stage %d values must be greater than stage %d", stage, stage-1)
		}
		stages[i] = OpenAIFirstTokenTimeoutPlaceholderStage{Stage: stage, PlaceholderMS: placeholder, GuardMaxMS: guard}
	}
	return stages, nil
}

// NormalizeOpenAIOAuthFirstTokenTimeoutPlaceholderStages accepts the same
// staged policy for OAuth accounts while keeping OAuth's own persisted keys.
// The legacy OAuth scalar fields remain authoritative for stage one.
func NormalizeOpenAIOAuthFirstTokenTimeoutPlaceholderStages(extra map[string]any) ([]OpenAIFirstTokenTimeoutPlaceholderStage, error) {
	if extra == nil {
		return nil, nil
	}
	converted := maps.Clone(extra)
	// Never allow an API-key staged policy to affect OAuth accounts.
	delete(converted, openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey)
	delete(converted, openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey)
	delete(converted, openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey)
	_, hasOAuthStages := converted[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey]
	if !hasOAuthStages {
		return nil, nil
	}
	if raw, ok := converted[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey]; ok {
		converted[openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey] = raw
	}
	if raw, ok := converted[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey]; ok {
		converted[openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey] = raw
	}
	if raw, ok := converted[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey]; ok {
		converted[openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey] = raw
	}
	// A previous OAuth UI mirrored the final stage guard into the legacy
	// stage-one scalar. Recover that exact invalid shape so already-saved
	// accounts regain their staged policy without weakening scalar authority
	// for valid rolling-deployment payloads.
	if items, ok := openAIFirstTokenTimeoutPlaceholderStageItems(
		converted[openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey],
	); ok && len(items) > 1 {
		firstGuard, firstOK := strictInt(items[0]["guard_max_ms"])
		lastGuard, lastOK := strictInt(items[len(items)-1]["guard_max_ms"])
		scalarGuard, scalarOK := strictInt(converted[openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey])
		if firstOK && lastOK && scalarOK && firstGuard != lastGuard && scalarGuard == lastGuard {
			converted[openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey] = firstGuard
		}
	}
	stages, err := NormalizeOpenAIFirstTokenTimeoutPlaceholderStages(converted)
	if err != nil {
		return nil, err
	}
	return stages, nil
}

func openAIFirstTokenTimeoutPlaceholderStageItems(raw any) ([]map[string]any, bool) {
	switch items := raw.(type) {
	case []map[string]any:
		return items, true
	case []any:
		converted := make([]map[string]any, len(items))
		for i, item := range items {
			stage, ok := item.(map[string]any)
			if !ok {
				return nil, false
			}
			converted[i] = stage
		}
		return converted, true
	default:
		return nil, false
	}
}

func strictInt(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int32:
		return int(v), true
	case int64:
		return int(v), true
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return 0, false
		}
		return int(v), true
	case float32:
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || float32(int(v)) != v {
			return 0, false
		}
		return int(v), true
	case json.Number:
		i, err := strconv.Atoi(string(v))
		return i, err == nil
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(v))
		return i, err == nil
	default:
		return 0, false
	}
}

func accountExtraInt(value any) int {
	switch v := value.(type) {
	case int:
		return v
	case int32:
		return int(v)
	case int64:
		return int(v)
	case float64:
		return int(v)
	case float32:
		return int(v)
	case json.Number:
		i, _ := strconv.Atoi(string(v))
		return i
	case string:
		i, _ := strconv.Atoi(strings.TrimSpace(v))
		return i
	default:
		return 0
	}
}

const (
	OpenAIPromptCacheBoostLevelNormal                   = "normal"
	OpenAIPromptCacheBoostLevelAggressive               = "aggressive"
	OpenAIPromptCacheCreationOptimizationModeReduce     = "reduce"
	OpenAIPromptCacheCreationOptimizationModeSuppress   = "suppress"
	OpenAIPromptCacheCreationOptimizationModeFree       = "free"
	OpenAIPromptCacheCreationOptimizationModeInput125   = "input_125"
	openAIPromptCacheCreationOptimizationLegacyReduce   = "retention_first"
	openAIPromptCacheCreationOptimizationLegacySuppress = "explicit_suppress"
	OpenAIDownstreamCacheMarkupDefaultThresholdTokens   = 100000
)

const (
	AnthropicCacheBoostLevelNormal     = "normal"
	AnthropicCacheBoostLevelAggressive = "aggressive"
)

type TempUnschedulableRule struct {
	Scope           string   `json:"scope,omitempty"`
	ErrorCode       int      `json:"error_code"`
	Keywords        []string `json:"keywords"`
	DurationMinutes int      `json:"duration_minutes"`
	Description     string   `json:"description"`
}

func (a *Account) IsActive() bool {
	return a.Status == StatusActive
}

// BillingRateMultiplier 返回账号计费倍率。
// - nil 表示未配置/旧缓存缺字段，按 1.0 处理
// - 允许 0，表示该账号计费为 0
// - 负数属于非法数据，出于安全考虑按 1.0 处理
func (a *Account) BillingRateMultiplier() float64 {
	if a == nil || a.RateMultiplier == nil {
		return 1.0
	}
	if *a.RateMultiplier < 0 {
		return 1.0
	}
	return *a.RateMultiplier
}

func (a *Account) EffectiveLoadFactor() int {
	if a == nil {
		return 1
	}
	if a.LoadFactor != nil && *a.LoadFactor > 0 {
		return *a.LoadFactor
	}
	if a.Concurrency > 0 {
		return a.Concurrency
	}
	return 1
}

func (a *Account) IsSchedulable() bool {
	// Group multiplier guards are API-key-only. Ignore a stale hydrated guard
	// bit on OAuth/setup-token accounts so a rolling snapshot or old cache entry
	// can never make OAuth unavailable.
	if !a.IsActive() || !a.Schedulable || (a.UpstreamBillingGuardGroupBlocked && !a.IsOAuth()) {
		return false
	}
	now := time.Now()
	if a.AutoPauseOnExpired && a.ExpiresAt != nil && !now.Before(*a.ExpiresAt) {
		return false
	}
	if a.OverloadUntil != nil && now.Before(*a.OverloadUntil) {
		return false
	}
	if a.RateLimitResetAt != nil && now.Before(*a.RateLimitResetAt) {
		return false
	}
	if a.TempUnschedulableUntil != nil && now.Before(*a.TempUnschedulableUntil) {
		return false
	}
	if a.SupportsAccountQuota() && a.IsQuotaExceeded() {
		return false
	}
	return true
}

func (a *Account) IsUpstreamBillingProbeEnabled() bool {
	if a == nil || a.Extra == nil {
		return false
	}
	enabled, ok := a.Extra[UpstreamBillingProbeEnabledExtraKey].(bool)
	return ok && enabled
}

func (a *Account) UpstreamBillingGuardLimitForGroup(groupID *int64) (*float64, bool) {
	if a == nil || groupID == nil || *groupID <= 0 || !IsUpstreamBillingProbeIdentity(a.Platform, a.Type) {
		return nil, false
	}
	for i := range a.AccountGroups {
		binding := &a.AccountGroups[i]
		if binding.GroupID != *groupID {
			continue
		}
		if binding.Group != nil && binding.Group.Platform != a.Platform {
			return nil, false
		}
		return binding.EffectiveUpstreamBillingGuardMaxMultiplier()
	}
	return nil, false
}

func (a *Account) UpstreamBillingGuardBoundsForGroup(groupID *int64) (min, max *float64, configured bool) {
	if a == nil || groupID == nil || *groupID <= 0 || !IsUpstreamBillingProbeIdentity(a.Platform, a.Type) {
		return nil, nil, false
	}
	for i := range a.AccountGroups {
		binding := &a.AccountGroups[i]
		if binding.GroupID != *groupID {
			continue
		}
		if binding.Group != nil && binding.Group.Platform != a.Platform {
			return nil, nil, false
		}
		return binding.EffectiveUpstreamBillingGuardBounds()
	}
	return nil, nil, false
}

func (a *Account) HasUpstreamBillingGuardGroupLimit() bool {
	if a == nil || !IsUpstreamBillingProbeIdentity(a.Platform, a.Type) {
		return false
	}
	for i := range a.AccountGroups {
		if a.AccountGroups[i].Group != nil && a.AccountGroups[i].Group.Platform != a.Platform {
			continue
		}
		if _, _, configured := a.AccountGroups[i].EffectiveUpstreamBillingGuardBounds(); configured {
			return true
		}
	}
	return false
}

// IsUpstreamBillingGuardBlockedForGroup makes an account x group decision.
// Missing bounds mean unrestricted. A configured guard requires automatic
// probing unless an unsupported upstream has a valid administrator-supplied
// effective value; an enabled probe with no first successful observation is
// allowed while waiting. A successful value inside the interval restores
// scheduling.
func (a *Account) IsUpstreamBillingGuardBlockedForGroup(groupID *int64) bool {
	if a == nil || !a.UpstreamBillingGuardEnabled {
		return false
	}
	min, max, configured := a.UpstreamBillingGuardBoundsForGroup(groupID)
	if !configured {
		return false
	}
	// Group policy edits can invalidate an older account override. Treat that
	// effective interval as blocked even before the first successful probe.
	if min != nil && max != nil && *min >= *max {
		return true
	}
	// An unsupported upstream may use an administrator-supplied effective value.
	// Manual values are already converted and therefore bypass both the probe
	// requirement and the automatic conversion factor.
	observed, manual := accountManualUpstreamMultiplier(a)
	if !manual {
		if !a.IsUpstreamBillingProbeEnabled() {
			return true
		}
		if a.UpstreamBillingGuardObservedMultiplier == nil {
			return false
		}
		// Group protection uses the same effective upstream units as adaptive
		// scheduling. The raw probe value remains available in the snapshot; only
		// this decision applies the optional per-account correction factor.
		observed = *a.UpstreamBillingGuardObservedMultiplier * accountAdaptiveUpstreamMultiplierFactor(a)
	}
	return (min != nil && observed < *min) || (max != nil && observed > *max)
}

// IsCredentialUsableForShadow reports whether this parent account can provide
// credentials/transport for a spark shadow account. It intentionally ignores
// global rate-limit windows so a parent's global 429 does not block spark.
func (a *Account) IsCredentialUsableForShadow() bool {
	if a == nil || !a.IsActive() {
		return false
	}
	now := time.Now()
	if a.AutoPauseOnExpired && a.ExpiresAt != nil && !now.Before(*a.ExpiresAt) {
		return false
	}
	if a.TempUnschedulableUntil != nil && now.Before(*a.TempUnschedulableUntil) {
		return false
	}
	return true
}

func (a *Account) IsRateLimited() bool {
	if a.RateLimitResetAt == nil {
		return false
	}
	return time.Now().Before(*a.RateLimitResetAt)
}

func (a *Account) IsOverloaded() bool {
	if a.OverloadUntil == nil {
		return false
	}
	return time.Now().Before(*a.OverloadUntil)
}

func (a *Account) IsOAuth() bool {
	return a.Type == AccountTypeOAuth || a.Type == AccountTypeSetupToken
}

// IsPrivacySet 检查账号的 privacy 是否已成功设置。
// OpenAI: privacy_mode == "training_off"
// Antigravity: privacy_mode == "privacy_set"
// 其他平台: 无 privacy 概念，始终返回 true
func (a *Account) IsPrivacySet() bool {
	switch a.Platform {
	case PlatformOpenAI:
		return a.getExtraString("privacy_mode") == PrivacyModeTrainingOff
	case PlatformAntigravity:
		return a.getExtraString("privacy_mode") == AntigravityPrivacySet
	default:
		return true
	}
}

func (a *Account) IsGemini() bool {
	return a.Platform == PlatformGemini
}

func (a *Account) GeminiOAuthType() string {
	if a.Platform != PlatformGemini || a.Type != AccountTypeOAuth {
		return ""
	}
	oauthType := strings.TrimSpace(a.GetCredential("oauth_type"))
	if oauthType == "" && strings.TrimSpace(a.GetCredential("project_id")) != "" {
		return "code_assist"
	}
	return oauthType
}

func (a *Account) GeminiTierID() string {
	tierID := strings.TrimSpace(a.GetCredential("tier_id"))
	return tierID
}

func (a *Account) IsGeminiCodeAssist() bool {
	if a.Platform != PlatformGemini || a.Type != AccountTypeOAuth {
		return false
	}
	oauthType := a.GeminiOAuthType()
	if oauthType == "" {
		return strings.TrimSpace(a.GetCredential("project_id")) != ""
	}
	return oauthType == "code_assist"
}

func (a *Account) CanGetUsage() bool {
	return a.Type == AccountTypeOAuth
}

func (a *Account) GetCredential(key string) string {
	if a.Credentials == nil {
		return ""
	}
	v, ok := a.Credentials[key]
	if !ok || v == nil {
		return ""
	}

	// 支持多种类型（兼容历史数据中 expires_at 等字段可能是数字或字符串）
	switch val := v.(type) {
	case string:
		return val
	case json.Number:
		// GORM datatypes.JSONMap 使用 UseNumber() 解析，数字类型为 json.Number
		return val.String()
	case float64:
		// JSON 解析后数字默认为 float64
		return strconv.FormatInt(int64(val), 10)
	case int64:
		return strconv.FormatInt(val, 10)
	case int:
		return strconv.Itoa(val)
	default:
		return ""
	}
}

// GetCredentialAsTime 解析凭证中的时间戳字段，支持多种格式
// 兼容以下格式：
//   - RFC3339 字符串: "2025-01-01T00:00:00Z"
//   - Unix 时间戳字符串: "1735689600"
//   - Unix 时间戳数字: 1735689600 (float64/int64/json.Number)
func (a *Account) GetCredentialAsTime(key string) *time.Time {
	s := a.GetCredential(key)
	if s == "" {
		return nil
	}
	// 尝试 RFC3339 格式
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return &t
	}
	// 尝试 Unix 时间戳（纯数字字符串）
	if ts, err := strconv.ParseInt(s, 10, 64); err == nil {
		t := time.Unix(ts, 0)
		return &t
	}
	return nil
}

// GetCredentialAsInt64 解析凭证中的 int64 字段
// 用于读取 _token_version 等内部字段
func (a *Account) GetCredentialAsInt64(key string) int64 {
	if a == nil || a.Credentials == nil {
		return 0
	}
	val, ok := a.Credentials[key]
	if !ok || val == nil {
		return 0
	}
	switch v := val.(type) {
	case int64:
		return v
	case float64:
		return int64(v)
	case int:
		return int64(v)
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i
		}
	case string:
		if i, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			return i
		}
	}
	return 0
}

func (a *Account) IsTempUnschedulableEnabled() bool {
	if a.Credentials == nil {
		return false
	}
	raw, ok := a.Credentials["temp_unschedulable_enabled"]
	if !ok || raw == nil {
		return false
	}
	enabled, ok := raw.(bool)
	return ok && enabled
}

func (a *Account) GetTempUnschedulableRules() []TempUnschedulableRule {
	if a.Credentials == nil {
		return nil
	}
	raw, ok := a.Credentials["temp_unschedulable_rules"]
	if !ok || raw == nil {
		return nil
	}

	arr, ok := raw.([]any)
	if !ok {
		return nil
	}

	rules := make([]TempUnschedulableRule, 0, len(arr))
	for _, item := range arr {
		entry, ok := item.(map[string]any)
		if !ok || entry == nil {
			continue
		}

		rule := TempUnschedulableRule{
			Scope:           parseTempUnschedString(entry["scope"]),
			ErrorCode:       parseTempUnschedInt(entry["error_code"]),
			Keywords:        parseTempUnschedStrings(entry["keywords"]),
			DurationMinutes: parseTempUnschedInt(entry["duration_minutes"]),
			Description:     parseTempUnschedString(entry["description"]),
		}

		if (rule.Scope != "" && rule.Scope != "account" && rule.Scope != "model") || rule.ErrorCode <= 0 || rule.DurationMinutes <= 0 || len(rule.Keywords) == 0 {
			continue
		}

		rules = append(rules, rule)
	}

	return rules
}

func parseTempUnschedString(value any) string {
	s, ok := value.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func parseTempUnschedStrings(value any) []string {
	if value == nil {
		return nil
	}

	var raw []string
	switch v := value.(type) {
	case []string:
		raw = v
	case []any:
		raw = make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				raw = append(raw, s)
			}
		}
	default:
		return nil
	}

	out := make([]string, 0, len(raw))
	for _, item := range raw {
		s := strings.TrimSpace(item)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func normalizeAccountNotes(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func parseTempUnschedInt(value any) int {
	switch v := value.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return int(i)
		}
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return i
		}
	}
	return 0
}

const (
	// OpenAICompactModeAuto follows compact-probe results when deciding compact eligibility.
	OpenAICompactModeAuto = "auto"
	// OpenAICompactModeForceOn always treats the account as compact-supported.
	OpenAICompactModeForceOn = "force_on"
	// OpenAICompactModeForceOff always treats the account as compact-unsupported.
	OpenAICompactModeForceOff = "force_off"
)

func normalizeOpenAICompactMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case OpenAICompactModeForceOn:
		return OpenAICompactModeForceOn
	case OpenAICompactModeForceOff:
		return OpenAICompactModeForceOff
	default:
		return OpenAICompactModeAuto
	}
}

func stringMappingFromRaw(raw any) map[string]string {
	switch mapping := raw.(type) {
	case map[string]any:
		if len(mapping) == 0 {
			return nil
		}
		result := make(map[string]string, len(mapping))
		for key, value := range mapping {
			if str, ok := value.(string); ok {
				result[key] = str
			}
		}
		if len(result) == 0 {
			return nil
		}
		return result
	case map[string]string:
		if len(mapping) == 0 {
			return nil
		}
		result := make(map[string]string, len(mapping))
		for key, value := range mapping {
			result[key] = value
		}
		return result
	default:
		return nil
	}
}

func (a *Account) GetModelMapping() map[string]string { return maps.Clone(a.readModelMapping(false)) }

func (a *Account) readModelMapping(prepare bool) map[string]string {
	// In-memory/imported Grok credentials can use a typed map before JSON
	// persistence. Keep the same whitelist and mapping semantics as DB data.
	if a.IsGrok() {
		if mapping, ok := a.Credentials["model_mapping"].(map[string]string); ok && len(mapping) > 0 {
			return stringMappingFromRaw(mapping)
		}
	}
	credentialsPtr := mapPtr(a.Credentials)
	rawMapping, _ := a.Credentials["model_mapping"].(map[string]any)
	rawPtr := mapPtr(rawMapping)
	rawLen := len(rawMapping)
	rawSig := uint64(0)
	rawSigReady := false

	if a.modelMappingCacheReady &&
		a.modelMappingCacheCredentialsPtr == credentialsPtr &&
		a.modelMappingCacheRawPtr == rawPtr &&
		a.modelMappingCacheRawLen == rawLen {
		rawSig = modelMappingSignature(rawMapping)
		rawSigReady = true
		if a.modelMappingCacheRawSig == rawSig {
			return a.modelMappingCache
		}
	}

	mapping := a.resolveModelMapping(rawMapping)
	if !prepare {
		return mapping
	}
	if !rawSigReady {
		rawSig = modelMappingSignature(rawMapping)
	}

	a.modelMappingCache = mapping
	a.modelMappingCacheReady = true
	a.modelMappingCacheCredentialsPtr = credentialsPtr
	a.modelMappingCacheRawPtr = rawPtr
	a.modelMappingCacheRawLen = rawLen
	a.modelMappingCacheRawSig = rawSig
	return mapping
}

func (a *Account) resolveModelMapping(rawMapping map[string]any) map[string]string {
	if a.Credentials == nil {
		// Antigravity 平台使用默认映射
		if a.Platform == domain.PlatformAntigravity {
			return domain.DefaultAntigravityModelMapping
		}
		if a.Platform == domain.PlatformGrok {
			return xai.DefaultModelMapping()
		}
		// Bedrock 默认映射由 forwardBedrock 统一处理（需配合 region prefix 调整）
		return nil
	}
	if len(rawMapping) == 0 {
		// Antigravity 平台使用默认映射
		if a.Platform == domain.PlatformAntigravity {
			return domain.DefaultAntigravityModelMapping
		}
		if a.Platform == domain.PlatformGrok {
			return xai.DefaultModelMapping()
		}
		return nil
	}

	result := make(map[string]string)
	for k, v := range rawMapping {
		if s, ok := v.(string); ok {
			result[k] = s
		}
	}
	if len(result) > 0 {
		if a.Platform == domain.PlatformAntigravity {
			ensureAntigravityDefaultPassthroughs(result, []string{
				"gemini-3-flash",
				"gemini-3.1-pro-high",
				"gemini-3.1-pro-low",
			})
			applyAntigravityGemini31ProAliases(result)
		}
		return result
	}

	// Antigravity 平台使用默认映射
	if a.Platform == domain.PlatformAntigravity {
		return domain.DefaultAntigravityModelMapping
	}
	if a.Platform == domain.PlatformGrok {
		return xai.DefaultModelMapping()
	}
	return nil
}

func mapPtr(m map[string]any) uintptr {
	if m == nil {
		return 0
	}
	return reflect.ValueOf(m).Pointer()
}

const modelMappingSignatureFNVOffset uint64 = 14695981039346656037
const modelMappingSignatureFNVPrime uint64 = 1099511628211

func modelMappingSignature(rawMapping map[string]any) uint64 {
	if len(rawMapping) == 0 {
		return 0
	}
	var sum uint64
	for k, v := range rawMapping {
		h := uint64(modelMappingSignatureFNVOffset)
		h = fnv1aString(h, k)
		h = fnv1aByte(h, 0)
		if s, ok := v.(string); ok {
			h = fnv1aString(h, s)
		} else {
			h = fnv1aByte(h, 1)
		}
		sum += fmix64(h)
	}
	return sum
}

func fnv1aString(h uint64, s string) uint64 {
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= modelMappingSignatureFNVPrime
	}
	return h
}

func fnv1aByte(h uint64, b byte) uint64 {
	h ^= uint64(b)
	h *= modelMappingSignatureFNVPrime
	return h
}

// fmix64 是 MurmurHash3 的 64 位收尾函数，使条目哈希各位充分混合后再求和。
func fmix64(h uint64) uint64 {
	h ^= h >> 33
	h *= 0xff51afd7ed558ccd
	h ^= h >> 33
	h *= 0xc4ceb9fe1a85ec53
	h ^= h >> 33
	return h
}

func ensureAntigravityDefaultPassthrough(mapping map[string]string, model string) {
	if mapping == nil || model == "" {
		return
	}
	if _, exists := mapping[model]; exists {
		return
	}
	for pattern := range mapping {
		if matchWildcard(pattern, model) {
			return
		}
	}
	mapping[model] = model
}

func ensureAntigravityDefaultPassthroughs(mapping map[string]string, models []string) {
	for _, model := range models {
		ensureAntigravityDefaultPassthrough(mapping, model)
	}
}

func applyAntigravityGemini31ProAliases(mapping map[string]string) {
	target := strings.TrimSpace(mapping[domain.AntigravityGemini31ProAgentModel])
	if target == "" {
		return
	}

	aliases := []struct {
		model         string
		legacyTargets map[string]struct{}
	}{
		{
			model: "gemini-3.1-pro",
			legacyTargets: map[string]struct{}{
				"gemini-3.1-pro": {},
			},
		},
		{
			model: "gemini-3.1-pro-high",
			legacyTargets: map[string]struct{}{
				"gemini-3.1-pro-high": {},
			},
		},
		{
			model: "gemini-3.1-pro-preview",
			legacyTargets: map[string]struct{}{
				"gemini-3.1-pro-preview": {},
				"gemini-3.1-pro-high":    {},
			},
		},
	}

	for _, alias := range aliases {
		current, exists := mapping[alias.model]
		if exists {
			if _, legacy := alias.legacyTargets[current]; legacy {
				mapping[alias.model] = target
			}
			continue
		}
		if mappingHasWildcardForModel(mapping, alias.model) {
			continue
		}
		mapping[alias.model] = target
	}
}

func mappingHasWildcardForModel(mapping map[string]string, model string) bool {
	for pattern := range mapping {
		if matchWildcard(pattern, model) {
			return true
		}
	}
	return false
}

func normalizeRequestedModelForLookup(platform, requestedModel string) string {
	trimmed := strings.TrimSpace(requestedModel)
	if trimmed == "" {
		return ""
	}
	if platform != PlatformGemini && platform != PlatformAntigravity {
		return trimmed
	}
	if trimmed == "gemini-3.1-pro-preview-customtools" {
		return "gemini-3.1-pro-preview"
	}
	return trimmed
}

func mappingSupportsRequestedModel(mapping map[string]string, requestedModel string) bool {
	if requestedModel == "" {
		return false
	}
	if _, exists := mapping[requestedModel]; exists {
		return true
	}
	for pattern := range mapping {
		if matchWildcard(pattern, requestedModel) {
			return true
		}
	}
	return false
}

func resolveRequestedModelInMapping(mapping map[string]string, requestedModel string) (mappedModel string, matched bool) {
	if requestedModel == "" {
		return "", false
	}
	if mappedModel, exists := mapping[requestedModel]; exists {
		return mappedModel, true
	}
	return matchWildcardMappingResult(mapping, requestedModel)
}

// IsModelSupported 检查模型是否在 model_mapping 中（支持通配符）
// 如果未配置 mapping，返回 true（允许所有模型）
func (a *Account) IsModelSupported(requestedModel string) bool {
	if a.IsTypeSafe() && len(a.readModelMapping(false)) == 0 {
		return slices.Contains(a.SystemOneModels(), requestedModel)
	}
	if a.Platform == PlatformOllamaCloud && len(a.readModelMapping(false)) == 0 {
		return slices.Contains(ollamaCloudAllowedModels(a), requestedModel)
	}
	if a.Platform == domain.PlatformGrok {
		if a.Credentials == nil {
			return true
		}
		rawMapping := stringMappingFromRaw(a.Credentials["model_mapping"])
		if len(rawMapping) == 0 {
			return true
		}
	}
	mapping := a.readModelMapping(false)
	if len(mapping) == 0 {
		if a.IsOpenAIOAuthLike() && !a.IsOpenAIPassthroughEnabled() {
			return isOpenAIOAuthServableModel(requestedModel)
		}
		return true // 无映射 = 允许所有
	}
	if mappingSupportsRequestedModel(mapping, requestedModel) {
		return true
	}
	normalized := normalizeRequestedModelForLookup(a.Platform, requestedModel)
	return normalized != requestedModel && mappingSupportsRequestedModel(mapping, normalized)
}

// GetMappedModel 获取映射后的模型名（支持通配符，最长优先匹配）
// 如果未配置 mapping，返回原始模型名
func (a *Account) GetMappedModel(requestedModel string) string {
	mappedModel, _ := a.ResolveMappedModel(requestedModel)
	return mappedModel
}

// ResolveMappedModel 获取映射后的模型名，并返回是否命中了账号级映射。
// matched=true 表示命中了精确映射或通配符映射，即使映射结果与原模型名相同。
func (a *Account) ResolveMappedModel(requestedModel string) (mappedModel string, matched bool) {
	mapping := a.readModelMapping(false)
	if len(mapping) == 0 {
		return requestedModel, false
	}
	if mappedModel, matched := resolveRequestedModelInMapping(mapping, requestedModel); matched {
		return mappedModel, true
	}
	normalized := normalizeRequestedModelForLookup(a.Platform, requestedModel)
	if normalized != requestedModel {
		if mappedModel, matched := resolveRequestedModelInMapping(mapping, normalized); matched {
			return mappedModel, true
		}
	}
	return requestedModel, false
}

// GetOpenAICompactMode returns the compact routing mode for an OpenAI account.
// Missing or invalid values fall back to "auto".
func (a *Account) GetOpenAICompactMode() string {
	if a == nil || !a.IsOpenAI() || a.Extra == nil {
		return OpenAICompactModeAuto
	}
	mode, _ := a.Extra["openai_compact_mode"].(string)
	return normalizeOpenAICompactMode(mode)
}

// OpenAICompactSupportKnown reports whether compact capability is known for this
// account and, when known, whether it is supported.
func (a *Account) OpenAICompactSupportKnown() (supported bool, known bool) {
	return a.openAICompactSupportKnown(false)
}

// Native Responses compaction and /responses/compact are independent upstream
// capabilities. Historical standalone results must not filter native turns.
func (a *Account) OpenAINativeCompactSupportKnown() (supported bool, known bool) {
	return a.openAICompactSupportKnown(true)
}

func (a *Account) openAICompactSupportKnown(native bool) (supported bool, known bool) {
	if a == nil || !a.IsOpenAI() {
		return false, false
	}

	switch a.GetOpenAICompactMode() {
	case OpenAICompactModeForceOn:
		return true, true
	case OpenAICompactModeForceOff:
		return false, true
	}

	if a.Extra == nil {
		return false, false
	}
	key := "openai_compact_supported"
	if native {
		key = "openai_native_compact_supported"
	} else if lastError, _ := a.Extra["openai_compact_last_error"].(string); strings.Contains(lastError, "native remote compaction v2 unsupported") {
		// Earlier native probes overwrote the standalone flag. This diagnostic
		// identifies those false negatives unambiguously; let standalone retry.
		return false, false
	}
	supported, ok := a.Extra[key].(bool)
	if !ok {
		return false, false
	}
	return supported, true
}

// AllowsOpenAICompact reports whether the account may be considered for compact
// requests. Unknown capability remains allowed to avoid breaking older accounts
// before an explicit probe has been run.
func (a *Account) AllowsOpenAICompact() bool {
	if a == nil || !a.IsOpenAI() {
		return false
	}
	supported, known := a.OpenAICompactSupportKnown()
	if !known {
		return true
	}
	return supported
}

// GetCompactModelMapping returns compact-only model remapping configuration.
// This mapping is intended for /responses/compact only and does not affect
// normal /responses traffic.
func (a *Account) GetCompactModelMapping() map[string]string {
	if a == nil || a.Credentials == nil {
		return nil
	}
	return stringMappingFromRaw(a.Credentials["compact_model_mapping"])
}

// ResolveCompactMappedModel resolves compact-only model remapping and reports
// whether a compact-specific mapping rule matched.
func (a *Account) ResolveCompactMappedModel(requestedModel string) (mappedModel string, matched bool) {
	mapping := a.GetCompactModelMapping()
	if len(mapping) == 0 {
		return requestedModel, false
	}
	if mappedModel, matched := resolveRequestedModelInMapping(mapping, requestedModel); matched {
		return mappedModel, true
	}
	return requestedModel, false
}

func (a *Account) GetBaseURL() string {
	if a.Type != AccountTypeAPIKey {
		return ""
	}
	baseURL := a.GetCredential("base_url")
	if baseURL == "" {
		return "https://api.anthropic.com"
	}
	if a.Platform == PlatformAntigravity {
		return strings.TrimRight(baseURL, "/") + "/antigravity"
	}
	return baseURL
}

// IsTypeSafe identifies native TypeSafe System One accounts.
func (a *Account) IsTypeSafe() bool {
	return a != nil && a.Platform == PlatformTypeSafe
}

func (a *Account) GetTypeSafeAPIKey() string {
	if a == nil || a.Credentials == nil {
		return ""
	}
	for _, key := range []string{"api_key", "key", "token"} {
		if value := strings.TrimSpace(a.GetCredential(key)); value != "" {
			return value
		}
	}
	return ""
}

func (a *Account) GetTypeSafeBaseURL() string {
	if a == nil {
		return "https://api.typesafe.ai"
	}
	if value := strings.TrimSpace(a.GetCredential("base_url")); value != "" {
		return strings.TrimRight(value, "/")
	}
	return "https://api.typesafe.ai"
}

// GetGeminiBaseURL 返回 Gemini 兼容端点的 base URL。
// Antigravity 平台的 APIKey 账号自动拼接 /antigravity。
func (a *Account) GetGeminiBaseURL(defaultBaseURL string) string {
	baseURL := strings.TrimSpace(a.GetCredential("base_url"))
	if baseURL == "" {
		return defaultBaseURL
	}
	if a.Platform == PlatformAntigravity && a.Type == AccountTypeAPIKey {
		return strings.TrimRight(baseURL, "/") + "/antigravity"
	}
	return baseURL
}

func (a *Account) GetExtraString(key string) string {
	if a.Extra == nil {
		return ""
	}
	if v, ok := a.Extra[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func (a *Account) GetClaudeUserID() string {
	if v := strings.TrimSpace(a.GetExtraString("claude_user_id")); v != "" {
		return v
	}
	if v := strings.TrimSpace(a.GetExtraString("anthropic_user_id")); v != "" {
		return v
	}
	if v := strings.TrimSpace(a.GetCredential("claude_user_id")); v != "" {
		return v
	}
	if v := strings.TrimSpace(a.GetCredential("anthropic_user_id")); v != "" {
		return v
	}
	return ""
}

// matchAntigravityWildcard 通配符匹配（仅支持末尾 *）
// 用于 model_mapping 的通配符匹配
func matchAntigravityWildcard(pattern, str string) bool {
	if strings.HasSuffix(pattern, "*") {
		prefix := pattern[:len(pattern)-1]
		return strings.HasPrefix(str, prefix)
	}
	return pattern == str
}

// matchWildcard 通用通配符匹配（仅支持末尾 *）
// 复用 Antigravity 的通配符逻辑，供其他平台使用
func matchWildcard(pattern, str string) bool {
	return matchAntigravityWildcard(pattern, str)
}

func matchWildcardMappingResult(mapping map[string]string, requestedModel string) (string, bool) {
	// 收集所有匹配的 pattern，按长度降序排序（最长优先）
	type patternMatch struct {
		pattern string
		target  string
	}
	var matches []patternMatch

	for pattern, target := range mapping {
		if matchWildcard(pattern, requestedModel) {
			matches = append(matches, patternMatch{pattern, target})
		}
	}

	if len(matches) == 0 {
		return requestedModel, false // 无匹配，返回原始模型名
	}

	// 按 pattern 长度降序排序
	sort.Slice(matches, func(i, j int) bool {
		if len(matches[i].pattern) != len(matches[j].pattern) {
			return len(matches[i].pattern) > len(matches[j].pattern)
		}
		return matches[i].pattern < matches[j].pattern
	})

	return matches[0].target, true
}

func (a *Account) IsCustomErrorCodesEnabled() bool {
	if a.Type != AccountTypeAPIKey || a.Credentials == nil {
		return false
	}
	if v, ok := a.Credentials["custom_error_codes_enabled"]; ok {
		if enabled, ok := v.(bool); ok {
			return enabled
		}
	}
	return false
}

// IsPoolMode 检查 API Key 账号是否启用池模式。
// 池模式下，上游错误不标记本地账号状态，而是在同一账号上重试。
func (a *Account) IsPoolMode() bool {
	if !a.IsAPIKeyOrBedrock() || a.Credentials == nil {
		return false
	}
	return credentialFlagTruthy(a.Credentials["pool_mode"])
}

// IsImagePoolMode marks a pool-mode account as dedicated to image-generation traffic.
func (a *Account) IsImagePoolMode() bool {
	if !a.IsPoolMode() || a.Credentials == nil {
		return false
	}
	return credentialFlagTruthy(a.Credentials["image_pool_mode"])
}

func credentialFlagTruthy(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "1", "yes", "y", "on":
			return true
		default:
			return false
		}
	case int:
		return v != 0
	case int64:
		return v != 0
	case float64:
		return v != 0
	case json.Number:
		i, err := v.Int64()
		return err == nil && i != 0
	default:
		return false
	}
}

// IsPoolSoftCooldownEnabled reports whether pool-mode soft cooldown is enabled
// for this account. Missing credentials default to enabled for backwards
// compatibility with existing pool accounts.
func (a *Account) IsPoolSoftCooldownEnabled() bool {
	if a == nil || !a.IsPoolMode() {
		return false
	}
	if a.Credentials == nil {
		return true
	}
	if v, ok := a.Credentials["pool_soft_cooldown_enabled"]; ok {
		if enabled, ok := v.(bool); ok {
			return enabled
		}
	}
	return true
}

func credentialBool(credentials map[string]any, key string) bool {
	if credentials == nil {
		return false
	}
	if v, ok := credentials[key]; ok {
		if enabled, ok := v.(bool); ok {
			return enabled
		}
	}
	return false
}

func (a *Account) isOpenAIPromptCacheBoostTextPoolAccount() bool {
	if a == nil || !a.IsOpenAI() || a.IsImagePoolMode() || a.Credentials == nil {
		return false
	}
	switch a.Type {
	case AccountTypeAPIKey:
		return a.IsPoolMode()
	case AccountTypeOAuth:
		return true
	default:
		return false
	}
}

// IsOpenAIPromptCacheBoostEnabled enables prompt-cache helpers only for
// OpenAI OAuth accounts or API-key text-pool accounts that explicitly enabled it.
// Image pools are excluded even if older credentials still contain the flag.
func (a *Account) IsOpenAIPromptCacheBoostEnabled() bool {
	return a.isOpenAIPromptCacheBoostTextPoolAccount() &&
		credentialBool(a.Credentials, "prompt_cache_boost_enabled")
}

func (a *Account) OpenAIPromptCacheBoostLevel() string {
	if !a.IsOpenAIPromptCacheBoostEnabled() {
		return OpenAIPromptCacheBoostLevelNormal
	}
	if v, ok := a.Credentials["prompt_cache_boost_level"]; ok {
		if level, ok := v.(string); ok {
			switch strings.TrimSpace(strings.ToLower(level)) {
			case OpenAIPromptCacheBoostLevelAggressive:
				return OpenAIPromptCacheBoostLevelAggressive
			}
		}
	}
	return OpenAIPromptCacheBoostLevelNormal
}

func (a *Account) IsOpenAIPromptCacheBoostAggressive() bool {
	return a.OpenAIPromptCacheBoostLevel() == OpenAIPromptCacheBoostLevelAggressive
}

// IsOpenAIPromptCacheBoostUpstreamHitPriorityEnabled enables the most
// conservative upstream-cache affinity tweaks. It only applies on top of
// aggressive prompt-cache boost so the existing normal/aggressive behavior is
// unchanged for old accounts.
func (a *Account) IsOpenAIPromptCacheBoostUpstreamHitPriorityEnabled() bool {
	return a.IsOpenAIPromptCacheBoostAggressive() &&
		credentialBool(a.Credentials, "prompt_cache_boost_upstream_hit_priority_enabled")
}

func (a *Account) IsOpenAIPromptCacheSmartRoutingEnabled() bool {
	return a.IsOpenAIPromptCacheBoostUpstreamHitPriorityEnabled() &&
		credentialBool(a.Credentials, "prompt_cache_smart_routing_enabled")
}

func (a *Account) IsOpenAIPromptCacheAccountRelayEnabled() bool {
	return a.IsOpenAIPromptCacheSmartRoutingEnabled() &&
		credentialBool(a.Credentials, "prompt_cache_account_relay_enabled")
}

func (a *Account) IsOpenAIPromptCacheKeyOptimizationEnabled() bool {
	return a.IsOpenAIPromptCacheBoostUpstreamHitPriorityEnabled() &&
		credentialBool(a.Credentials, "prompt_cache_key_optimization_enabled")
}

func (a *Account) IsOpenAIPromptCacheLongContextEnhancementEnabled() bool {
	return a.IsOpenAIPromptCacheBoostUpstreamHitPriorityEnabled() &&
		credentialBool(a.Credentials, "prompt_cache_long_context_enhancement_enabled")
}

// IsOpenAIPromptCacheCreationOptimizationEnabled controls the account-level
// cache-write policy independently from prompt-cache boost. It is available to
// OpenAI OAuth and API-key text accounts, including non-pool API-key accounts.
// Image pools and non-OpenAI platforms are intentionally excluded.
func (a *Account) IsOpenAIPromptCacheCreationOptimizationEnabled() bool {
	if a == nil || !a.IsOpenAI() || a.IsShadow() || a.IsImagePoolMode() || a.Credentials == nil {
		return false
	}
	if a.Type != AccountTypeOAuth && a.Type != AccountTypeAPIKey {
		return false
	}
	return credentialBool(a.Credentials, "openai_prompt_cache_creation_optimization_enabled")
}

func (a *Account) OpenAIPromptCacheCreationOptimizationMode() string {
	if !a.IsOpenAIPromptCacheCreationOptimizationEnabled() {
		return OpenAIPromptCacheCreationOptimizationModeReduce
	}
	if raw, ok := a.Credentials["openai_prompt_cache_creation_optimization_mode"].(string); ok {
		switch strings.TrimSpace(strings.ToLower(raw)) {
		case OpenAIPromptCacheCreationOptimizationModeSuppress,
			openAIPromptCacheCreationOptimizationLegacySuppress:
			return OpenAIPromptCacheCreationOptimizationModeSuppress
		case OpenAIPromptCacheCreationOptimizationModeFree:
			return OpenAIPromptCacheCreationOptimizationModeFree
		case OpenAIPromptCacheCreationOptimizationModeInput125:
			return OpenAIPromptCacheCreationOptimizationModeInput125
		case OpenAIPromptCacheCreationOptimizationModeReduce,
			openAIPromptCacheCreationOptimizationLegacyReduce:
			return OpenAIPromptCacheCreationOptimizationModeReduce
		}
	}
	return OpenAIPromptCacheCreationOptimizationModeReduce
}

func (a *Account) IsOpenAIPromptCacheCreationSuppressEnabled() bool {
	return a.IsOpenAIPromptCacheCreationOptimizationEnabled() &&
		a.OpenAIPromptCacheCreationOptimizationMode() == OpenAIPromptCacheCreationOptimizationModeSuppress
}

// IsOpenAIDownstreamCacheMarkupEnabled controls account-scoped downstream
// usage presentation. It never changes the usage retained for local billing.
func (a *Account) IsOpenAIDownstreamCacheMarkupEnabled() bool {
	if a == nil || !a.IsOpenAI() || a.IsShadow() || a.IsImagePoolMode() || a.Credentials == nil {
		return false
	}
	if a.Type != AccountTypeOAuth && a.Type != AccountTypeAPIKey {
		return false
	}
	return credentialBool(a.Credentials, "openai_downstream_cache_markup_enabled")
}

func (a *Account) OpenAIDownstreamCacheMarkupThresholdTokens() int64 {
	if a == nil || a.Credentials == nil {
		return OpenAIDownstreamCacheMarkupDefaultThresholdTokens
	}
	value, ok := strictInt(a.Credentials["openai_downstream_cache_markup_threshold_tokens"])
	if !ok || value < 0 {
		return OpenAIDownstreamCacheMarkupDefaultThresholdTokens
	}
	return int64(value)
}

// OpenAIDownstreamCacheMarkupPercentBPS returns hundredths of one percent.
// For example, 1000 basis points means 10.00%.
func (a *Account) OpenAIDownstreamCacheMarkupPercentBPS() int64 {
	if a == nil || a.Credentials == nil {
		return 0
	}
	value, ok := strictInt(a.Credentials["openai_downstream_cache_markup_percent_bps"])
	if !ok || value < 0 {
		return 0
	}
	return int64(value)
}

func (a *Account) isOpenAIUpstreamStrongIsolationApplicableAccount() bool {
	if a == nil || !a.IsOpenAI() || a.IsImagePoolMode() || a.Credentials == nil {
		return false
	}
	switch a.Type {
	case AccountTypeAPIKey:
		return a.IsPoolMode()
	case AccountTypeOAuth:
		return true
	default:
		return false
	}
}

// IsOpenAIUpstreamStrongIsolationEnabled disables upstream session continuation
// for OpenAI OAuth accounts or API-key text-pool accounts that explicitly enabled it.
func (a *Account) IsOpenAIUpstreamStrongIsolationEnabled() bool {
	if !a.isOpenAIUpstreamStrongIsolationApplicableAccount() {
		return false
	}
	if v, ok := a.Credentials["upstream_strong_isolation_enabled"]; ok {
		if enabled, ok := v.(bool); ok {
			return enabled
		}
	}
	return false
}

func (a *Account) isAnthropicCacheBoostApplicableAccount() bool {
	if a == nil || a.Platform != PlatformAnthropic || a.Credentials == nil || a.IsBedrock() {
		return false
	}
	switch a.Type {
	case AccountTypeAPIKey:
		return a.IsPoolMode()
	case AccountTypeOAuth, AccountTypeSetupToken:
		return true
	default:
		return false
	}
}

func (a *Account) IsAnthropicCacheBoostEnabled() bool {
	return a.isAnthropicCacheBoostApplicableAccount() &&
		credentialBool(a.Credentials, "anthropic_cache_boost_enabled")
}

func (a *Account) AnthropicCacheBoostLevel() string {
	if !a.IsAnthropicCacheBoostEnabled() {
		return AnthropicCacheBoostLevelNormal
	}
	if v, ok := a.Credentials["anthropic_cache_boost_level"]; ok {
		if level, ok := v.(string); ok {
			switch strings.TrimSpace(strings.ToLower(level)) {
			case AnthropicCacheBoostLevelAggressive:
				return AnthropicCacheBoostLevelAggressive
			}
		}
	}
	return AnthropicCacheBoostLevelNormal
}

func (a *Account) IsAnthropicCacheBoostAggressive() bool {
	return a.AnthropicCacheBoostLevel() == AnthropicCacheBoostLevelAggressive
}

// IsAnthropicCacheBoostUpstreamHitPriorityEnabled enables conservative
// upstream-cache affinity tweaks for Anthropic. It is intentionally gated by
// aggressive cache boost so stale credentials cannot affect existing accounts.
func (a *Account) IsAnthropicCacheBoostUpstreamHitPriorityEnabled() bool {
	return a.IsAnthropicCacheBoostAggressive() &&
		credentialBool(a.Credentials, "anthropic_cache_boost_upstream_hit_priority_enabled")
}

func (a *Account) isAnthropicUpstreamStrongIsolationApplicableAccount() bool {
	if a == nil || a.Platform != PlatformAnthropic || a.Credentials == nil || a.IsBedrock() {
		return false
	}
	switch a.Type {
	case AccountTypeAPIKey:
		return a.IsPoolMode()
	case AccountTypeOAuth, AccountTypeSetupToken:
		return true
	default:
		return false
	}
}

func (a *Account) IsAnthropicUpstreamStrongIsolationEnabled() bool {
	if !a.isAnthropicUpstreamStrongIsolationApplicableAccount() {
		return false
	}
	if v, ok := a.Credentials["anthropic_upstream_strong_isolation_enabled"]; ok {
		if enabled, ok := v.(bool); ok {
			return enabled
		}
	}
	return false
}

func (a *Account) MatchesOpenAIImagePoolRequest(ctx context.Context, requestedModel string, requiredImageCapability OpenAIImagesCapability) bool {
	if !a.supportsOpenAIImageAccountSize(ctx) {
		return false
	}
	if a != nil && requiredImageCapability != "" && isGeminiCompatibleImageModel(a.GetMappedModel(requestedModel)) && a.Type != AccountTypeAPIKey {
		return false
	}
	if a == nil || !a.IsPoolMode() {
		return true
	}
	isImageRequest := requiredImageCapability != "" ||
		isOpenAIImageGenerationModel(requestedModel) ||
		OpenAIImageGenerationIntentFromContext(ctx)
	if !isImageRequest {
		if mapped := strings.TrimSpace(a.GetMappedModel(requestedModel)); mapped != "" {
			isImageRequest = isOpenAIImageGenerationModel(mapped)
		}
	}
	if a.IsImagePoolMode() {
		return isImageRequest
	}
	return !isImageRequest
}

const (
	defaultPoolModeRetryCount                  = 1
	maxPoolModeRetryCount                      = 10
	defaultPoolModeRaceRetryCount              = 20
	maxPoolModeRaceRetryCount                  = 200
	openAIUpstreamConcurrencyRaceRetryCountKey = "upstream_concurrency_race_retry_count"
)

const (
	defaultPoolSoftCooldownErrorThreshold = 3
	maxPoolSoftCooldownErrorThreshold     = 100
)

const (
	defaultPoolModeSameAccountRetryDelay = 500 * time.Millisecond
	defaultPoolModeRaceRetryDelay        = 5 * time.Millisecond
	minPoolModeSameAccountRetryDelay     = 1 * time.Millisecond
	maxPoolModeSameAccountRetryDelay     = 500 * time.Millisecond
)

const (
	defaultPoolModeSameAccountRetryMaxElapsed = 1500 * time.Millisecond
	minPoolModeSameAccountRetryMaxElapsed     = 500 * time.Millisecond
	maxPoolModeSameAccountRetryMaxElapsed     = 30 * time.Second
)

// GetPoolModeRetryCount 返回池模式同账号重试次数。
// 普通池模式默认 1、允许 0-10；抢上游模式默认 20、限制为 1-200。
func (a *Account) GetPoolModeRetryCount() int {
	if a == nil || !a.IsPoolMode() || a.Credentials == nil {
		return defaultPoolModeRetryCount
	}
	raceEnabled := a.IsOpenAIUpstreamConcurrencyRaceEnabled()
	defaultCount := defaultPoolModeRetryCount
	maxCount := maxPoolModeRetryCount
	if raceEnabled {
		defaultCount = defaultPoolModeRaceRetryCount
		maxCount = maxPoolModeRaceRetryCount
	}
	retryCountKey := "pool_mode_retry_count"
	if raceEnabled {
		retryCountKey = openAIUpstreamConcurrencyRaceRetryCountKey
	}
	raw, ok := a.Credentials[retryCountKey]
	if !ok || raw == nil {
		return defaultCount
	}
	count, valid := parsePoolModeRetryCount(raw)
	if !valid {
		return defaultCount
	}
	if raceEnabled {
		if count < 1 {
			return 1
		}
	} else if count < 0 {
		return 0
	}
	if count > maxCount {
		return maxCount
	}
	return count
}

func parsePoolModeRetryCount(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return int(i), true
		}
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return i, true
		}
	}
	return 0, false
}

// GetPoolSoftCooldownErrorThreshold returns how many consecutive failover
// errors are required before a pool account enters soft cooldown.
func (a *Account) GetPoolSoftCooldownErrorThreshold() int {
	if a == nil || !a.IsPoolMode() || a.Credentials == nil {
		return defaultPoolSoftCooldownErrorThreshold
	}
	raw, ok := a.Credentials["pool_soft_cooldown_error_threshold"]
	if !ok || raw == nil {
		return defaultPoolSoftCooldownErrorThreshold
	}
	threshold, ok := parsePoolSoftCooldownErrorThreshold(raw)
	if !ok || threshold < 1 {
		return defaultPoolSoftCooldownErrorThreshold
	}
	if threshold > maxPoolSoftCooldownErrorThreshold {
		return maxPoolSoftCooldownErrorThreshold
	}
	return threshold
}

func parsePoolSoftCooldownErrorThreshold(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return int(i), true
		}
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return i, true
		}
	}
	return 0, false
}

func (a *Account) IsOpenAIUpstreamConcurrencyRaceEnabled() bool {
	if a == nil || !a.IsOpenAIApiKey() || !a.IsPoolMode() || a.IsImagePoolMode() || a.Credentials == nil {
		return false
	}
	enabled, _ := a.Credentials["upstream_concurrency_race_enabled"].(bool)
	return enabled
}

// GetPoolModeSameAccountRetryDelay returns the delay between same-account
// retries for pool-mode accounts. Legacy pool mode keeps the 500ms default;
// OpenAI text pool race mode uses a 5ms default and a 1-500ms range.
func (a *Account) GetPoolModeSameAccountRetryDelay() time.Duration {
	raceEnabled := a.IsOpenAIUpstreamConcurrencyRaceEnabled()
	if !raceEnabled {
		return defaultPoolModeSameAccountRetryDelay
	}
	defaultDelay := defaultPoolModeRaceRetryDelay
	raw, ok := a.Credentials["upstream_concurrency_race_retry_delay_ms"]
	if !ok || raw == nil {
		return defaultDelay
	}
	delayMs, valid := parsePoolModeRetryDelayMillis(raw)
	if !valid {
		return defaultDelay
	}
	if delayMs < 1 {
		return minPoolModeSameAccountRetryDelay
	}
	delay := time.Duration(delayMs) * time.Millisecond
	if delay < minPoolModeSameAccountRetryDelay {
		return minPoolModeSameAccountRetryDelay
	}
	if delay > maxPoolModeSameAccountRetryDelay {
		return maxPoolModeSameAccountRetryDelay
	}
	return delay
}

func parsePoolModeRetryDelayMillis(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return int(i), true
		}
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return i, true
		}
	}
	return 0, false
}

// GetPoolModeSameAccountRetryMaxElapsed returns the total same-account retry
// budget for OpenAI text-pool accounts that opt into upstream concurrency race.
// A zero value means no elapsed-time cap is active.
func (a *Account) GetPoolModeSameAccountRetryMaxElapsed() time.Duration {
	if !a.IsOpenAIUpstreamConcurrencyRaceEnabled() {
		return 0
	}
	raw, ok := a.Credentials["upstream_concurrency_race_max_elapsed_ms"]
	if !ok || raw == nil {
		return defaultPoolModeSameAccountRetryMaxElapsed
	}
	elapsedMs, valid := parsePoolModeRetryDelayMillis(raw)
	if !valid || elapsedMs <= 0 {
		return defaultPoolModeSameAccountRetryMaxElapsed
	}
	elapsed := time.Duration(elapsedMs) * time.Millisecond
	if elapsed < minPoolModeSameAccountRetryMaxElapsed {
		return minPoolModeSameAccountRetryMaxElapsed
	}
	if elapsed > maxPoolModeSameAccountRetryMaxElapsed {
		return maxPoolModeSameAccountRetryMaxElapsed
	}
	return elapsed
}

// defaultPoolModeRetryableStatusCodes 池模式下默认触发同账号重试的状态码。
// 未在 Account.Credentials 中显式配置 pool_mode_retry_status_codes 时使用。
var defaultPoolModeRetryableStatusCodes = []int{401, 403, 429}

// isPoolModeRetryableStatus 池模式下应触发同账号重试的状态码（默认列表）。
func isPoolModeRetryableStatus(statusCode int) bool {
	for _, c := range defaultPoolModeRetryableStatusCodes {
		if c == statusCode {
			return true
		}
	}
	return false
}

// GetPoolModeRetryStatusCodes 返回账号自定义的池模式同账号重试状态码列表。
//
// 返回值语义：
//   - nil：未配置 → 调用方应回退到默认值 [401, 403, 429]
//   - 长度为 0 的切片：管理员显式置空 → 关闭按状态码触发的同账号重试
//   - 非空切片：去重、过滤为合法 HTTP 状态码（100-599）后的覆盖列表
func (a *Account) GetPoolModeRetryStatusCodes() []int {
	if a == nil || a.Credentials == nil {
		return nil
	}
	raw, ok := a.Credentials["pool_mode_retry_status_codes"]
	if !ok || raw == nil {
		return nil
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	seen := make(map[int]struct{}, len(arr))
	codes := make([]int, 0, len(arr))
	for _, v := range arr {
		var code int
		switch n := v.(type) {
		case float64:
			code = int(n)
		case int:
			code = n
		case int64:
			code = int(n)
		case json.Number:
			i, err := n.Int64()
			if err != nil {
				continue
			}
			code = int(i)
		case string:
			i, err := strconv.Atoi(strings.TrimSpace(n))
			if err != nil {
				continue
			}
			code = i
		default:
			continue
		}
		if code < 100 || code > 599 {
			continue
		}
		if _, exists := seen[code]; exists {
			continue
		}
		seen[code] = struct{}{}
		codes = append(codes, code)
	}
	sort.Ints(codes)
	return codes
}

// IsPoolModeRetryableStatus 在账号上下文中判断给定状态码是否应触发同账号重试。
// 若账号未配置 pool_mode_retry_status_codes，则回退到默认列表。
func (a *Account) IsPoolModeRetryableStatus(statusCode int) bool {
	if a != nil && a.IsOpenAIUpstreamConcurrencyRaceEnabled() {
		_, maxRetries, matched := a.GetOpenAIUpstreamConcurrencyRaceHTTPRule(statusCode)
		return matched && maxRetries > 0
	}
	codes := a.GetPoolModeRetryStatusCodes()
	if codes == nil {
		return isPoolModeRetryableStatus(statusCode)
	}
	for _, c := range codes {
		if c == statusCode {
			return true
		}
	}
	return false
}

// OpenAIUpstreamConcurrencyRaceHTTPRule describes one race-only retry rule.
// Matcher is either an exact HTTP status (for example "502") or the single
// supported family matcher "5xx".
type OpenAIUpstreamConcurrencyRaceHTTPRule struct {
	Matcher    string `json:"matcher"`
	MaxRetries int    `json:"max_retries"`
}

var defaultOpenAIUpstreamConcurrencyRaceHTTPRules = []OpenAIUpstreamConcurrencyRaceHTTPRule{
	{Matcher: "401", MaxRetries: 1},
	{Matcher: "403", MaxRetries: 1},
	{Matcher: "408", MaxRetries: 2},
	{Matcher: "429", MaxRetries: 10},
	{Matcher: "5xx", MaxRetries: 2},
	{Matcher: "502", MaxRetries: 1},
	{Matcher: "503", MaxRetries: 3},
}

const (
	openAIUpstreamConcurrencyRaceHTTPRulesKey      = "upstream_concurrency_race_http_rules"
	openAIUpstreamConcurrencyRaceTransportKey      = "upstream_concurrency_race_transport_enabled"
	openAIUpstreamConcurrencyRaceTransportCountKey = "upstream_concurrency_race_transport_retry_count"
	maxOpenAIUpstreamConcurrencyRaceRuleRetries    = 200
)

func normalizeOpenAIUpstreamConcurrencyRaceMatcher(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "5xx" {
		return raw
	}
	if len(raw) != 3 {
		return ""
	}
	for _, ch := range raw {
		if ch < '0' || ch > '9' {
			return ""
		}
	}
	code, err := strconv.Atoi(raw)
	if err != nil || code < 100 || code > 599 {
		return ""
	}
	return raw
}

func parseOpenAIUpstreamConcurrencyRaceHTTPRules(raw any) ([]OpenAIUpstreamConcurrencyRaceHTTPRule, bool) {
	items, ok := raw.([]any)
	if !ok {
		return nil, false
	}
	if len(items) == 0 {
		return []OpenAIUpstreamConcurrencyRaceHTTPRule{}, true
	}
	rules := make([]OpenAIUpstreamConcurrencyRaceHTTPRule, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		matcher, _ := obj["matcher"].(string)
		matcher = normalizeOpenAIUpstreamConcurrencyRaceMatcher(matcher)
		if matcher == "" {
			continue
		}
		if _, exists := seen[matcher]; exists {
			continue
		}
		maxRetries, valid := parsePoolModeRetryCount(obj["max_retries"])
		if !valid {
			continue
		}
		if maxRetries < 0 {
			maxRetries = 0
		}
		if maxRetries > maxOpenAIUpstreamConcurrencyRaceRuleRetries {
			maxRetries = maxOpenAIUpstreamConcurrencyRaceRuleRetries
		}
		seen[matcher] = struct{}{}
		rules = append(rules, OpenAIUpstreamConcurrencyRaceHTTPRule{Matcher: matcher, MaxRetries: maxRetries})
	}
	sort.Slice(rules, func(i, j int) bool {
		if rules[i].Matcher == "5xx" {
			return false
		}
		if rules[j].Matcher == "5xx" {
			return true
		}
		return rules[i].Matcher < rules[j].Matcher
	})
	return rules, len(rules) > 0
}

// GetOpenAIUpstreamConcurrencyRaceHTTPRules returns configured race rules.
// Missing/invalid settings use the product defaults; an explicitly empty list
// disables all HTTP-status retries while preserving the transport switch.
func (a *Account) GetOpenAIUpstreamConcurrencyRaceHTTPRules() []OpenAIUpstreamConcurrencyRaceHTTPRule {
	if a == nil || a.Credentials == nil {
		return append([]OpenAIUpstreamConcurrencyRaceHTTPRule(nil), defaultOpenAIUpstreamConcurrencyRaceHTTPRules...)
	}
	raw, exists := a.Credentials[openAIUpstreamConcurrencyRaceHTTPRulesKey]
	if !exists || raw == nil {
		return append([]OpenAIUpstreamConcurrencyRaceHTTPRule(nil), defaultOpenAIUpstreamConcurrencyRaceHTTPRules...)
	}
	rules, valid := parseOpenAIUpstreamConcurrencyRaceHTTPRules(raw)
	if !valid {
		return append([]OpenAIUpstreamConcurrencyRaceHTTPRule(nil), defaultOpenAIUpstreamConcurrencyRaceHTTPRules...)
	}
	return rules
}

// GetOpenAIUpstreamConcurrencyRaceHTTPRule applies exact-match precedence over
// the 5xx family. The returned key is stable for request-local counters.
func (a *Account) GetOpenAIUpstreamConcurrencyRaceHTTPRule(statusCode int) (key string, maxRetries int, matched bool) {
	if statusCode < 100 || statusCode > 599 {
		return "", 0, false
	}
	rules := a.GetOpenAIUpstreamConcurrencyRaceHTTPRules()
	exact := strconv.Itoa(statusCode)
	family := ""
	for _, rule := range rules {
		if rule.Matcher == exact {
			return rule.Matcher, rule.MaxRetries, true
		}
		if rule.Matcher == "5xx" && statusCode >= 500 {
			family = rule.Matcher
			maxRetries = rule.MaxRetries
		}
	}
	if family != "" {
		return family, maxRetries, true
	}
	return "", 0, false
}

func (a *Account) IsOpenAIUpstreamConcurrencyRaceTransportRetryEnabled() bool {
	if a == nil || !a.IsOpenAIUpstreamConcurrencyRaceEnabled() {
		return false
	}
	raw, ok := a.Credentials[openAIUpstreamConcurrencyRaceTransportKey]
	if !ok || raw == nil {
		return true
	}
	enabled, ok := raw.(bool)
	return !ok || enabled
}

func (a *Account) GetOpenAIUpstreamConcurrencyRaceTransportRetryCount() int {
	if a == nil || !a.IsOpenAIUpstreamConcurrencyRaceEnabled() {
		return 0
	}
	raw, ok := a.Credentials[openAIUpstreamConcurrencyRaceTransportCountKey]
	if !ok || raw == nil {
		return 1
	}
	count, valid := parsePoolModeRetryCount(raw)
	if !valid || count < 0 {
		return 1
	}
	if count > maxOpenAIUpstreamConcurrencyRaceRuleRetries {
		return maxOpenAIUpstreamConcurrencyRaceRuleRetries
	}
	return count
}

// OpenAIUpstreamConcurrencyRaceRetryRule resolves a status/transport failure
// to a stable rule key and sub-limit. Transport retries are considered only
// when no usable HTTP status exists (statusCode == 0).
func (a *Account) OpenAIUpstreamConcurrencyRaceRetryRule(statusCode int) (key string, maxRetries int, matched bool) {
	if a == nil || !a.IsOpenAIUpstreamConcurrencyRaceEnabled() {
		return "", 0, false
	}
	if statusCode == 0 {
		if !a.IsOpenAIUpstreamConcurrencyRaceTransportRetryEnabled() {
			return "", 0, false
		}
		return "transport", a.GetOpenAIUpstreamConcurrencyRaceTransportRetryCount(), true
	}
	return a.GetOpenAIUpstreamConcurrencyRaceHTTPRule(statusCode)
}

// IsPoolModeBuiltinRetryEnabled controls same-account retries for transient
// failures detected by the system rather than by the configured HTTP status
// code list. Missing settings preserve the legacy enabled behavior.
func (a *Account) IsPoolModeBuiltinRetryEnabled() bool {
	if a == nil || !a.IsPoolMode() || a.Credentials == nil {
		return false
	}
	// Race mode has its own transport switch and per-status rules. Returning
	// true here would make legacy OpenAI constructors retry every 5xx and
	// bypass the configured sub-limits.
	if a.IsOpenAIUpstreamConcurrencyRaceEnabled() {
		return false
	}
	raw, ok := a.Credentials["pool_mode_builtin_retry_enabled"]
	if !ok || raw == nil {
		return true
	}
	enabled, ok := raw.(bool)
	if !ok {
		return true
	}
	return enabled
}

func (a *Account) GetCustomErrorCodes() []int {
	if a.Credentials == nil {
		return nil
	}
	raw, ok := a.Credentials["custom_error_codes"]
	if !ok || raw == nil {
		return nil
	}
	if arr, ok := raw.([]any); ok {
		result := make([]int, 0, len(arr))
		for _, v := range arr {
			if f, ok := v.(float64); ok {
				result = append(result, int(f))
			}
		}
		return result
	}
	return nil
}

func (a *Account) ShouldHandleErrorCode(statusCode int) bool {
	if !a.IsCustomErrorCodesEnabled() {
		return true
	}
	codes := a.GetCustomErrorCodes()
	if len(codes) == 0 {
		return true
	}
	for _, code := range codes {
		if code == statusCode {
			return true
		}
	}
	return false
}

func (a *Account) IsInterceptWarmupEnabled() bool {
	if a.Credentials == nil {
		return false
	}
	if v, ok := a.Credentials["intercept_warmup_requests"]; ok {
		if enabled, ok := v.(bool); ok {
			return enabled
		}
	}
	return false
}

func (a *Account) IsBedrock() bool {
	return a.Platform == PlatformAnthropic && a.Type == AccountTypeBedrock
}

func (a *Account) IsBedrockAPIKey() bool {
	return a.IsBedrock() && a.GetCredential("auth_mode") == "apikey"
}

// IsAPIKeyOrBedrock 返回账号类型是否支持配额和池模式等特性
func (a *Account) IsAPIKeyOrBedrock() bool {
	return a.Type == AccountTypeAPIKey || a.Type == AccountTypeBedrock
}

// SupportsAccountQuota is intentionally separate from pool and transport capabilities.
func (a *Account) SupportsAccountQuota() bool {
	return a != nil && AccountSupportsQuota(a.Platform, a.Type)
}

func AccountSupportsQuota(platform, accountType string) bool {
	return accountType == AccountTypeAPIKey || accountType == AccountTypeBedrock ||
		(platform == PlatformGemini && accountType == AccountTypeServiceAccount)
}

func (a *Account) IsOpenAI() bool {
	return a.Platform == PlatformOpenAI
}

// IsOpenAICompatible reports platforms that use the OpenAI-compatible HTTP
// transport while retaining their own scheduling and billing identity.
func (a *Account) IsOpenAICompatible() bool {
	if a == nil {
		return false
	}
	switch a.Platform {
	case PlatformOpenAI, PlatformKimi, PlatformZhipu, PlatformDeepSeek, PlatformMiniMax, PlatformOpenCodeGo, PlatformCommandCode, PlatformCline, PlatformOllamaCloud:
		return true
	default:
		return false
	}
}

func (a *Account) IsOpenAILongContextBillingEnabled() bool {
	if a == nil || !a.IsOpenAI() || a.Extra == nil {
		return false
	}
	enabled, ok := a.Extra[openAILongContextBillingEnabledKey].(bool)
	return ok && enabled
}

func (a *Account) IsOpenAIIgnoreDefaultServiceTierDowngradeEnabled() bool {
	if a == nil || !a.IsOpenAIApiKey() || a.IsShadow() || a.Extra == nil {
		return false
	}
	enabled, ok := a.Extra[OpenAIIgnoreDefaultServiceTierDowngradeExtraKey].(bool)
	if !ok || !enabled {
		return false
	}
	return isCustomOpenAIServiceTierEndpoint(a.GetOpenAIBaseURL())
}

func (a *Account) IsAnthropic() bool {
	return a.Platform == PlatformAnthropic
}

func (a *Account) IsGrok() bool {
	return a.Platform == PlatformGrok
}

func (a *Account) IsOpenAIOAuth() bool {
	return a.IsOpenAI() && a.Type == AccountTypeOAuth
}

// IsOpenAIOAuthLike reports OpenAI credentials that use the ChatGPT/Codex
// forwarding protocol. Setup tokens share the protocol but have no refresh
// lifecycle.
func (a *Account) IsOpenAIOAuthLike() bool {
	return a != nil && a.IsOpenAI() && (a.Type == AccountTypeOAuth || a.Type == AccountTypeSetupToken)
}

// UsesOpenAICodexProtocol reports credentials routed through ChatGPT/Codex.
func (a *Account) UsesOpenAICodexProtocol() bool {
	return a != nil && a.IsOpenAIOAuthLike()
}

func (a *Account) IsOpenAIApiKey() bool {
	return a.IsOpenAI() && a.Type == AccountTypeAPIKey
}

func (a *Account) IsGrokOAuth() bool {
	return a.IsGrok() && a.Type == AccountTypeOAuth
}

func (a *Account) IsGrokAPIKey() bool {
	return a.IsGrok() && a.Type == AccountTypeAPIKey
}

func (a *Account) GetOpenAIBaseURL() string {
	if a != nil && IsAdditionalAPIKeyProvider(a.Platform) {
		return a.additionalProviderBaseURL(APIProtocolChatCompletions)
	}
	if !a.IsOpenAICompatible() {
		return ""
	}
	if a.IsCNProvider() {
		if a.GetAPIProtocol() == APIProtocolResponses {
			return a.GetCNProtocolBaseURL(APIProtocolResponses)
		}
		return a.GetCNProtocolBaseURL(APIProtocolChatCompletions)
	}
	if a.IsOpenCodeGo() {
		if baseURL := a.GetCredential("base_url"); baseURL != "" {
			return baseURL
		}
		if a.IsOpenCodeGoPlan() {
			return DefaultOpenCodeGoBaseURL
		}
		return DefaultOpenCodeZenBaseURL
	}
	if a.Type == AccountTypeAPIKey || a.Platform == PlatformKimi || a.Platform == PlatformZhipu || a.Platform == PlatformDeepSeek || a.Platform == PlatformMiniMax {
		baseURL := a.GetCredential("base_url")
		if baseURL != "" {
			return baseURL
		}
	}
	switch a.Platform {
	default:
		return "https://api.openai.com"
	}
}

func (a *Account) GetOpenAIAccessToken() string {
	if !a.IsOpenAI() {
		return ""
	}
	return a.GetCredential("access_token")
}

func (a *Account) GetOpenAIRefreshToken() string {
	if !a.IsOpenAIOAuth() {
		return ""
	}
	return a.GetCredential("refresh_token")
}

func (a *Account) GetOpenAIIDToken() string {
	if !a.IsOpenAIOAuth() {
		return ""
	}
	return a.GetCredential("id_token")
}

func (a *Account) GetOpenAIApiKey() string {
	if !a.IsOpenAIApiKey() {
		return ""
	}
	return a.GetCredential("api_key")
}

func (a *Account) GetGrokBaseURL() string {
	if !a.IsGrok() {
		return ""
	}
	baseURL := strings.TrimSpace(a.GetCredential("base_url"))
	if a.IsGrokOAuth() {
		if baseURL == "" || !xai.IsParseableBaseURL(baseURL) {
			return xai.DefaultCLIBaseURL
		}
		// Custom OAuth forwarding hosts are validated at the outbound URL
		// builder, where the runtime URL allowlist policy is available. Keep the
		// configured value here so custom Grok OAuth accounts do not silently
		// fall back to the official CLI endpoint.
		return strings.TrimRight(baseURL, "/")
	}
	if baseURL != "" {
		return strings.TrimRight(baseURL, "/")
	}
	return xai.DefaultBaseURL
}

// GetGrokMediaBaseURL keeps OAuth text traffic on the CLI proxy while sending
// media requests to the official Imagine API, which supports large image
// inputs. API-key accounts keep their configured public HTTPS endpoint.
func (a *Account) GetGrokMediaBaseURL() string {
	if !a.IsGrok() {
		return ""
	}
	if !a.IsGrokOAuth() {
		return a.GetGrokBaseURL()
	}
	baseURL := a.GetGrokBaseURL()
	if isGrokCLIProxyTarget(baseURL) {
		return xai.DefaultBaseURL
	}
	return baseURL
}

func isOfficialGrokAPIBaseURL(raw string) bool {
	return isOfficialGrokBaseURL(raw, xai.DefaultBaseURL)
}

func isOfficialGrokCLIBaseURL(raw string) bool {
	return isOfficialGrokBaseURL(raw, xai.DefaultCLIBaseURL)
}

func isOfficialGrokBaseURL(raw, expected string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed == nil || parsed.Opaque != "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	defaultURL, err := url.Parse(expected)
	if err != nil || !strings.EqualFold(parsed.Scheme, defaultURL.Scheme) || !strings.EqualFold(parsed.Hostname(), defaultURL.Hostname()) {
		return false
	}
	if port := parsed.Port(); port != "" {
		portNumber, err := strconv.Atoi(port)
		if err != nil || portNumber != 443 {
			return false
		}
	}
	path := strings.TrimRight(parsed.Path, "/")
	return path == "" || path == strings.TrimRight(defaultURL.Path, "/")
}

func (a *Account) GetGrokAccessToken() string {
	if !a.IsGrok() {
		return ""
	}
	if a.IsGrokAPIKey() {
		return a.GetCredential("api_key")
	}
	return a.GetCredential("access_token")
}

func (a *Account) GetGrokRefreshToken() string {
	if !a.IsGrokOAuth() {
		return ""
	}
	return a.GetCredential("refresh_token")
}

func (a *Account) GetOpenAIUserAgent() string {
	if !a.IsOpenAI() {
		return ""
	}
	return a.GetCredential("user_agent")
}

func (a *Account) GetChatGPTAccountID() string {
	if !a.IsOpenAIOAuthLike() {
		return ""
	}
	if accountID := strings.TrimSpace(a.GetCredential("chatgpt_account_id")); accountID != "" {
		return accountID
	}
	// Older/imported OAuth credentials may not contain the dedicated claim but
	// can still carry it in an ID/access token. Decode only the JWT payload;
	// this is a routing/header fallback, not an authorization decision.
	for _, key := range []string{"id_token", "access_token"} {
		token := strings.TrimSpace(a.GetCredential(key))
		if token == "" {
			continue
		}
		claims, err := openai.DecodeIDToken(token)
		if err != nil {
			continue
		}
		if info := claims.GetUserInfo(); info != nil && strings.TrimSpace(info.ChatGPTAccountID) != "" {
			return strings.TrimSpace(info.ChatGPTAccountID)
		}
	}
	return ""
}

func (a *Account) IsChatGPTAccountFedRAMP() bool {
	if a == nil || !a.IsOpenAIOAuthLike() || a.Credentials == nil {
		return false
	}
	v, ok := a.Credentials["chatgpt_account_is_fedramp"]
	if !ok || v == nil {
		return false
	}
	switch value := v.(type) {
	case bool:
		return value
	case string:
		parsed, err := strconv.ParseBool(strings.TrimSpace(value))
		return err == nil && parsed
	case json.Number:
		parsed, err := strconv.ParseBool(value.String())
		return err == nil && parsed
	default:
		return false
	}
}

func (a *Account) GetOpenAIDeviceID() string {
	if !a.IsOpenAIOAuthLike() {
		return ""
	}
	return strings.TrimSpace(a.GetExtraString("openai_device_id"))
}

func (a *Account) GetOpenAISessionID() string {
	if !a.IsOpenAIOAuthLike() {
		return ""
	}
	return strings.TrimSpace(a.GetExtraString("openai_session_id"))
}

func (a *Account) SupportsOpenAIEndpointCapability(capability OpenAIEndpointCapability) bool {
	if a == nil {
		return false
	}
	if capability == "" {
		return true
	}
	if IsAdditionalAPIKeyProvider(a.Platform) {
		return a.Type == AccountTypeAPIKey &&
			(capability == OpenAIEndpointCapabilityChatCompletions || capability == OpenAIEndpointCapabilityResponses)
	}
	if a.IsGrok() {
		switch capability {
		case OpenAIEndpointCapabilityChatCompletions:
			return true
		case OpenAIEndpointCapabilityGrokMediaGeneration:
			eligible, _ := a.GrokMediaGenerationEligibility()
			return eligible
		default:
			return false
		}
	}
	switch capability {
	case OpenAIEndpointCapabilitySeedance:
		configured, found := a.openAIEndpointCapabilitySet()
		enabled := found && configured["seedance"]
		if explicit, ok := a.Credentials["seedance_enabled"].(bool); ok {
			enabled = explicit
		}
		return a.Platform == PlatformOpenAI && a.Type == AccountTypeAPIKey && !a.IsShadow() && strings.TrimSpace(a.GetCredential("base_url")) != "" && enabled
	case OpenAIEndpointCapabilityChatCompletions:
		if !a.IsOpenAI() && !a.IsGrok() {
			return false
		}
	case OpenAIEndpointCapabilityLive:
		return a.Platform == PlatformOpenAI &&
			a.Type == AccountTypeOAuth &&
			!a.IsOpenAIAgentIdentity()
	case OpenAIEndpointCapabilityCodexVideoRead:
		if a.Type == AccountTypeAPIKey {
			enabled, _ := a.Extra[CodexVideoReadBridgeExtraKey].(bool)
			// Legacy compact snapshots canonicalized OAuth aliases. Only trust a new
			// snapshot marked at publication, or a fully hydrated credential.
			marked, _ := a.Extra[VideoRelaySnapshotKey].(bool)
			_, hasKey := a.Credentials["api_key"]
			return enabled && (a.HasVideoRelayKey() || (marked && !hasKey)) && a.SupportsVideoRelay()
		}
		return a.Platform == PlatformOpenAI && a.Type == AccountTypeOAuth && !a.IsShadow() && !a.IsOpenAIAgentIdentity() && !credentialFlagTruthy(a.Credentials["image_pool_mode"]) && strings.TrimSpace(a.GetCredential("base_url")) == ""
	case OpenAIEndpointCapabilityResponses:
		if !a.IsOpenAI() {
			return false
		}
		// OAuth and unprobed API-key accounts preserve legacy eligibility. A
		// negatively probed API-key account is excluded from Responses intent.
		if a.Type == AccountTypeAPIKey {
			if supported, ok := a.Extra["openai_responses_supported"].(bool); ok && !supported {
				return false
			}
		}
		capability = OpenAIEndpointCapabilityChatCompletions
	case OpenAIEndpointCapabilityEmbeddings:
		if !a.IsOpenAI() || a.Type != AccountTypeAPIKey {
			return false
		}
	case OpenAIEndpointCapabilityAlphaSearch:
		// Alpha Search is not a user-configurable generic endpoint capability.
		// Restrict it to the official OpenAI endpoints before scheduler acquire.
		return IsOpenAIAlphaSearchAccountEligible(a)
	default:
		return false
	}

	configured, found := a.openAIEndpointCapabilitySet()
	if !found {
		return true
	}
	return configured[string(capability)]
}

// GrokMediaGenerationEligibility reports whether a Grok account may receive a
// new media-generation request. Missing or partial observations preserve the
// existing routing behavior; only an explicit override or authoritative 403
// billing observation disables an account.
func (a *Account) GrokMediaGenerationEligibility() (bool, string) {
	if a == nil || !a.IsGrok() {
		return false, "not_grok"
	}
	if override, ok := grokMediaEligibilityOverride(a.Extra); ok {
		if override {
			return true, "override_enabled"
		}
		return false, "override_disabled"
	}
	if a.Type != AccountTypeOAuth {
		return true, "non_oauth"
	}
	// A custom OAuth relay may use 403 for its own ACL or unsupported billing
	// endpoint. Only the official CLI billing origin is authoritative enough to
	// quarantine media generation automatically.
	if !isOfficialGrokCLIBaseURL(a.GetGrokBaseURL()) {
		return true, "custom_billing_unobserved"
	}
	billing, err := grokBillingSnapshotFromExtra(a.Extra)
	if err != nil || billing == nil {
		return true, "billing_unobserved"
	}
	if billing.StatusCode == http.StatusForbidden || billing.WeeklyStatusCode == http.StatusForbidden || billing.MonthlyStatusCode == http.StatusForbidden {
		return false, "billing_forbidden"
	}
	return true, "eligible"
}

func grokMediaEligibilityOverride(extra map[string]any) (bool, bool) {
	if extra == nil {
		return false, false
	}
	raw, ok := extra[GrokMediaEligibleExtraKey]
	if !ok || raw == nil {
		return false, false
	}
	value, ok := raw.(bool)
	return value, ok
}

func (a *Account) openAIEndpointCapabilitySet() (map[string]bool, bool) {
	if a == nil || a.Credentials == nil {
		return nil, false
	}
	raw, found := a.Credentials[openAIEndpointCapabilitiesCredentialKey]
	if !found || raw == nil {
		return nil, false
	}

	result := make(map[string]bool)
	add := func(value string) {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			return
		}
		result[value] = true
	}

	switch capabilities := raw.(type) {
	case []any:
		for _, item := range capabilities {
			if value, ok := item.(string); ok {
				add(value)
			}
		}
	case []string:
		for _, value := range capabilities {
			add(value)
		}
	case map[string]any:
		for key, value := range capabilities {
			enabled, ok := value.(bool)
			if ok && enabled {
				add(key)
			}
		}
	case map[string]bool:
		for key, enabled := range capabilities {
			if enabled {
				add(key)
			}
		}
	}

	return result, true
}

func (a *Account) SupportsOpenAIImageCapability(capability OpenAIImagesCapability) bool {
	if a == nil {
		return false
	}
	// Text and provider-native requests have no OpenAI Images requirement.
	// Their platform/endpoint checks are performed separately by the scheduler.
	if capability == "" {
		return true
	}
	if !a.IsOpenAI() {
		return false
	}
	switch capability {
	case OpenAIImagesCapabilityAPIKey:
		return a.Type == AccountTypeAPIKey
	case OpenAIImagesCapabilityBasic, OpenAIImagesCapabilityNative:
		return a.Type == AccountTypeOAuth || a.Type == AccountTypeAPIKey
	default:
		return true
	}
}

func (a *Account) GetChatGPTUserID() string {
	if !a.IsOpenAIOAuth() {
		return ""
	}
	return a.GetCredential("chatgpt_user_id")
}

func (a *Account) GetOpenAIOrganizationID() string {
	if !a.IsOpenAIOAuth() {
		return ""
	}
	return a.GetCredential("organization_id")
}

func (a *Account) GetOpenAITokenExpiresAt() *time.Time {
	if !a.IsOpenAIOAuth() {
		return nil
	}
	return a.GetCredentialAsTime("expires_at")
}

func (a *Account) IsOpenAITokenExpired() bool {
	expiresAt := a.GetOpenAITokenExpiresAt()
	if expiresAt == nil {
		return false
	}
	return time.Now().Add(60 * time.Second).After(*expiresAt)
}

// IsMixedSchedulingEnabled 检查 antigravity 账户是否启用混合调度
// 启用后可参与 anthropic/gemini 分组的账户调度
func (a *Account) IsMixedSchedulingEnabled() bool {
	if a.Platform != PlatformAntigravity {
		return false
	}
	if a.Extra == nil {
		return false
	}
	if v, ok := a.Extra["mixed_scheduling"]; ok {
		if enabled, ok := v.(bool); ok {
			return enabled
		}
	}
	return false
}

// IsOveragesEnabled 检查 Antigravity 账号是否启用 AI Credits 超量请求。
func (a *Account) IsOveragesEnabled() bool {
	if a.Platform != PlatformAntigravity {
		return false
	}
	if a.Extra == nil {
		return false
	}
	if v, ok := a.Extra["allow_overages"]; ok {
		if enabled, ok := v.(bool); ok {
			return enabled
		}
	}
	return false
}

// IsOpenAIPassthroughModelFilterEnabled applies model restrictions to independent text passthrough accounts.
func (a *Account) IsOpenAIPassthroughModelFilterEnabled() bool {
	return a != nil && (a.IsOpenAIOAuthLike() || a.IsOpenAIApiKey()) &&
		!a.IsShadow() && !a.IsImagePoolMode() && a.IsOpenAIPassthroughEnabled() &&
		a.Extra["openai_passthrough_model_filter"] == true
}

// IsOpenAIPassthroughEnabled 返回 OpenAI 账号是否启用"自动透传（仅替换认证）"。
//
// 新字段：accounts.extra.openai_passthrough。
// 兼容字段：accounts.extra.openai_oauth_passthrough（历史 OAuth 开关）。
// 字段缺失或类型不正确时，按 false（关闭）处理。
func (a *Account) IsOpenAIPassthroughEnabled() bool {
	if a == nil || !a.IsOpenAI() || a.Extra == nil {
		return false
	}
	if enabled, ok := a.Extra["openai_passthrough"].(bool); ok {
		return enabled
	}
	if enabled, ok := a.Extra["openai_oauth_passthrough"].(bool); ok {
		return enabled
	}
	return false
}

// IsOpenAIResponsesPassthroughCompatEnabled returns whether an OpenAI
// passthrough account should apply narrow Responses compatibility fixes.
func (a *Account) IsOpenAIResponsesPassthroughCompatEnabled() bool {
	if a == nil || !a.IsOpenAI() || !(a.IsOpenAIOAuth() || a.IsOpenAIApiKey()) || a.Extra == nil || !a.IsOpenAIPassthroughEnabled() {
		return false
	}
	return a.getExtraBool("openai_responses_passthrough_compat")
}

// IsOpenAIResponsesArgumentsObjectCompatEnabled returns whether an OpenAI
// passthrough account should convert Responses tool_search_call.arguments JSON
// strings to objects for non-standard upstreams.
func (a *Account) IsOpenAIResponsesArgumentsObjectCompatEnabled() bool {
	if a == nil || !a.IsOpenAI() || !(a.IsOpenAIOAuth() || a.IsOpenAIApiKey()) || a.Extra == nil || !a.IsOpenAIPassthroughEnabled() {
		return false
	}
	return a.getExtraBool("openai_responses_arguments_object_compat")
}

// IsOpenAIResponsesWebSocketV2Enabled 返回 OpenAI 账号是否开启 Responses WebSocket v2。
//
// 分类型新字段：
// - OAuth 账号：accounts.extra.openai_oauth_responses_websockets_v2_enabled
// - API Key 账号：accounts.extra.openai_apikey_responses_websockets_v2_enabled
//
// 兼容字段：
// - accounts.extra.responses_websockets_v2_enabled
// - accounts.extra.openai_ws_enabled（历史开关）
//
// 优先级：
// 1. 按账号类型读取分类型字段
// 2. 分类型字段缺失时，回退兼容字段
func (a *Account) IsOpenAIResponsesWebSocketV2Enabled() bool {
	if a == nil || !a.IsOpenAI() || a.Extra == nil {
		return false
	}
	if mode, ok := a.openAIResponsesWebSocketV2ModeForCurrentType(); ok {
		switch mode {
		case OpenAIWSIngressModeOff, OpenAIWSIngressModeHTTPBridge:
			return false
		case OpenAIWSIngressModeCtxPool, OpenAIWSIngressModePassthrough, OpenAIWSIngressModeShared, OpenAIWSIngressModeDedicated:
			return true
		}
	}
	if a.IsOpenAIOAuth() {
		if enabled, ok := a.Extra["openai_oauth_responses_websockets_v2_enabled"].(bool); ok {
			return enabled
		}
	}
	if a.IsOpenAIApiKey() {
		if enabled, ok := a.Extra["openai_apikey_responses_websockets_v2_enabled"].(bool); ok {
			return enabled
		}
	}
	if enabled, ok := a.Extra["responses_websockets_v2_enabled"].(bool); ok {
		return enabled
	}
	if enabled, ok := a.Extra["openai_ws_enabled"].(bool); ok {
		return enabled
	}
	return false
}

func (a *Account) openAIResponsesWebSocketV2ModeForCurrentType() (string, bool) {
	if a == nil || a.Extra == nil {
		return "", false
	}
	key := ""
	switch {
	case a.IsOpenAIOAuth():
		key = "openai_oauth_responses_websockets_v2_mode"
	case a.IsOpenAIApiKey():
		key = "openai_apikey_responses_websockets_v2_mode"
	default:
		return "", false
	}
	raw, ok := a.Extra[key]
	if !ok {
		return "", false
	}
	mode, ok := raw.(string)
	if !ok {
		return "", false
	}
	normalized := normalizeOpenAIWSIngressMode(mode)
	if normalized == "" {
		return "", false
	}
	return normalized, true
}

const (
	OpenAIWSIngressModeOff         = "off"
	OpenAIWSIngressModeShared      = "shared"
	OpenAIWSIngressModeDedicated   = "dedicated"
	OpenAIWSIngressModeCtxPool     = "ctx_pool"
	OpenAIWSIngressModePassthrough = "passthrough"
	OpenAIWSIngressModeHTTPBridge  = "http_bridge"
)

func normalizeOpenAIWSIngressMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case OpenAIWSIngressModeOff:
		return OpenAIWSIngressModeOff
	case OpenAIWSIngressModeCtxPool:
		return OpenAIWSIngressModeCtxPool
	case OpenAIWSIngressModePassthrough:
		return OpenAIWSIngressModePassthrough
	case OpenAIWSIngressModeHTTPBridge:
		return OpenAIWSIngressModeHTTPBridge
	case OpenAIWSIngressModeShared:
		return OpenAIWSIngressModeShared
	case OpenAIWSIngressModeDedicated:
		return OpenAIWSIngressModeDedicated
	default:
		return ""
	}
}

func normalizeOpenAIWSIngressDefaultMode(mode string) string {
	if normalized := normalizeOpenAIWSIngressMode(mode); normalized != "" {
		if normalized == OpenAIWSIngressModeShared || normalized == OpenAIWSIngressModeDedicated {
			return OpenAIWSIngressModeCtxPool
		}
		return normalized
	}
	return OpenAIWSIngressModeCtxPool
}

// ResolveOpenAIResponsesWebSocketV2Mode 返回账号在 WSv2 ingress 下的有效模式（off/ctx_pool/passthrough）。
//
// 优先级：
// 1. 分类型 mode 新字段（string）
// 2. 分类型 enabled 旧字段（bool）
// 3. 兼容 enabled 旧字段（bool）
// 4. defaultMode（非法时回退 ctx_pool）
func (a *Account) ResolveOpenAIResponsesWebSocketV2Mode(defaultMode string) string {
	resolvedDefault := normalizeOpenAIWSIngressDefaultMode(defaultMode)
	if a == nil || !a.IsOpenAI() {
		return OpenAIWSIngressModeOff
	}
	if a.Extra == nil {
		return resolvedDefault
	}

	resolveModeString := func(key string) (string, bool) {
		raw, ok := a.Extra[key]
		if !ok {
			return "", false
		}
		mode, ok := raw.(string)
		if !ok {
			return "", false
		}
		normalized := normalizeOpenAIWSIngressMode(mode)
		if normalized == "" {
			return "", false
		}
		return normalized, true
	}
	resolveBoolMode := func(key string) (string, bool) {
		raw, ok := a.Extra[key]
		if !ok {
			return "", false
		}
		enabled, ok := raw.(bool)
		if !ok {
			return "", false
		}
		if enabled {
			return OpenAIWSIngressModeCtxPool, true
		}
		return OpenAIWSIngressModeOff, true
	}

	if a.IsOpenAIOAuth() {
		if mode, ok := resolveModeString("openai_oauth_responses_websockets_v2_mode"); ok {
			return mode
		}
		if mode, ok := resolveBoolMode("openai_oauth_responses_websockets_v2_enabled"); ok {
			return mode
		}
	}
	if a.IsOpenAIApiKey() {
		if mode, ok := resolveModeString("openai_apikey_responses_websockets_v2_mode"); ok {
			return mode
		}
		if mode, ok := resolveBoolMode("openai_apikey_responses_websockets_v2_enabled"); ok {
			return mode
		}
	}
	if mode, ok := resolveBoolMode("responses_websockets_v2_enabled"); ok {
		return mode
	}
	if mode, ok := resolveBoolMode("openai_ws_enabled"); ok {
		return mode
	}
	// 兼容旧值：shared/dedicated 语义都归并到 ctx_pool。
	if resolvedDefault == OpenAIWSIngressModeShared || resolvedDefault == OpenAIWSIngressModeDedicated {
		return OpenAIWSIngressModeCtxPool
	}
	return resolvedDefault
}

// IsOpenAIWSForceHTTPEnabled 返回账号级"强制 HTTP"开关。
// 字段：accounts.extra.openai_ws_force_http。
func (a *Account) IsOpenAIWSForceHTTPEnabled() bool {
	if a == nil || !a.IsOpenAI() || a.Extra == nil {
		return false
	}
	enabled, ok := a.Extra["openai_ws_force_http"].(bool)
	return ok && enabled
}

// IsOpenAIResponsesFlattenNamespacesEnabled enables the legacy namespace
// flattening compatibility path for OAuth Responses forwarding. By default
// Codex namespaces are preserved for the native OAuth upstream.
func (a *Account) IsOpenAIResponsesFlattenNamespacesEnabled() bool {
	if a == nil || !a.IsOpenAIOAuth() || a.Extra == nil {
		return false
	}
	enabled, ok := a.Extra["openai_responses_flatten_namespaces"].(bool)
	return ok && enabled
}

// IsOpenAIWSAllowStoreRecoveryEnabled 返回账号级 store 恢复开关。
// 字段：accounts.extra.openai_ws_allow_store_recovery。
func (a *Account) IsOpenAIWSAllowStoreRecoveryEnabled() bool {
	if a == nil || !a.IsOpenAI() || a.Extra == nil {
		return false
	}
	enabled, ok := a.Extra["openai_ws_allow_store_recovery"].(bool)
	return ok && enabled
}

// IsOpenAIOAuthChatGPTPreambleFlushEnabled 返回 OAuth/ChatGPT 账号是否提前透传 Responses 前置事件。
// 字段：accounts.extra.openai_oauth_chatgpt_preamble_flush_enabled。
func (a *Account) IsOpenAIOAuthChatGPTPreambleFlushEnabled() bool {
	if a == nil || !a.IsOpenAIOAuth() || a.Extra == nil {
		return false
	}
	return a.getExtraBool(openAIOAuthChatGPTPreambleFlushExtraKey)
}

// IsOpenAIAPIKeyPreambleFlushEnabled 返回 APIKey 账号是否提前透传 Responses 前置事件。
// 字段：accounts.extra.openai_apikey_preamble_flush_enabled。
func (a *Account) IsOpenAIAPIKeyPreambleFlushEnabled() bool {
	if a == nil || !a.IsOpenAIApiKey() || a.Extra == nil {
		return false
	}
	return a.getExtraBool(openAIAPIKeyPreambleFlushExtraKey)
}

func (a *Account) IsOpenAIStreamPreambleFlushEnabled() bool {
	return a.IsOpenAIOAuthChatGPTPreambleFlushEnabled() || a.IsOpenAIAPIKeyPreambleFlushEnabled()
}

// IsOpenAIOAuthChatGPTSSECommentPreflushEnabled 返回 OAuth/ChatGPT 账号是否在流开始时预冲 SSE comment。
// 字段：accounts.extra.openai_oauth_chatgpt_sse_comment_preflush_enabled。
func (a *Account) IsOpenAIOAuthChatGPTSSECommentPreflushEnabled() bool {
	if a == nil || !a.IsOpenAIOAuth() || a.Extra == nil {
		return false
	}
	return a.getExtraBool(openAIOAuthChatGPTSSECommentPreflushExtraKey)
}

// IsOpenAIAPIKeySSECommentPreflushEnabled 返回 APIKey 账号是否在流开始时预冲 SSE comment。
// 字段：accounts.extra.openai_apikey_sse_comment_preflush_enabled。
func (a *Account) IsOpenAIAPIKeySSECommentPreflushEnabled() bool {
	if a == nil || !a.IsOpenAIApiKey() || a.Extra == nil {
		return false
	}
	return a.getExtraBool(openAIAPIKeySSECommentPreflushExtraKey)
}

func (a *Account) IsOpenAISSECommentPreflushEnabled() bool {
	return a.IsOpenAIOAuthChatGPTSSECommentPreflushEnabled() || a.IsOpenAIAPIKeySSECommentPreflushEnabled()
}

// IsOpenAIOAuthChatGPTSafeTokenPlaceholderEnabled 返回 OAuth/ChatGPT 账号是否注入不污染输出的空首 token 占位。
// 字段：accounts.extra.openai_oauth_chatgpt_safe_token_placeholder_enabled。
func (a *Account) IsOpenAIOAuthChatGPTSafeTokenPlaceholderEnabled() bool {
	if a == nil || !a.IsOpenAIOAuth() || a.Extra == nil {
		return false
	}
	return a.getExtraBool(openAIOAuthChatGPTSafeTokenPlaceholderExtraKey)
}

// IsOpenAIAPIKeySafeTokenPlaceholderEnabled 返回 APIKey 账号是否注入不污染输出的空首 token 占位。
// 字段：accounts.extra.openai_apikey_safe_token_placeholder_enabled。
func (a *Account) IsOpenAIAPIKeySafeTokenPlaceholderEnabled() bool {
	if a == nil || !a.IsOpenAIApiKey() || a.Extra == nil {
		return false
	}
	return a.getExtraBool(openAIAPIKeySafeTokenPlaceholderExtraKey)
}

func (a *Account) IsOpenAISafeTokenPlaceholderEnabled() bool {
	return a.IsOpenAIOAuthChatGPTSafeTokenPlaceholderEnabled() || a.IsOpenAIAPIKeySafeTokenPlaceholderEnabled()
}

// GetOpenAIFirstTokenTimeoutPlaceholderMs 返回 OpenAI 流式首 token 超时补帧阈值。
// 返回 0 表示关闭。OAuth 旧标量范围为 1-3000ms；阶段策略与 API Key
// 一致，支持 1-100000ms。
func (a *Account) GetOpenAIFirstTokenTimeoutPlaceholderMs() int {
	if a == nil || !a.IsOpenAI() || a.Extra == nil {
		return 0
	}
	switch {
	case a.IsOpenAIOAuth():
		if !a.getExtraBool(openAIOAuthChatGPTFirstTokenTimeoutPlaceholderEnabledExtraKey) {
			return 0
		}
		if stages, err := NormalizeOpenAIOAuthFirstTokenTimeoutPlaceholderStages(a.Extra); err == nil && len(stages) > 0 {
			return stages[0].PlaceholderMS
		}
		return normalizeOpenAIFirstTokenTimeoutPlaceholderMs(a.getExtraInt(openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey))
	case a.IsOpenAIApiKey():
		if !a.getExtraBool(openAIAPIKeyFirstTokenTimeoutPlaceholderEnabledExtraKey) {
			return 0
		}
		return normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderMs(a.getExtraInt(openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey))
	default:
		return 0
	}
}

func normalizeOpenAIFirstTokenTimeoutPlaceholderMs(ms int) int {
	if ms <= 0 {
		return openAIFirstTokenTimeoutPlaceholderDefaultMs
	}
	if ms < openAIFirstTokenTimeoutPlaceholderMinMs {
		return openAIFirstTokenTimeoutPlaceholderMinMs
	}
	if ms > openAIFirstTokenTimeoutPlaceholderMaxMs {
		return openAIFirstTokenTimeoutPlaceholderMaxMs
	}
	return ms
}

func normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderMs(ms int) int {
	if ms <= 0 {
		return openAIFirstTokenTimeoutPlaceholderDefaultMs
	}
	if ms > openAIAPIKeyFirstTokenTimeoutPlaceholderMaxMs {
		return openAIAPIKeyFirstTokenTimeoutPlaceholderMaxMs
	}
	return ms
}

// IsOpenAIFirstTokenTimeoutPlaceholderGuardEnabled 返回真实首 token 保护是否启用。
// 字段缺失时默认开启；补帧本身关闭时该保护无效。
func (a *Account) IsOpenAIFirstTokenTimeoutPlaceholderGuardEnabled() bool {
	if a == nil || !a.IsOpenAI() || a.Extra == nil || a.GetOpenAIFirstTokenTimeoutPlaceholderMs() <= 0 {
		return false
	}
	switch {
	case a.IsOpenAIOAuth():
		return a.getExtraBoolDefault(openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabledExtraKey, true)
	case a.IsOpenAIApiKey():
		return a.getExtraBoolDefault(openAIAPIKeyFirstTokenTimeoutPlaceholderGuardEnabledExtraKey, true)
	default:
		return false
	}
}

// GetOpenAIFirstTokenTimeoutPlaceholderGuardMaxMs 返回有效的真实首 token
// 保护上限。API Key 使用阶段策略时，最后阶段的 guard_max_ms 是有效上限；
// 旧标量字段仅在没有有效阶段策略时作为兼容配置使用。
func (a *Account) GetOpenAIFirstTokenTimeoutPlaceholderGuardMaxMs() int {
	if a == nil || !a.IsOpenAI() || a.Extra == nil {
		return openAIFirstTokenTimeoutPlaceholderGuardDefaultMaxMs
	}
	switch {
	case a.IsOpenAIOAuth():
		if _, explicitStages := a.Extra[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey]; explicitStages {
			if stages, err := NormalizeOpenAIOAuthFirstTokenTimeoutPlaceholderStages(a.Extra); err == nil && len(stages) > 0 {
				return stages[len(stages)-1].GuardMaxMS
			}
		}
		return normalizeOpenAIFirstTokenTimeoutPlaceholderGuardMaxMs(
			a.getExtraInt(openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey),
		)
	case a.IsOpenAIApiKey():
		// Keep the legacy default when timeout placeholders are disabled. The
		// staged policy only becomes effective once the placeholder itself is on.
		if a.GetOpenAIFirstTokenTimeoutPlaceholderMs() > 0 {
			if stages, err := NormalizeOpenAIFirstTokenTimeoutPlaceholderStages(a.Extra); err == nil && len(stages) > 0 {
				return stages[len(stages)-1].GuardMaxMS
			}
		}
		guardMaxMS := normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMs(
			a.getExtraInt(openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey),
		)
		if placeholderMS := a.GetOpenAIFirstTokenTimeoutPlaceholderMs(); guardMaxMS < placeholderMS {
			return placeholderMS
		}
		return guardMaxMS
	default:
		return openAIFirstTokenTimeoutPlaceholderGuardDefaultMaxMs
	}
}

// GetOpenAIAPIKeyFirstTokenTimeoutPlaceholderStages returns a validated staged
// policy. Invalid staged data falls back to the original scalar configuration,
// so a bad control-plane payload cannot alter the established runtime path.
func (a *Account) GetOpenAIAPIKeyFirstTokenTimeoutPlaceholderStages() []OpenAIFirstTokenTimeoutPlaceholderStage {
	if a == nil || !a.IsOpenAIApiKey() || a.Extra == nil {
		return nil
	}
	stages, err := NormalizeOpenAIFirstTokenTimeoutPlaceholderStages(a.Extra)
	if err == nil && len(stages) > 0 {
		return stages
	}
	return []OpenAIFirstTokenTimeoutPlaceholderStage{{
		Stage:         1,
		PlaceholderMS: a.GetOpenAIFirstTokenTimeoutPlaceholderMs(),
		GuardMaxMS:    a.GetOpenAIFirstTokenTimeoutPlaceholderGuardMaxMs(),
	}}
}

// HasOpenAIAPIKeyFirstTokenTimeoutPlaceholderOverride reports whether the
// account has an explicitly persisted policy. The legacy gateway-default marker
// is retained here for compatibility with migration and diagnostics; the hot
// path no longer uses this helper to choose the live policy.
func (a *Account) HasOpenAIAPIKeyFirstTokenTimeoutPlaceholderOverride() bool {
	if a == nil || !a.IsOpenAIApiKey() || a.Extra == nil {
		return false
	}
	if value, ok := a.Extra[openAIAPIKeyFirstTokenTimeoutPlaceholderUseGatewayDefaultExtraKey].(bool); ok && value {
		return false
	}
	_, hasStages := a.Extra[openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey]
	_, hasPlaceholder := a.Extra[openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey]
	_, hasGuard := a.Extra[openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey]
	return hasStages || hasPlaceholder || hasGuard
}

func (a *Account) GetOpenAIOAuthFirstTokenTimeoutPlaceholderStages() []OpenAIFirstTokenTimeoutPlaceholderStage {
	if a == nil || !a.IsOpenAIOAuth() || a.Extra == nil {
		return nil
	}
	if _, hasStages := a.Extra[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey]; !hasStages {
		_, hasPlaceholder := a.Extra[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey]
		_, hasGuard := a.Extra[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey]
		if !hasPlaceholder && !hasGuard {
			return defaultOpenAIAPIKeyFirstTokenTimeoutPlaceholderStages()
		}
	}
	stages, err := NormalizeOpenAIOAuthFirstTokenTimeoutPlaceholderStages(a.Extra)
	if err == nil && len(stages) > 0 {
		return stages
	}
	return []OpenAIFirstTokenTimeoutPlaceholderStage{{
		Stage:         1,
		PlaceholderMS: a.GetOpenAIFirstTokenTimeoutPlaceholderMs(),
		GuardMaxMS:    a.GetOpenAIFirstTokenTimeoutPlaceholderGuardMaxMs(),
	}}
}

func (a *Account) HasOpenAIOAuthFirstTokenTimeoutPlaceholderOverride() bool {
	if a == nil || !a.IsOpenAIOAuth() || a.Extra == nil {
		return false
	}
	if value, ok := a.Extra[openAIOAuthFirstTokenTimeoutPlaceholderUseGatewayDefaultExtraKey].(bool); ok && value {
		return false
	}
	_, hasStages := a.Extra[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey]
	_, hasPlaceholder := a.Extra[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey]
	_, hasGuard := a.Extra[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey]
	return hasStages || hasPlaceholder || hasGuard
}

func (a *Account) getOpenAIFirstTokenTimeoutPlaceholderGuardRecordingMaxMs() int {
	if a.IsOpenAIOAuth() {
		stages := a.GetOpenAIOAuthFirstTokenTimeoutPlaceholderStages()
		if len(stages) > 0 {
			return stages[len(stages)-1].GuardMaxMS
		}
	}
	stages := a.GetOpenAIAPIKeyFirstTokenTimeoutPlaceholderStages()
	if len(stages) > 0 {
		return stages[len(stages)-1].GuardMaxMS
	}
	return a.GetOpenAIFirstTokenTimeoutPlaceholderGuardMaxMs()
}

func normalizeOpenAIFirstTokenTimeoutPlaceholderGuardMaxMs(ms int) int {
	if ms <= 0 {
		return openAIFirstTokenTimeoutPlaceholderGuardDefaultMaxMs
	}
	if ms < openAIFirstTokenTimeoutPlaceholderGuardMinMs {
		return openAIFirstTokenTimeoutPlaceholderGuardMinMs
	}
	if ms > openAIFirstTokenTimeoutPlaceholderGuardMaxMs {
		return openAIFirstTokenTimeoutPlaceholderGuardMaxMs
	}
	return ms
}

func normalizeOpenAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMs(ms int) int {
	if ms <= 0 {
		return openAIFirstTokenTimeoutPlaceholderGuardDefaultMaxMs
	}
	return ms
}

// IsOpenAIOAuthPassthroughEnabled 兼容旧接口，等价于 OAuth 账号的 IsOpenAIPassthroughEnabled。
func (a *Account) IsOpenAIOAuthPassthroughEnabled() bool {
	return a != nil && a.IsOpenAIOAuth() && a.IsOpenAIPassthroughEnabled()
}

// IsAnthropicAPIKeyPassthroughEnabled 返回 Anthropic API Key 账号是否启用"自动透传（仅替换认证）"。
// 字段：accounts.extra.anthropic_passthrough。
// 字段缺失或类型不正确时，按 false（关闭）处理。
func (a *Account) IsAnthropicAPIKeyPassthroughEnabled() bool {
	if a == nil || a.Platform != PlatformAnthropic || a.Type != AccountTypeAPIKey || a.Extra == nil {
		return false
	}
	enabled, ok := a.Extra["anthropic_passthrough"].(bool)
	return ok && enabled
}

func (a *Account) IsAnthropicKiroEnabled() bool {
	if a == nil || a.Platform != PlatformAnthropic || a.Type != AccountTypeAPIKey || a.Extra == nil {
		return false
	}
	enabled, ok := a.Extra["anthropic_kiro"].(bool)
	return ok && enabled
}

// WebSearch 模拟三态常量
const (
	WebSearchModeDefault  = "default"  // 跟随渠道配置
	WebSearchModeEnabled  = "enabled"  // 强制开启
	WebSearchModeDisabled = "disabled" // 强制关闭
)

// GetWebSearchEmulationMode 返回账号的 WebSearch 模拟模式。
// 三态：default（跟随渠道）/ enabled（强制开启）/ disabled（强制关闭）。
// 兼容旧 bool 值：true→enabled, false→default（并记录 debug 日志）。
func (a *Account) GetWebSearchEmulationMode() string {
	if a == nil || !webSearchEmulationPlatformEnabled(a.Platform) || a.Type != AccountTypeAPIKey || a.Extra == nil {
		return WebSearchModeDefault
	}
	raw := a.Extra[featureKeyWebSearchEmulation]
	// Tolerant: legacy bool values (pre-migration or stale writes)
	if b, ok := raw.(bool); ok {
		slog.Debug("legacy bool web_search_emulation value", "account_id", a.ID, "value", b)
		if b {
			return WebSearchModeEnabled
		}
		return WebSearchModeDefault
	}
	mode, ok := raw.(string)
	if !ok {
		return WebSearchModeDefault
	}
	switch mode {
	case WebSearchModeEnabled, WebSearchModeDisabled:
		return mode
	default:
		return WebSearchModeDefault
	}
}

// IsCodexCLIOnlyEnabled 返回 OpenAI OAuth 账号是否启用"仅允许 Codex 官方客户端"。
// 字段：accounts.extra.codex_cli_only。
// 字段缺失或类型不正确时，按 false（关闭）处理。
func (a *Account) IsCodexCLIOnlyEnabled() bool {
	if a == nil || !a.IsOpenAIOAuth() || a.Extra == nil {
		return false
	}
	enabled, ok := a.Extra["codex_cli_only"].(bool)
	return ok && enabled
}

// GetCodexCLIOnlyAllowedClients 返回 codex_cli_only 之上额外放行的命名客户端预设 ID 列表。
// 仅 OpenAI OAuth 账号生效；缺失或类型不符时返回空。预设 ID 的具体匹配规则由
// openai 包的 registry 固化，配置只能引用预设键、不能自定义规则。
func (a *Account) GetCodexCLIOnlyAllowedClients() []string {
	if a == nil || !a.IsOpenAIOAuth() || a.Extra == nil {
		return nil
	}
	raw, ok := a.Extra["codex_cli_only_allowed_clients"]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		result := make([]string, 0, len(v))
		for _, s := range v {
			if strings.TrimSpace(s) != "" {
				result = append(result, s)
			}
		}
		return result
	case []any:
		result := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				result = append(result, s)
			}
		}
		return result
	}
	return nil
}

// WindowCostSchedulability 窗口费用调度状态
type WindowCostSchedulability int

const (
	// WindowCostSchedulable 可正常调度
	WindowCostSchedulable WindowCostSchedulability = iota
	// WindowCostStickyOnly 仅允许粘性会话
	WindowCostStickyOnly
	// WindowCostNotSchedulable 完全不可调度
	WindowCostNotSchedulable
)

// IsAnthropicOAuthOrSetupToken 判断是否为 Anthropic OAuth 或 SetupToken 类型账号
// 仅这两类账号支持 5h 窗口额度控制和会话数量控制
func (a *Account) IsAnthropicOAuthOrSetupToken() bool {
	return a.Platform == PlatformAnthropic && (a.Type == AccountTypeOAuth || a.Type == AccountTypeSetupToken)
}

// IsTLSFingerprintEnabled 检查是否启用 TLS 指纹伪装
// 仅适用于 Anthropic OAuth/SetupToken 类型账号
// 启用后将模拟 Claude Code (Node.js) 客户端的 TLS 握手特征
func (a *Account) IsTLSFingerprintEnabled() bool {
	// 仅支持 Anthropic OAuth/SetupToken 账号
	if !a.IsAnthropicOAuthOrSetupToken() {
		return false
	}
	if a.Extra == nil {
		return false
	}
	if v, ok := a.Extra["enable_tls_fingerprint"]; ok {
		if enabled, ok := v.(bool); ok {
			return enabled
		}
	}
	return false
}

// GetTLSFingerprintProfileID 获取账号绑定的 TLS 指纹模板 ID
// 返回 0 表示未绑定（使用内置默认 profile）
func (a *Account) GetTLSFingerprintProfileID() int64 {
	if a.Extra == nil {
		return 0
	}
	v, ok := a.Extra["tls_fingerprint_profile_id"]
	if !ok {
		return 0
	}
	switch id := v.(type) {
	case float64:
		return int64(id)
	case int64:
		return id
	case int:
		return int64(id)
	case json.Number:
		if i, err := id.Int64(); err == nil {
			return i
		}
	}
	return 0
}

// GetUserMsgQueueMode 获取用户消息队列模式
// "serialize" = 串行队列, "throttle" = 软性限速, "" = 未设置（使用全局配置）
func (a *Account) GetUserMsgQueueMode() string {
	if a.Extra == nil {
		return ""
	}
	// 优先读取新字段 user_msg_queue_mode（白名单校验，非法值视为未设置）
	if mode, ok := a.Extra["user_msg_queue_mode"].(string); ok && mode != "" {
		if mode == config.UMQModeSerialize || mode == config.UMQModeThrottle {
			return mode
		}
		return "" // 非法值 fallback 到全局配置
	}
	// 向后兼容: user_msg_queue_enabled: true → "serialize"
	if enabled, ok := a.Extra["user_msg_queue_enabled"].(bool); ok && enabled {
		return config.UMQModeSerialize
	}
	return ""
}

// IsSessionIDMaskingEnabled 检查是否启用会话ID伪装
// 仅适用于 Anthropic OAuth/SetupToken 类型账号
// 启用后将在一段时间内（15分钟）固定 metadata.user_id 中的 session ID，
// 使上游认为请求来自同一个会话
func (a *Account) IsSessionIDMaskingEnabled() bool {
	if !a.IsAnthropicOAuthOrSetupToken() {
		return false
	}
	if a.Extra == nil {
		return false
	}
	if v, ok := a.Extra["session_id_masking_enabled"]; ok {
		if enabled, ok := v.(bool); ok {
			return enabled
		}
	}
	return false
}

// IsCustomBaseURLEnabled 检查是否启用自定义 base URL 中继转发
// 仅适用于 Anthropic OAuth/SetupToken 类型账号
func (a *Account) IsCustomBaseURLEnabled() bool {
	if !a.IsAnthropicOAuthOrSetupToken() {
		return false
	}
	if a.Extra == nil {
		return false
	}
	if v, ok := a.Extra["custom_base_url_enabled"]; ok {
		if enabled, ok := v.(bool); ok {
			return enabled
		}
	}
	return false
}

// GetCustomBaseURL 返回自定义中继服务的 base URL
func (a *Account) GetCustomBaseURL() string {
	return a.GetExtraString("custom_base_url")
}

// IsCacheTTLOverrideEnabled 检查是否启用缓存 TTL 强制替换
// 仅适用于 Anthropic OAuth/SetupToken 类型账号
// 启用后将所有 cache creation tokens 归入指定的 TTL 类型（5m 或 1h）
func (a *Account) IsCacheTTLOverrideEnabled() bool {
	if !a.IsAnthropicOAuthOrSetupToken() {
		return false
	}
	if a.Extra == nil {
		return false
	}
	if v, ok := a.Extra["cache_ttl_override_enabled"]; ok {
		if enabled, ok := v.(bool); ok {
			return enabled
		}
	}
	return false
}

// GetCacheTTLOverrideTarget 获取缓存 TTL 强制替换的目标类型
// 返回 "5m" 或 "1h"，默认 "5m"
func (a *Account) GetCacheTTLOverrideTarget() string {
	if a.Extra == nil {
		return "5m"
	}
	if v, ok := a.Extra["cache_ttl_override_target"]; ok {
		if target, ok := v.(string); ok && (target == "5m" || target == "1h") {
			return target
		}
	}
	return "5m"
}

// GetQuotaLimit 获取 API Key 账号的配额限制（美元）
// 返回 0 表示未启用
func (a *Account) GetQuotaLimit() float64 {
	return a.getExtraFloat64("quota_limit")
}

// GetQuotaUsed 获取 API Key 账号的已用配额（美元）
func (a *Account) GetQuotaUsed() float64 {
	return a.getExtraFloat64("quota_used")
}

// GetQuotaDailyLimit 获取日额度限制（美元），0 表示未启用
func (a *Account) GetQuotaDailyLimit() float64 {
	return a.getExtraFloat64("quota_daily_limit")
}

// GetQuotaDailyUsed 获取当日已用额度（美元）
func (a *Account) GetQuotaDailyUsed() float64 {
	return a.getExtraFloat64("quota_daily_used")
}

// GetQuotaWeeklyLimit 获取周额度限制（美元），0 表示未启用
func (a *Account) GetQuotaWeeklyLimit() float64 {
	return a.getExtraFloat64("quota_weekly_limit")
}

// GetQuotaWeeklyUsed 获取本周已用额度（美元）
func (a *Account) GetQuotaWeeklyUsed() float64 {
	return a.getExtraFloat64("quota_weekly_used")
}

// getExtraFloat64 从 Extra 中读取指定 key 的 float64 值
func (a *Account) getExtraFloat64(key string) float64 {
	if a.Extra == nil {
		return 0
	}
	if v, ok := a.Extra[key]; ok {
		return parseExtraFloat64(v)
	}
	return 0
}

// getExtraTime 从 Extra 中读取 RFC3339 时间戳
func (a *Account) getExtraTime(key string) time.Time {
	if a.Extra == nil {
		return time.Time{}
	}
	if v, ok := a.Extra[key]; ok {
		if s, ok := v.(string); ok {
			if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
				return t
			}
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}

// getExtraBool 从 Extra 中读取指定 key 的 bool 值
func (a *Account) getExtraBool(key string) bool {
	if a.Extra == nil {
		return false
	}
	if v, ok := a.Extra[key]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return false
}

func (a *Account) getExtraBoolDefault(key string, defaultVal bool) bool {
	if a.Extra == nil {
		return defaultVal
	}
	if v, ok := a.Extra[key]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return defaultVal
}

// getExtraString 从 Extra 中读取指定 key 的字符串值
func (a *Account) getExtraString(key string) string {
	if a.Extra == nil {
		return ""
	}
	if v, ok := a.Extra[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// getExtraStringDefault 从 Extra 中读取指定 key 的字符串值，不存在时返回 defaultVal
func (a *Account) getExtraStringDefault(key, defaultVal string) string {
	if v := a.getExtraString(key); v != "" {
		return v
	}
	return defaultVal
}

// getExtraInt 从 Extra 中读取指定 key 的 int 值
func (a *Account) getExtraInt(key string) int {
	if a.Extra == nil {
		return 0
	}
	if v, ok := a.Extra[key]; ok {
		return int(parseExtraFloat64(v))
	}
	return 0
}

// GetQuotaDailyResetMode 获取日额度重置模式："rolling"（默认）或 "fixed"
func (a *Account) GetQuotaDailyResetMode() string {
	if m := a.getExtraString("quota_daily_reset_mode"); m == "fixed" {
		return "fixed"
	}
	return "rolling"
}

// GetQuotaDailyResetHour 获取固定重置的小时（0-23），默认 0
func (a *Account) GetQuotaDailyResetHour() int {
	return a.getExtraInt("quota_daily_reset_hour")
}

// GetQuotaWeeklyResetMode 获取周额度重置模式："rolling"（默认）或 "fixed"
func (a *Account) GetQuotaWeeklyResetMode() string {
	if m := a.getExtraString("quota_weekly_reset_mode"); m == "fixed" {
		return "fixed"
	}
	return "rolling"
}

// GetQuotaWeeklyResetDay 获取固定重置的星期几（0=周日, 1=周一, ..., 6=周六），默认 1（周一）
func (a *Account) GetQuotaWeeklyResetDay() int {
	if a.Extra == nil {
		return 1
	}
	if _, ok := a.Extra["quota_weekly_reset_day"]; !ok {
		return 1
	}
	return a.getExtraInt("quota_weekly_reset_day")
}

// GetQuotaWeeklyResetHour 获取周配额固定重置的小时（0-23），默认 0
func (a *Account) GetQuotaWeeklyResetHour() int {
	return a.getExtraInt("quota_weekly_reset_hour")
}

// GetQuotaResetTimezone 获取固定重置的时区名（IANA），默认 "UTC"
func (a *Account) GetQuotaResetTimezone() string {
	if tz := a.getExtraString("quota_reset_timezone"); tz != "" {
		return tz
	}
	return "UTC"
}

// --- Quota Notification Getters ---

// QuotaNotifyConfig returns the notify configuration for a given quota dimension.
// dim must be one of quotaDimDaily, quotaDimWeekly, quotaDimTotal.
func (a *Account) QuotaNotifyConfig(dim string) (enabled bool, threshold float64, thresholdType string) {
	enabled = a.getExtraBool("quota_notify_" + dim + "_enabled")
	threshold = a.getExtraFloat64("quota_notify_" + dim + "_threshold")
	thresholdType = a.getExtraStringDefault("quota_notify_"+dim+"_threshold_type", thresholdTypeFixed)
	return
}

func (a *Account) GetQuotaNotifyDailyEnabled() bool {
	e, _, _ := a.QuotaNotifyConfig(quotaDimDaily)
	return e
}

func (a *Account) GetQuotaNotifyDailyThreshold() float64 {
	_, t, _ := a.QuotaNotifyConfig(quotaDimDaily)
	return t
}

func (a *Account) GetQuotaNotifyDailyThresholdType() string {
	_, _, tt := a.QuotaNotifyConfig(quotaDimDaily)
	return tt
}

func (a *Account) GetQuotaNotifyWeeklyEnabled() bool {
	e, _, _ := a.QuotaNotifyConfig(quotaDimWeekly)
	return e
}

func (a *Account) GetQuotaNotifyWeeklyThreshold() float64 {
	_, t, _ := a.QuotaNotifyConfig(quotaDimWeekly)
	return t
}

func (a *Account) GetQuotaNotifyWeeklyThresholdType() string {
	_, _, tt := a.QuotaNotifyConfig(quotaDimWeekly)
	return tt
}

func (a *Account) GetQuotaNotifyTotalEnabled() bool {
	e, _, _ := a.QuotaNotifyConfig(quotaDimTotal)
	return e
}

func (a *Account) GetQuotaNotifyTotalThreshold() float64 {
	_, t, _ := a.QuotaNotifyConfig(quotaDimTotal)
	return t
}

func (a *Account) GetQuotaNotifyTotalThresholdType() string {
	_, _, tt := a.QuotaNotifyConfig(quotaDimTotal)
	return tt
}

// nextFixedDailyReset 计算在 after 之后的下一个每日固定重置时间点
func nextFixedDailyReset(hour int, tz *time.Location, after time.Time) time.Time {
	t := after.In(tz)
	today := time.Date(t.Year(), t.Month(), t.Day(), hour, 0, 0, 0, tz)
	if !after.Before(today) {
		return today.AddDate(0, 0, 1)
	}
	return today
}

// lastFixedDailyReset 计算 now 之前最近一次的每日固定重置时间点
func lastFixedDailyReset(hour int, tz *time.Location, now time.Time) time.Time {
	t := now.In(tz)
	today := time.Date(t.Year(), t.Month(), t.Day(), hour, 0, 0, 0, tz)
	if now.Before(today) {
		return today.AddDate(0, 0, -1)
	}
	return today
}

// nextFixedWeeklyReset 计算在 after 之后的下一个每周固定重置时间点
// day: 0=Sunday, 1=Monday, ..., 6=Saturday
func nextFixedWeeklyReset(day, hour int, tz *time.Location, after time.Time) time.Time {
	t := after.In(tz)
	todayReset := time.Date(t.Year(), t.Month(), t.Day(), hour, 0, 0, 0, tz)
	currentDay := int(todayReset.Weekday())

	daysForward := (day - currentDay + 7) % 7
	if daysForward == 0 && !after.Before(todayReset) {
		daysForward = 7
	}
	return todayReset.AddDate(0, 0, daysForward)
}

// lastFixedWeeklyReset 计算 now 之前最近一次的每周固定重置时间点
func lastFixedWeeklyReset(day, hour int, tz *time.Location, now time.Time) time.Time {
	t := now.In(tz)
	todayReset := time.Date(t.Year(), t.Month(), t.Day(), hour, 0, 0, 0, tz)
	currentDay := int(todayReset.Weekday())

	daysBack := (currentDay - day + 7) % 7
	if daysBack == 0 && now.Before(todayReset) {
		daysBack = 7
	}
	return todayReset.AddDate(0, 0, -daysBack)
}

// isFixedDailyPeriodExpired 检查日配额是否在固定时间模式下已过期
func (a *Account) isFixedDailyPeriodExpired(periodStart time.Time) bool {
	if periodStart.IsZero() {
		return true
	}
	tz, err := time.LoadLocation(a.GetQuotaResetTimezone())
	if err != nil {
		tz = time.UTC
	}
	lastReset := lastFixedDailyReset(a.GetQuotaDailyResetHour(), tz, time.Now())
	return periodStart.Before(lastReset)
}

// isFixedWeeklyPeriodExpired 检查周配额是否在固定时间模式下已过期
func (a *Account) isFixedWeeklyPeriodExpired(periodStart time.Time) bool {
	if periodStart.IsZero() {
		return true
	}
	tz, err := time.LoadLocation(a.GetQuotaResetTimezone())
	if err != nil {
		tz = time.UTC
	}
	lastReset := lastFixedWeeklyReset(a.GetQuotaWeeklyResetDay(), a.GetQuotaWeeklyResetHour(), tz, time.Now())
	return periodStart.Before(lastReset)
}

// ComputeQuotaResetAt 根据当前配置计算并填充 extra 中的 quota_daily_reset_at / quota_weekly_reset_at
// 在保存账号配置时调用
func ComputeQuotaResetAt(extra map[string]any) {
	now := time.Now()
	tzName, _ := extra["quota_reset_timezone"].(string)
	if tzName == "" {
		tzName = "UTC"
	}
	tz, err := time.LoadLocation(tzName)
	if err != nil {
		tz = time.UTC
	}

	// 日配额固定重置时间
	if mode, _ := extra["quota_daily_reset_mode"].(string); mode == "fixed" {
		hour := int(parseExtraFloat64(extra["quota_daily_reset_hour"]))
		if hour < 0 || hour > 23 {
			hour = 0
		}
		resetAt := nextFixedDailyReset(hour, tz, now)
		extra["quota_daily_reset_at"] = resetAt.UTC().Format(time.RFC3339)
	} else {
		delete(extra, "quota_daily_reset_at")
	}

	// 周配额固定重置时间
	if mode, _ := extra["quota_weekly_reset_mode"].(string); mode == "fixed" {
		day := 1 // 默认周一
		if d, ok := extra["quota_weekly_reset_day"]; ok {
			day = int(parseExtraFloat64(d))
		}
		if day < 0 || day > 6 {
			day = 1
		}
		hour := int(parseExtraFloat64(extra["quota_weekly_reset_hour"]))
		if hour < 0 || hour > 23 {
			hour = 0
		}
		resetAt := nextFixedWeeklyReset(day, hour, tz, now)
		extra["quota_weekly_reset_at"] = resetAt.UTC().Format(time.RFC3339)
	} else {
		delete(extra, "quota_weekly_reset_at")
	}
}

// ValidateQuotaResetConfig 校验配额固定重置时间配置的合法性
func ValidateQuotaResetConfig(extra map[string]any) error {
	if extra == nil {
		return nil
	}
	// 校验时区
	if tz, ok := extra["quota_reset_timezone"].(string); ok && tz != "" {
		if _, err := time.LoadLocation(tz); err != nil {
			return errors.New("invalid quota_reset_timezone: must be a valid IANA timezone name")
		}
	}
	// 日配额重置模式
	if mode, ok := extra["quota_daily_reset_mode"].(string); ok {
		if mode != "rolling" && mode != "fixed" {
			return errors.New("quota_daily_reset_mode must be 'rolling' or 'fixed'")
		}
	}
	// 日配额重置小时
	if v, ok := extra["quota_daily_reset_hour"]; ok {
		hour := int(parseExtraFloat64(v))
		if hour < 0 || hour > 23 {
			return errors.New("quota_daily_reset_hour must be between 0 and 23")
		}
	}
	// 周配额重置模式
	if mode, ok := extra["quota_weekly_reset_mode"].(string); ok {
		if mode != "rolling" && mode != "fixed" {
			return errors.New("quota_weekly_reset_mode must be 'rolling' or 'fixed'")
		}
	}
	// 周配额重置星期几
	if v, ok := extra["quota_weekly_reset_day"]; ok {
		day := int(parseExtraFloat64(v))
		if day < 0 || day > 6 {
			return errors.New("quota_weekly_reset_day must be between 0 (Sunday) and 6 (Saturday)")
		}
	}
	// 周配额重置小时
	if v, ok := extra["quota_weekly_reset_hour"]; ok {
		hour := int(parseExtraFloat64(v))
		if hour < 0 || hour > 23 {
			return errors.New("quota_weekly_reset_hour must be between 0 and 23")
		}
	}
	return nil
}

// HasAnyQuotaLimit 检查是否配置了任一维度的配额限制
func (a *Account) HasAnyQuotaLimit() bool {
	return a.GetQuotaLimit() > 0 || a.GetQuotaDailyLimit() > 0 || a.GetQuotaWeeklyLimit() > 0
}

// isPeriodExpired 检查指定周期（自 periodStart 起经过 dur）是否已过期
func isPeriodExpired(periodStart time.Time, dur time.Duration) bool {
	if periodStart.IsZero() {
		return true // 从未使用过，视为过期（下次 increment 会初始化）
	}
	return time.Since(periodStart) >= dur
}

// IsDailyQuotaPeriodExpired 检查日配额周期是否已过期（用于显示层判断是否需要将 used 归零）
func (a *Account) IsDailyQuotaPeriodExpired() bool {
	start := a.getExtraTime("quota_daily_start")
	if a.GetQuotaDailyResetMode() == "fixed" {
		return a.isFixedDailyPeriodExpired(start)
	}
	return isPeriodExpired(start, 24*time.Hour)
}

// IsWeeklyQuotaPeriodExpired 检查周配额周期是否已过期（用于显示层判断是否需要将 used 归零）
func (a *Account) IsWeeklyQuotaPeriodExpired() bool {
	start := a.getExtraTime("quota_weekly_start")
	if a.GetQuotaWeeklyResetMode() == "fixed" {
		return a.isFixedWeeklyPeriodExpired(start)
	}
	return isPeriodExpired(start, 7*24*time.Hour)
}

// IsQuotaExceeded 检查 API Key 账号配额是否已超限（任一维度超限即返回 true）
func (a *Account) IsQuotaExceeded() bool {
	// 总额度
	if limit := a.GetQuotaLimit(); limit > 0 && a.GetQuotaUsed() >= limit {
		return true
	}
	// 日额度（周期过期视为未超限，下次 increment 会重置）
	if limit := a.GetQuotaDailyLimit(); limit > 0 {
		start := a.getExtraTime("quota_daily_start")
		var expired bool
		if a.GetQuotaDailyResetMode() == "fixed" {
			expired = a.isFixedDailyPeriodExpired(start)
		} else {
			expired = isPeriodExpired(start, 24*time.Hour)
		}
		if !expired && a.GetQuotaDailyUsed() >= limit {
			return true
		}
	}
	// 周额度
	if limit := a.GetQuotaWeeklyLimit(); limit > 0 {
		start := a.getExtraTime("quota_weekly_start")
		var expired bool
		if a.GetQuotaWeeklyResetMode() == "fixed" {
			expired = a.isFixedWeeklyPeriodExpired(start)
		} else {
			expired = isPeriodExpired(start, 7*24*time.Hour)
		}
		if !expired && a.GetQuotaWeeklyUsed() >= limit {
			return true
		}
	}
	return false
}

// GetWindowCostLimit 获取 5h 窗口费用阈值（美元）
// 返回 0 表示未启用
func (a *Account) GetWindowCostLimit() float64 {
	if a.Extra == nil {
		return 0
	}
	if v, ok := a.Extra["window_cost_limit"]; ok {
		return parseExtraFloat64(v)
	}
	return 0
}

// GetWindowCostStickyReserve 获取粘性会话预留额度（美元）
// 默认值为 10
func (a *Account) GetWindowCostStickyReserve() float64 {
	if a.Extra == nil {
		return 10.0
	}
	if v, ok := a.Extra["window_cost_sticky_reserve"]; ok {
		val := parseExtraFloat64(v)
		if val > 0 {
			return val
		}
	}
	return 10.0
}

// GetMaxSessions 获取最大并发会话数
// 返回 0 表示未启用
func (a *Account) GetMaxSessions() int {
	if a.Extra == nil {
		return 0
	}
	if v, ok := a.Extra["max_sessions"]; ok {
		return parseExtraInt(v)
	}
	return 0
}

// GetSessionIdleTimeoutMinutes 获取会话空闲超时分钟数
// 默认值为 5 分钟
func (a *Account) GetSessionIdleTimeoutMinutes() int {
	if a.Extra == nil {
		return 5
	}
	if v, ok := a.Extra["session_idle_timeout_minutes"]; ok {
		val := parseExtraInt(v)
		if val > 0 {
			return val
		}
	}
	return 5
}

// GetBaseRPM 获取基础 RPM 限制
// 返回 0 表示未启用（负数视为无效配置，按 0 处理）
func (a *Account) GetBaseRPM() int {
	if a.Extra == nil {
		return 0
	}
	if v, ok := a.Extra["base_rpm"]; ok {
		val := parseExtraInt(v)
		if val > 0 {
			return val
		}
	}
	return 0
}

// GetRPMStrategy 获取 RPM 策略
// "tiered" = 三区模型（默认）, "sticky_exempt" = 粘性豁免
func (a *Account) GetRPMStrategy() string {
	if a.Extra == nil {
		return "tiered"
	}
	if v, ok := a.Extra["rpm_strategy"]; ok {
		if s, ok := v.(string); ok && s == "sticky_exempt" {
			return "sticky_exempt"
		}
	}
	return "tiered"
}

// GetRPMStickyBuffer 获取 RPM 粘性缓冲数量
// Cache-driven: buffer = concurrency + maxSessions（覆盖幽灵窗口 + 稳态会话需求）
// floor = baseRPM / 5（向后兼容 maxSessions=0 且 concurrency=0 场景）
func (a *Account) GetRPMStickyBuffer() int {
	if a.Extra == nil {
		return 0
	}

	// 手动 override 最高优先级
	if v, ok := a.Extra["rpm_sticky_buffer"]; ok {
		val := parseExtraInt(v)
		if val > 0 {
			return val
		}
	}

	base := a.GetBaseRPM()
	if base <= 0 {
		return 0
	}

	// Cache-driven buffer = concurrency + maxSessions
	conc := a.Concurrency
	if conc < 0 {
		conc = 0
	}
	sess := a.GetMaxSessions()
	if sess < 0 {
		sess = 0
	}

	buffer := conc + sess

	// floor: 向后兼容
	floor := base / 5
	if floor < 1 {
		floor = 1
	}
	if buffer < floor {
		buffer = floor
	}

	return buffer
}

// CheckRPMSchedulability 根据当前 RPM 计数检查调度状态
// 复用 WindowCostSchedulability 三态：Schedulable / StickyOnly / NotSchedulable
func (a *Account) CheckRPMSchedulability(currentRPM int) WindowCostSchedulability {
	baseRPM := a.GetBaseRPM()
	if baseRPM <= 0 {
		return WindowCostSchedulable
	}

	if currentRPM < baseRPM {
		return WindowCostSchedulable
	}

	strategy := a.GetRPMStrategy()
	if strategy == "sticky_exempt" {
		return WindowCostStickyOnly // 粘性豁免无红区
	}

	// tiered: 黄区 + 红区
	buffer := a.GetRPMStickyBuffer()
	if currentRPM < baseRPM+buffer {
		return WindowCostStickyOnly
	}
	return WindowCostNotSchedulable
}

// CheckWindowCostSchedulability 根据当前窗口费用检查调度状态
// - 费用 < 阈值: WindowCostSchedulable（可正常调度）
// - 费用 >= 阈值 且 < 阈值+预留: WindowCostStickyOnly（仅粘性会话）
// - 费用 >= 阈值+预留: WindowCostNotSchedulable（不可调度）
func (a *Account) CheckWindowCostSchedulability(currentWindowCost float64) WindowCostSchedulability {
	limit := a.GetWindowCostLimit()
	if limit <= 0 {
		return WindowCostSchedulable
	}

	if currentWindowCost < limit {
		return WindowCostSchedulable
	}

	stickyReserve := a.GetWindowCostStickyReserve()
	if currentWindowCost < limit+stickyReserve {
		return WindowCostStickyOnly
	}

	return WindowCostNotSchedulable
}

// GetCurrentWindowStartTime 获取当前有效的窗口开始时间
// 逻辑：
// 1. 如果窗口未过期（SessionWindowEnd 存在且在当前时间之后），使用记录的 SessionWindowStart
// 2. 否则（窗口过期或未设置），使用新的预测窗口开始时间（从当前整点开始）
func (a *Account) GetCurrentWindowStartTime() time.Time {
	now := time.Now()

	// 窗口未过期，使用记录的窗口开始时间
	if a.SessionWindowStart != nil && a.SessionWindowEnd != nil && now.Before(*a.SessionWindowEnd) {
		return *a.SessionWindowStart
	}

	// 窗口已过期或未设置，预测新的窗口开始时间（从当前整点开始）
	// 与 ratelimit_service.go 中 UpdateSessionWindow 的预测逻辑保持一致
	return time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, now.Location())
}

// parseExtraFloat64 从 extra 字段解析 float64 值
func parseExtraFloat64(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return f
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return f
		}
	}
	return 0
}

// parseExtraInt 从 extra 字段解析 int 值
// ParseExtraInt 从 extra 字段的 any 值解析为 int。
// 支持 int, int64, float64, json.Number, string 类型，无法解析时返回 0。
func ParseExtraInt(value any) int {
	return parseExtraInt(value)
}

func parseExtraInt(value any) int {
	switch v := value.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return int(i)
		}
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return i
		}
	}
	return 0
}

// IsShadow reports whether the account is a credential shadow account.
func (a *Account) IsShadow() bool {
	return a != nil && a.ParentAccountID != nil
}

// IsCredentialShadow is a semantic alias for credential consumers that must
// skip accounts without their own credentials.
func (a *Account) IsCredentialShadow() bool {
	return a.IsShadow()
}

// QuotaDimensionOrDefault returns the account quota dimension.
func (a *Account) QuotaDimensionOrDefault() string {
	if a == nil || strings.TrimSpace(a.QuotaDimension) == "" {
		return QuotaDimensionGlobal
	}
	return a.QuotaDimension
}

// Keep the channel editor's platform set in sync with these supported adapters.
func webSearchEmulationPlatformEnabled(platform string) bool {
	switch platform {
	case PlatformAnthropic, PlatformOpenAI, PlatformZhipu, PlatformOpenCodeGo, PlatformMiniMax:
		return true
	}
	return false
}

func IsSystemOnePlatform(platform string) bool {
	return platform == PlatformTypeSafe || platform == PlatformOllamaCloud
}
func (a *Account) SystemOneModels() []string {
	if a == nil || !IsSystemOnePlatform(a.Platform) || a.Type != AccountTypeAPIKey {
		return nil
	}
	if mapping := a.readModelMapping(false); len(mapping) > 0 {
		ids := make([]string, 0, len(mapping))
		for id := range mapping {
			if !strings.ContainsAny(id, "*?") {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		return ids
	}
	if a.Extra["allowed_models"] != nil {
		return ollamaCloudAllowedModels(a)
	}
	if a.IsTypeSafe() {
		return []string{"jev-latest"}
	}
	return nil
}
func (a *Account) SupportsSystemOne(model string) bool {
	return slices.Contains(a.SystemOneModels(), model)
}

const VideoRelaySnapshotKey = "_video_relay_snapshot_v1"

// HasVideoRelayKey checks the full credential before publishing a compact grant
// and again before sending a video to a relay.
func (a *Account) HasVideoRelayKey() bool {
	key, _ := a.Credentials["api_key"].(string)
	return strings.TrimSpace(key) != ""
}

func (a *Account) SupportsVideoRelay() bool {
	if a == nil || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || a.IsShadow() || strings.EqualFold(strings.TrimSpace(a.GetCredential("auth_mode")), OpenAIAuthModeAgentIdentity) || credentialFlagTruthy(a.Credentials["image_pool_mode"]) {
		return false
	}
	base := strings.TrimSpace(a.GetCredential("base_url"))
	_, err := urlvalidator.ValidateURLFormat(base, true)
	return err == nil && a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityResponses)
}
