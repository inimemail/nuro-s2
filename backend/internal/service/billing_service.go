package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"math/bits"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagetokens"
	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
)

// APIKeyRateLimitCacheData holds rate limit usage data cached in Redis.
type APIKeyRateLimitCacheData struct {
	GeminiCachePending    float64 `json:"gemini_cache_pending,omitempty"`
	GeminiCacheGeneration int64   `json:"gemini_cache_generation,omitempty"`
	Usage5h               float64 `json:"usage_5h"`
	Usage1d               float64 `json:"usage_1d"`
	Usage7d               float64 `json:"usage_7d"`
	Window5h              int64   `json:"window_5h"` // unix timestamp, 0 = not started
	Window1d              int64   `json:"window_1d"`
	Window7d              int64   `json:"window_7d"`
}

// UserPlatformQuotaKey 标识一个 user×platform，用于脏集出入与批量读。
type UserPlatformQuotaKey struct {
	UserID   int64
	Platform string
}

// UserPlatformQuotaCacheEntry Redis hash 反序列化结果。
//
// SchemaVersion 用于向后兼容：
//   - 0（旧 entry，无 SchemaVersion 字段）→ 视为 cache MISS，强制 refresh
//   - 1（当前版本）→ 包含 limits 和 window_start，可免 DB 查询
//
// limit 字段为 nil 表示"无限额"（DB 中对应列为 NULL）。
const UserPlatformQuotaCacheSchemaV1 = int64(1)

type UserPlatformQuotaCacheEntry struct {
	GeminiCacheDailyUsage, GeminiCacheWeeklyUsage, GeminiCacheMonthlyUsage float64
	GeminiCacheDailyStart, GeminiCacheWeeklyStart, GeminiCacheMonthlyStart *time.Time
	GeminiCachePending                                                     float64
	GeminiCacheGeneration                                                  int64
	DailyUsageUSD                                                          float64
	WeeklyUsageUSD                                                         float64
	MonthlyUsageUSD                                                        float64
	Version                                                                int64
	SchemaVersion                                                          int64

	// 以下字段仅在 SchemaVersion >= 1 时有效
	DailyLimitUSD   *float64
	WeeklyLimitUSD  *float64
	MonthlyLimitUSD *float64

	DailyWindowStart   *time.Time
	WeeklyWindowStart  *time.Time
	MonthlyWindowStart *time.Time
}

// BillingCache defines cache operations for billing service
type BillingCache interface {
	// Balance operations
	GetUserBalance(ctx context.Context, userID int64) (float64, error)
	SetUserBalance(ctx context.Context, userID int64, balance float64) error
	DeductUserBalance(ctx context.Context, userID int64, amount float64) error
	InvalidateUserBalance(ctx context.Context, userID int64) error

	// Subscription operations
	GetSubscriptionCache(ctx context.Context, userID, groupID int64) (*SubscriptionCacheData, error)
	SetSubscriptionCache(ctx context.Context, userID, groupID int64, data *SubscriptionCacheData) error
	UpdateSubscriptionUsage(ctx context.Context, userID, groupID int64, cost float64) error
	InvalidateSubscriptionCache(ctx context.Context, userID, groupID int64) error

	// API Key rate limit operations
	GetAPIKeyRateLimit(ctx context.Context, keyID int64) (*APIKeyRateLimitCacheData, error)
	SetAPIKeyRateLimit(ctx context.Context, keyID int64, data *APIKeyRateLimitCacheData) error
	UpdateAPIKeyRateLimitUsage(ctx context.Context, keyID int64, cost float64) error
	InvalidateAPIKeyRateLimit(ctx context.Context, keyID int64) error

	// user × platform quota 缓存
	GetUserPlatformQuotaCache(ctx context.Context, userID int64, platform string) (*UserPlatformQuotaCacheEntry, bool, error)
	SetUserPlatformQuotaCache(ctx context.Context, userID int64, platform string, entry *UserPlatformQuotaCacheEntry, ttl time.Duration) error
	DeleteUserPlatformQuotaCache(ctx context.Context, userID int64, platform string) error
	// IncrUserPlatformQuotaUsageCache 在缓存命中时累加用量；缓存未命中（key 不存在）静默返回 nil。
	// markDirty=true 时将该 key 的 member 写入 Redis 脏集，供 flusher 批量回写 DB。
	IncrUserPlatformQuotaUsageCache(ctx context.Context, userID int64, platform string, cost float64, ttl time.Duration, markDirty bool) error

	// 脏集读写，供 flusher 使用。
	PopDirtyUserPlatformQuotaKeys(ctx context.Context, n int) ([]UserPlatformQuotaKey, error)
	ReaddDirtyUserPlatformQuotaKeys(ctx context.Context, keys []UserPlatformQuotaKey) error
	BatchGetUserPlatformQuotaCache(ctx context.Context, keys []UserPlatformQuotaKey) ([]*UserPlatformQuotaCacheEntry, error)
}

// ModelPricing 模型价格配置（per-token价格，与LiteLLM格式一致）
type ModelPricing struct {
	vertexPriceOverrides               map[string]bool
	CacheStoragePricePerTokenHour      float64
	InputPricePerToken                 float64 // 每token输入价格 (USD)
	InputPricePerTokenPriority         float64 // priority service tier 下每token输入价格 (USD)
	ImageCacheReadPricePerToken        float64
	ImageCacheReadPriceExplicit        bool
	ImageInputPricePerToken            float64  // 图片输入 token 价格 (USD)，为 0 时回退到 InputPricePerToken
	OutputPricePerToken                float64  // 每token输出价格 (USD)
	OutputPricePerTokenPriority        float64  // priority service tier 下每token输出价格 (USD)
	CacheCreationPricePerToken         float64  // 缓存创建每token价格 (USD)
	CacheCreationPricePerTokenPriority float64  // priority service tier 下缓存创建每token价格 (USD)
	CacheCreationPriceExplicit         bool     // 是否由渠道/区间定价显式设定（为 true 时即使 == 0 也不回退）
	CacheReadPricePerToken             float64  // 缓存读取每token价格 (USD)
	CacheReadPricePerTokenPriority     float64  // priority service tier 下缓存读取每token价格 (USD)
	CacheCreation5mPrice               float64  // 5分钟缓存创建每token价格 (USD)
	CacheCreation1hPrice               float64  // 1小时缓存创建每token价格 (USD)
	SupportsCacheBreakdown             bool     // 是否支持详细的缓存分类
	ScaleCacheBreakdownWithTier        bool     // Opt-in for model catalogs with a uniform priority cache multiplier.
	LongContextInputThreshold          int      // 超过阈值后按整次会话提升输入价格
	LongContextThresholdInclusive      bool     // 达到阈值即应用；默认保持严格大于以兼容既有模型
	LongContextInputMultiplier         float64  // 长上下文整次会话输入倍率
	LongContextOutputMultiplier        float64  // 长上下文整次会话输出倍率
	MaxReasoningEffortMultiplier       *float64 // max 推理等级的额度/计费倍率
	ImageOutputPricePerToken           float64  // 图片输出 token 价格 (USD)
	ImageOutputPriceExplicit           bool     // 是否由渠道定价显式设定（为 true 时即使 == 0 也不回退）
	PricingOverride                    bool     // 是否显式覆盖了会受模型策略影响的价格字段
	PricingOverrideInput               bool
	PricingOverrideOutput              bool
	PricingOverrideCacheRead           bool
}

const (
	openAIGPT54LongContextInputThreshold   = 272000
	openAIGPT54LongContextInputMultiplier  = 2.0
	openAIGPT54LongContextOutputMultiplier = 1.5
)

func normalizeBillingServiceTier(serviceTier string) string {
	return strings.ToLower(strings.TrimSpace(serviceTier))
}

func usePriorityServiceTierPricing(serviceTier string, pricing *ModelPricing) bool {
	if pricing == nil || normalizeBillingServiceTier(serviceTier) != "priority" {
		return false
	}
	return pricing.InputPricePerTokenPriority > 0 || pricing.OutputPricePerTokenPriority > 0 ||
		pricing.CacheCreationPricePerTokenPriority > 0 || pricing.CacheReadPricePerTokenPriority > 0
}

func serviceTierCostMultiplier(serviceTier string) float64 {
	switch normalizeBillingServiceTier(serviceTier) {
	case "priority", OpenAIFastTierUltrafast:
		return 2.0
	case "flex":
		return 0.5
	default:
		return 1.0
	}
}

// UsageTokens 使用的token数量
type UsageTokens struct {
	InputTokens           int
	ImageCacheReadTokens  int
	ImageInputTokens      int
	OutputTokens          int
	CacheCreationTokens   int
	CacheReadTokens       int
	CacheCreation5mTokens int
	CacheCreation1hTokens int
	ImageOutputTokens     int
}

// CostBreakdown 费用明细
type CostBreakdown struct {
	InputCost                 float64
	ImageInputCost            float64
	OutputCost                float64
	ImageOutputCost           float64
	CacheCreationCost         float64
	CacheReadCost             float64
	TotalCost                 float64
	ActualCost                float64 // 应用倍率后的实际费用
	BillingMode               string  // 计费模式（"token"/"per_request"/"image"），由 CalculateCostUnified 填充
	LongContextBillingApplied bool
}

func applyCostBreakdownMultiplier(cost *CostBreakdown, multiplier float64) {
	if cost == nil || multiplier == 1 {
		return
	}
	cost.InputCost *= multiplier
	cost.ImageInputCost *= multiplier
	cost.OutputCost *= multiplier
	cost.ImageOutputCost *= multiplier
	cost.CacheCreationCost *= multiplier
	cost.CacheReadCost *= multiplier
	cost.TotalCost *= multiplier
	cost.ActualCost *= multiplier
}

const claudeFable51MaxReasoningEffortMultiplier = 3.0

func isClaudeFable51Model(model string) bool {
	model = strings.ToLower(strings.TrimSpace(model))
	for _, marker := range []string{"fable-5-1", "fable-5.1", "fable5.1", "fable51"} {
		if at := strings.Index(model, marker); at >= 0 {
			after := at + len(marker)
			if after == len(model) || model[after] < '0' || model[after] > '9' {
				return true
			}
		}
	}
	return false
}

func maxReasoningEffortBillingMultiplier(model, effort string, pricing *ModelPricing) float64 {
	if NormalizeMaxReasoningEffort(effort) != "max" {
		return 1
	}
	if pricing != nil && pricing.MaxReasoningEffortMultiplier != nil && *pricing.MaxReasoningEffortMultiplier > 0 {
		return *pricing.MaxReasoningEffortMultiplier
	}
	if isClaudeFable51Model(model) {
		return claudeFable51MaxReasoningEffortMultiplier
	}
	return 1
}

func resolvedChannelTimeMultiplier(resolved *ResolvedPricing, at time.Time) float64 {
	if resolved == nil || resolved.Source != PricingSourceChannel || resolved.channelPricing == nil {
		return 1
	}
	return resolved.channelPricing.TimePricing.MultiplierAt(at)
}

// addUsageSurcharge combines an auxiliary per-request charge with the primary
// token/media breakdown while preserving the primary billing mode.
func addUsageSurcharge(base, surcharge *CostBreakdown) *CostBreakdown {
	if base == nil {
		base = &CostBreakdown{}
	}
	if surcharge == nil {
		return base
	}
	base.InputCost += surcharge.InputCost
	base.ImageInputCost += surcharge.ImageInputCost
	base.OutputCost += surcharge.OutputCost
	base.ImageOutputCost += surcharge.ImageOutputCost
	base.CacheCreationCost += surcharge.CacheCreationCost
	base.CacheReadCost += surcharge.CacheReadCost
	base.TotalCost += surcharge.TotalCost
	base.ActualCost += surcharge.ActualCost
	if base.BillingMode == "" {
		base.BillingMode = surcharge.BillingMode
	}
	return base
}

// ErrModelPricingUnavailable indicates that none of the configured pricing
// sources can price the requested model.
var ErrModelPricingUnavailable = errors.New("pricing not found")

const (
	deepseekFlashOffPeakInputPrice  = 1.5e-7
	deepseekFlashOffPeakOutputPrice = 6e-7
	deepseekFlashOffPeakCacheRead   = 3e-9
	deepseekProOffPeakInputPrice    = 6.6e-7
	deepseekProOffPeakOutputPrice   = 1.98e-6
	deepseekProOffPeakCacheRead     = 2.2e-8
)

func isDeepSeekModel(model string) bool {
	model = strings.ToLower(strings.TrimSpace(model))
	switch model {
	case "deepseek-chat", "deepseek-reasoner":
		return true
	default:
		return strings.HasPrefix(model, "deepseek-flash") || strings.HasPrefix(model, "deepseek-v4-flash") ||
			strings.HasPrefix(model, "deepseek-v4-pro")
	}
}

func deepseekPeakMultiplierAt(now time.Time) float64 {
	beijing := now.In(time.FixedZone("Asia/Shanghai", 8*3600))
	if beijing.Weekday() == time.Saturday || beijing.Weekday() == time.Sunday {
		return 1
	}
	h := now.UTC().Hour()
	if (h >= 1 && h < 4) || (h >= 6 && h < 10) {
		return 2
	}
	return 1
}

// BillingService 计费服务
type BillingService struct {
	cfg              *config.Config
	pricingService   *PricingService
	fallbackPrices   map[string]*ModelPricing // 硬编码回退价格
	fallbackWarnSeen sync.Map
}

// NewBillingService 创建计费服务实例
func NewBillingService(cfg *config.Config, pricingService *PricingService) *BillingService {
	s := &BillingService{
		cfg:            cfg,
		pricingService: pricingService,
		fallbackPrices: make(map[string]*ModelPricing),
	}

	// 初始化硬编码回退价格（当动态价格不可用时使用）
	s.initFallbackPricing()

	return s
}

// initFallbackPricing 初始化硬编码回退价格（当动态价格不可用时使用）
// 价格单位：USD per token（与LiteLLM格式一致）
func (s *BillingService) initFallbackPricing() {
	// Claude 4.5 Opus
	s.fallbackPrices["claude-opus-4.5"] = &ModelPricing{
		InputPricePerToken:         5e-6,    // $5 per MTok
		OutputPricePerToken:        25e-6,   // $25 per MTok
		CacheCreationPricePerToken: 6.25e-6, // $6.25 per MTok
		CacheReadPricePerToken:     0.5e-6,  // $0.50 per MTok
		SupportsCacheBreakdown:     false,
	}

	// Claude 4 Sonnet
	s.fallbackPrices["claude-sonnet-4"] = &ModelPricing{
		InputPricePerToken:         3e-6,    // $3 per MTok
		OutputPricePerToken:        15e-6,   // $15 per MTok
		CacheCreationPricePerToken: 3.75e-6, // $3.75 per MTok
		CacheReadPricePerToken:     0.3e-6,  // $0.30 per MTok
		SupportsCacheBreakdown:     false,
	}
	// Claude Sonnet 5.5. Keep the fallback aligned with the bundled pricing
	// catalog so a temporary catalog failure cannot silently undercharge it.
	s.fallbackPrices["claude-sonnet-5-5"] = &ModelPricing{
		InputPricePerToken:         2e-6,
		OutputPricePerToken:        1e-5,
		CacheCreationPricePerToken: 2.5e-6,
		CacheCreation5mPrice:       2.5e-6,
		CacheCreation1hPrice:       4e-6,
		CacheReadPricePerToken:     0.1e-6,
		SupportsCacheBreakdown:     true,
	}

	for _, model := range []string{"claude-fable-5-2", "claude-mythos-5-2"} {
		s.fallbackPrices[model] = &ModelPricing{InputPricePerToken: 8e-6, OutputPricePerToken: 40e-6, CacheCreationPricePerToken: 10e-6, CacheCreation5mPrice: 10e-6, CacheCreation1hPrice: 16e-6, CacheReadPricePerToken: 0.2e-6, SupportsCacheBreakdown: true}
	}
	// Claude 3.5 Sonnet
	s.fallbackPrices["claude-3-5-sonnet"] = &ModelPricing{
		InputPricePerToken:         3e-6,    // $3 per MTok
		OutputPricePerToken:        15e-6,   // $15 per MTok
		CacheCreationPricePerToken: 3.75e-6, // $3.75 per MTok
		CacheReadPricePerToken:     0.3e-6,  // $0.30 per MTok
		SupportsCacheBreakdown:     false,
	}

	// Claude Haiku 5.5: the >100k tier applies to the whole request.
	s.fallbackPrices["claude-haiku-5-5"] = &ModelPricing{
		InputPricePerToken: 0.1e-6, OutputPricePerToken: 0.5e-6,
		CacheCreationPricePerToken: 0.125e-6, CacheReadPricePerToken: 0.01e-6,
		CacheCreation5mPrice: 0.125e-6, CacheCreation1hPrice: 0.2e-6,
		SupportsCacheBreakdown: true, LongContextInputThreshold: 100000,
		LongContextInputMultiplier: 5, LongContextOutputMultiplier: 5,
	}
	// Claude 3.5 Haiku
	s.fallbackPrices["claude-3-5-haiku"] = &ModelPricing{
		InputPricePerToken:         1e-6,    // $1 per MTok
		OutputPricePerToken:        5e-6,    // $5 per MTok
		CacheCreationPricePerToken: 1.25e-6, // $1.25 per MTok
		CacheReadPricePerToken:     0.1e-6,  // $0.10 per MTok
		SupportsCacheBreakdown:     false,
	}

	// Claude 3 Opus
	s.fallbackPrices["claude-3-opus"] = &ModelPricing{
		InputPricePerToken:         15e-6,    // $15 per MTok
		OutputPricePerToken:        75e-6,    // $75 per MTok
		CacheCreationPricePerToken: 18.75e-6, // $18.75 per MTok
		CacheReadPricePerToken:     1.5e-6,   // $1.50 per MTok
		SupportsCacheBreakdown:     false,
	}

	// Claude 3 Haiku
	s.fallbackPrices["claude-3-haiku"] = &ModelPricing{
		InputPricePerToken:         0.25e-6, // $0.25 per MTok
		OutputPricePerToken:        1.25e-6, // $1.25 per MTok
		CacheCreationPricePerToken: 0.3e-6,  // $0.30 per MTok
		CacheReadPricePerToken:     0.03e-6, // $0.03 per MTok
		SupportsCacheBreakdown:     false,
	}

	// Claude 4.6 Opus (与4.5同价)
	s.fallbackPrices["claude-opus-4.6"] = s.fallbackPrices["claude-opus-4.5"]

	// Claude 4.7 Opus (暂与4.6同价，待官方定价更新)
	s.fallbackPrices["claude-opus-4.7"] = s.fallbackPrices["claude-opus-4.6"]
	// Claude 4.8 / Opus 5 官方同价。显式注册防止误回退到 Claude 3 Opus。
	s.fallbackPrices["claude-opus-4.8"] = s.fallbackPrices["claude-opus-4.7"]
	s.fallbackPrices["claude-opus-5"] = s.fallbackPrices["claude-opus-4.8"]

	s.fallbackPrices["claude-opus-5-5"] = &ModelPricing{InputPricePerToken: 4e-6, OutputPricePerToken: 20e-6, CacheReadPricePerToken: 0.2e-6, CacheCreationPricePerToken: 5e-6, CacheCreation5mPrice: 5e-6, CacheCreation1hPrice: 8e-6, SupportsCacheBreakdown: true, InputPricePerTokenPriority: 8e-6, OutputPricePerTokenPriority: 40e-6, CacheReadPricePerTokenPriority: 0.4e-6, CacheCreationPricePerTokenPriority: 10e-6}

	// Gemini 3.1 Pro
	s.fallbackPrices["gemini-3.1-pro"] = &ModelPricing{
		InputPricePerToken:         2e-6,   // $2 per MTok
		OutputPricePerToken:        12e-6,  // $12 per MTok
		CacheCreationPricePerToken: 2e-6,   // $2 per MTok
		CacheReadPricePerToken:     0.2e-6, // $0.20 per MTok
		SupportsCacheBreakdown:     false,
	}

	// Gemini 3.6 Flash. Register an explicit fallback so a temporary pricing
	// catalog failure never records token-bearing requests at zero cost.
	s.fallbackPrices["gemini-3.6-flash"] = &ModelPricing{
		InputPricePerToken:     1.5e-6,
		OutputPricePerToken:    7.5e-6,
		CacheReadPricePerToken: 0.15e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["gemini-3.7-flash"] = &ModelPricing{InputPricePerToken: 0.75e-6, OutputPricePerToken: 3.75e-6, CacheReadPricePerToken: 0.075e-6}
	s.fallbackPrices["gemini-3.8-flash"] = &ModelPricing{InputPricePerToken: 0.75e-6, OutputPricePerToken: 3.75e-6, CacheReadPricePerToken: 0.075e-6}

	// Gemini 4 Argon (Google AI pricing: $2 input / $10 output / $0.10 cached
	// input per MTok, promotional through 2026-11-30; official rates double to
	// $4/$20/$0.20 from 2026-12-01). One rate covers every prompt length.
	// Antigravity's -high/-low/-medium aliases are matched below so unavailable
	// remote pricing never records token-bearing requests at $0.
	s.fallbackPrices["gemini-4-argon"] = &ModelPricing{
		InputPricePerToken:     2e-6,
		OutputPricePerToken:    10e-6,
		CacheReadPricePerToken: 0.1e-6,
		SupportsCacheBreakdown: false,
	}

	// Gemini 4 Argon Cyber Permissive (Vertex AI pricing: $4 input / $20 output /
	// $0.20 cached input per MTok). The Gemini 4 Argon promotion does not apply.
	s.fallbackPrices["gemini-4-argon-cyber-permissive"] = &ModelPricing{
		InputPricePerTokenPriority:     7.2e-6,
		InputPricePerToken:             4e-6,
		OutputPricePerTokenPriority:    36e-6,
		OutputPricePerToken:            20e-6,
		CacheReadPricePerTokenPriority: 0.36e-6,
		CacheReadPricePerToken:         0.2e-6,
		SupportsCacheBreakdown:         false,
	}

	// OpenAI GPT-5.4（业务指定价格）
	s.fallbackPrices["gpt-5.4"] = &ModelPricing{
		InputPricePerToken:             2.5e-6,  // $2.5 per MTok
		InputPricePerTokenPriority:     5e-6,    // $5 per MTok
		OutputPricePerToken:            15e-6,   // $15 per MTok
		OutputPricePerTokenPriority:    30e-6,   // $30 per MTok
		CacheCreationPricePerToken:     2.5e-6,  // $2.5 per MTok
		CacheReadPricePerToken:         0.25e-6, // $0.25 per MTok
		CacheReadPricePerTokenPriority: 0.5e-6,  // $0.5 per MTok
		SupportsCacheBreakdown:         false,
		LongContextInputThreshold:      openAIGPT54LongContextInputThreshold,
		LongContextInputMultiplier:     openAIGPT54LongContextInputMultiplier,
		LongContextOutputMultiplier:    openAIGPT54LongContextOutputMultiplier,
	}
	// OpenAI GPT-5.5 官方价格。上游未提供 cache creation 价格，保持为 0。
	s.fallbackPrices["gpt-5.5"] = &ModelPricing{
		InputPricePerToken:             5e-6,
		InputPricePerTokenPriority:     10e-6,
		OutputPricePerToken:            30e-6,
		OutputPricePerTokenPriority:    60e-6,
		CacheReadPricePerToken:         0.5e-6,
		CacheReadPricePerTokenPriority: 1e-6,
		SupportsCacheBreakdown:         false,
		LongContextInputThreshold:      openAIGPT54LongContextInputThreshold,
		LongContextInputMultiplier:     openAIGPT54LongContextInputMultiplier,
		LongContextOutputMultiplier:    openAIGPT54LongContextOutputMultiplier,
	}
	// OpenAI GPT-5.5 Pro 官方价格。该模型没有独立 priority 或 cache creation 价格。
	s.fallbackPrices["gpt-5.5-pro"] = &ModelPricing{
		InputPricePerToken:          30e-6,
		OutputPricePerToken:         180e-6,
		CacheReadPricePerToken:      3e-6,
		SupportsCacheBreakdown:      false,
		LongContextInputThreshold:   openAIGPT54LongContextInputThreshold,
		LongContextInputMultiplier:  openAIGPT54LongContextInputMultiplier,
		LongContextOutputMultiplier: openAIGPT54LongContextOutputMultiplier,
	}

	s.fallbackPrices["gpt-6-sol"] = &ModelPricing{
		InputPricePerToken:                 2e-06,
		InputPricePerTokenPriority:         4e-06,
		OutputPricePerToken:                1e-05,
		OutputPricePerTokenPriority:        2e-05,
		CacheCreationPricePerToken:         2.5e-06,
		CacheCreationPricePerTokenPriority: 5e-06,
		CacheReadPricePerToken:             2e-07,
		CacheReadPricePerTokenPriority:     4e-07,
		LongContextInputThreshold:          272000,
		LongContextInputMultiplier:         2.0,
		LongContextOutputMultiplier:        1.5,
	}
	// OpenAI GPT-6.1 Sol official pricing (USD/token). Keep this separate from
	// GPT-6 Sol because model aliases are normalized to this exact key before
	// fallback lookup.
	s.fallbackPrices["gpt-6.1-terra"] = &ModelPricing{
		InputPricePerToken:                 1e-6,
		InputPricePerTokenPriority:         2e-6,
		OutputPricePerToken:                5e-6,
		OutputPricePerTokenPriority:        10e-6,
		CacheCreationPricePerToken:         1.25e-6,
		CacheCreationPricePerTokenPriority: 2.5e-6,
		CacheReadPricePerToken:             0.05e-6,
		CacheReadPricePerTokenPriority:     0.1e-6,
		LongContextInputThreshold:          272_000,
		LongContextInputMultiplier:         2,
		LongContextOutputMultiplier:        1.5,
	}
	s.fallbackPrices["gpt-6.1-sol"] = &ModelPricing{
		InputPricePerToken:                 2e-6,
		InputPricePerTokenPriority:         4e-6,
		OutputPricePerToken:                1e-5,
		OutputPricePerTokenPriority:        2e-5,
		CacheCreationPricePerToken:         2.5e-6,
		CacheCreationPricePerTokenPriority: 5e-6,
		CacheReadPricePerToken:             1e-7,
		CacheReadPricePerTokenPriority:     2e-7,
		LongContextInputThreshold:          272000,
		LongContextInputMultiplier:         2,
		LongContextOutputMultiplier:        1.5,
	}
	s.fallbackPrices["gpt-6.2-astra"] = &ModelPricing{
		InputPricePerToken:                 8e-6,
		InputPricePerTokenPriority:         16e-6,
		OutputPricePerToken:                4e-5,
		OutputPricePerTokenPriority:        8e-5,
		CacheCreationPricePerToken:         10e-6,
		CacheCreationPricePerTokenPriority: 20e-6,
		CacheReadPricePerToken:             4e-7,
		CacheReadPricePerTokenPriority:     8e-7,
		LongContextInputThreshold:          272000,
		LongContextInputMultiplier:         2,
		LongContextOutputMultiplier:        1.5,
	}
	// GPT-6.3 Astra uses the published GPT-6.2 Astra token rates.
	gpt63AstraPricing := *s.fallbackPrices["gpt-6.2-astra"]
	s.fallbackPrices["gpt-6.3-astra"] = &gpt63AstraPricing
	s.fallbackPrices["gpt-6.2-sol"] = &ModelPricing{
		InputPricePerToken:                 2e-6,
		InputPricePerTokenPriority:         4e-6,
		OutputPricePerToken:                1e-5,
		OutputPricePerTokenPriority:        2e-5,
		CacheCreationPricePerToken:         2.5e-6,
		CacheCreationPricePerTokenPriority: 5e-6,
		CacheReadPricePerToken:             1e-7,
		CacheReadPricePerTokenPriority:     2e-7,
		LongContextInputThreshold:          272000,
		LongContextInputMultiplier:         2,
		LongContextOutputMultiplier:        1.5,
	}
	s.fallbackPrices["gpt-6-luna"] = &ModelPricing{
		InputPricePerToken:                 1e-07,
		InputPricePerTokenPriority:         2e-07,
		OutputPricePerToken:                5e-07,
		OutputPricePerTokenPriority:        1e-06,
		CacheCreationPricePerToken:         1.25e-07,
		CacheCreationPricePerTokenPriority: 2.5e-07,
		CacheReadPricePerToken:             1e-08,
		CacheReadPricePerTokenPriority:     2e-08,
		LongContextInputThreshold:          272000,
		LongContextInputMultiplier:         2.0,
		LongContextOutputMultiplier:        1.5,
	}
	// OpenAI GPT-6 Astra official pricing (USD/token).
	s.fallbackPrices["gpt-6-astra"] = &ModelPricing{
		InputPricePerToken:                 10e-6,
		InputPricePerTokenPriority:         20e-6,
		OutputPricePerToken:                50e-6,
		OutputPricePerTokenPriority:        100e-6,
		CacheCreationPricePerToken:         12.5e-6,
		CacheCreationPricePerTokenPriority: 25e-6,
		CacheReadPricePerToken:             1e-6,
		CacheReadPricePerTokenPriority:     2e-6,
		LongContextInputThreshold:          openAIGPT54LongContextInputThreshold,
		LongContextInputMultiplier:         openAIGPT54LongContextInputMultiplier,
		LongContextOutputMultiplier:        openAIGPT54LongContextOutputMultiplier,
	}

	// OpenAI GPT-5.6 官方价格（USD/token）。缓存写入为输入价的 1.25 倍。
	s.fallbackPrices["gpt-5.6-sol"] = &ModelPricing{
		InputPricePerToken:                 5e-6,
		InputPricePerTokenPriority:         10e-6,
		OutputPricePerToken:                30e-6,
		OutputPricePerTokenPriority:        60e-6,
		CacheCreationPricePerToken:         6.25e-6,
		CacheCreationPricePerTokenPriority: 12.5e-6,
		CacheReadPricePerToken:             0.5e-6,
		CacheReadPricePerTokenPriority:     1e-6,
		LongContextInputThreshold:          openAIGPT54LongContextInputThreshold,
		LongContextInputMultiplier:         openAIGPT54LongContextInputMultiplier,
		LongContextOutputMultiplier:        openAIGPT54LongContextOutputMultiplier,
	}
	s.fallbackPrices["gpt-5.6-terra"] = &ModelPricing{
		InputPricePerToken:                 2e-6,
		InputPricePerTokenPriority:         4e-6,
		OutputPricePerToken:                12e-6,
		OutputPricePerTokenPriority:        24e-6,
		CacheCreationPricePerToken:         2.5e-6,
		CacheCreationPricePerTokenPriority: 5e-6,
		CacheReadPricePerToken:             0.2e-6,
		CacheReadPricePerTokenPriority:     0.4e-6,
		LongContextInputThreshold:          openAIGPT54LongContextInputThreshold,
		LongContextInputMultiplier:         openAIGPT54LongContextInputMultiplier,
		LongContextOutputMultiplier:        openAIGPT54LongContextOutputMultiplier,
	}
	s.fallbackPrices["gpt-5.6-luna"] = &ModelPricing{
		InputPricePerToken:                 1e-6,
		InputPricePerTokenPriority:         2e-6,
		OutputPricePerToken:                6e-6,
		OutputPricePerTokenPriority:        12e-6,
		CacheCreationPricePerToken:         1.25e-6,
		CacheCreationPricePerTokenPriority: 2.5e-6,
		CacheReadPricePerToken:             0.1e-6,
		CacheReadPricePerTokenPriority:     0.2e-6,
		LongContextInputThreshold:          openAIGPT54LongContextInputThreshold,
		LongContextInputMultiplier:         openAIGPT54LongContextInputMultiplier,
		LongContextOutputMultiplier:        openAIGPT54LongContextOutputMultiplier,
	}

	s.fallbackPrices["gpt-5.4-mini"] = &ModelPricing{
		InputPricePerToken:     7.5e-7,
		OutputPricePerToken:    4.5e-6,
		CacheReadPricePerToken: 7.5e-8,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["gpt-5.4-nano"] = &ModelPricing{
		InputPricePerToken:     2e-7,
		OutputPricePerToken:    1.25e-6,
		CacheReadPricePerToken: 2e-8,
		SupportsCacheBreakdown: false,
	}
	// OpenAI GPT-5.2（本地兜底）
	s.fallbackPrices["gpt-5.2"] = &ModelPricing{
		InputPricePerToken:             1.75e-6,
		InputPricePerTokenPriority:     3.5e-6,
		OutputPricePerToken:            14e-6,
		OutputPricePerTokenPriority:    28e-6,
		CacheCreationPricePerToken:     1.75e-6,
		CacheReadPricePerToken:         0.175e-6,
		CacheReadPricePerTokenPriority: 0.35e-6,
		SupportsCacheBreakdown:         false,
	}
	// Codex 族兜底统一按 GPT-5.3 Codex 价格计费
	s.fallbackPrices["gpt-5.3-codex"] = &ModelPricing{
		InputPricePerToken:             1.5e-6, // $1.5 per MTok
		InputPricePerTokenPriority:     3e-6,   // $3 per MTok
		OutputPricePerToken:            12e-6,  // $12 per MTok
		OutputPricePerTokenPriority:    24e-6,  // $24 per MTok
		CacheCreationPricePerToken:     1.5e-6, // $1.5 per MTok
		CacheReadPricePerToken:         0.15e-6,
		CacheReadPricePerTokenPriority: 0.3e-6,
		SupportsCacheBreakdown:         false,
	}

	// ============================================================
	// 国产 LLM 兜底定价（数据源：各家官方定价页/USD 口径）
	// 顺序：DeepSeek → 智谱 GLM → 月之暗面 Kimi → MiniMax → 豆包 Embedding
	// 覆盖逻辑见同文件 getFallbackPricing()
	// ============================================================

	// ---- DeepSeek V4 系列 ----
	// deepseek-chat / deepseek-reasoner 为 deepseek-v4-flash 的兼容别名。
	s.fallbackPrices["deepseek-v4-pro"] = &ModelPricing{
		InputPricePerToken:     deepseekProOffPeakInputPrice,
		OutputPricePerToken:    deepseekProOffPeakOutputPrice,
		CacheReadPricePerToken: deepseekProOffPeakCacheRead,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["deepseek-v4-flash"] = &ModelPricing{
		InputPricePerToken:     deepseekFlashOffPeakInputPrice,
		OutputPricePerToken:    deepseekFlashOffPeakOutputPrice,
		CacheReadPricePerToken: deepseekFlashOffPeakCacheRead,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["deepseek-v4-flash-vision-exp"] = &ModelPricing{
		InputPricePerToken:     deepseekFlashOffPeakInputPrice,
		OutputPricePerToken:    deepseekFlashOffPeakOutputPrice,
		CacheReadPricePerToken: deepseekFlashOffPeakCacheRead,
		SupportsCacheBreakdown: false,
	}

	// ---- 智谱 GLM（Z.AI）----
	for _, id := range []string{"jev-latest", "jev-1.16.0", "jev-1.14.0", "jev-1.13.0", "jev-preview"} {
		s.fallbackPrices[id] = &ModelPricing{InputPricePerToken: 0.042e-6}
	}
	for _, id := range []string{"clef", "clef-2"} {
		s.fallbackPrices[id] = &ModelPricing{InputPricePerToken: 0.24e-6}
	}
	s.fallbackPrices["glm-5.4"] = &ModelPricing{InputPricePerToken: 1.4e-6, OutputPricePerToken: 4.4e-6, CacheReadPricePerToken: 0.26e-6}
	s.fallbackPrices["glm-5.3-flashx"] = &ModelPricing{InputPricePerToken: 0.37e-6, OutputPricePerToken: 1.25e-6, CacheReadPricePerToken: 0.075e-6}
	s.fallbackPrices["glm-5.1"] = &ModelPricing{
		InputPricePerToken:     1.4e-6,
		OutputPricePerToken:    4.4e-6,
		CacheReadPricePerToken: 0.26e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["glm-5.2"] = &ModelPricing{
		InputPricePerToken:     1.4e-6,
		OutputPricePerToken:    4.4e-6,
		CacheReadPricePerToken: 0.26e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["glm-5"] = &ModelPricing{
		InputPricePerToken:     1e-6,
		OutputPricePerToken:    3.2e-6,
		CacheReadPricePerToken: 0.2e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["glm-5-turbo"] = &ModelPricing{
		InputPricePerToken:     1.2e-6,
		OutputPricePerToken:    4e-6,
		CacheReadPricePerToken: 0.24e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["glm-4.7"] = &ModelPricing{
		InputPricePerToken:     0.6e-6,
		OutputPricePerToken:    2.2e-6,
		CacheReadPricePerToken: 0.11e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["glm-4.7-flashx"] = &ModelPricing{
		InputPricePerToken:     0.07e-6,
		OutputPricePerToken:    0.4e-6,
		CacheReadPricePerToken: 0.01e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["glm-4.6"] = &ModelPricing{
		InputPricePerToken:     0.6e-6,
		OutputPricePerToken:    2.2e-6,
		CacheReadPricePerToken: 0.11e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["glm-4.5"] = &ModelPricing{
		InputPricePerToken:     0.6e-6,
		OutputPricePerToken:    2.2e-6,
		CacheReadPricePerToken: 0.11e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["glm-4.5-x"] = &ModelPricing{
		InputPricePerToken:     2.2e-6,
		OutputPricePerToken:    8.9e-6,
		CacheReadPricePerToken: 0.45e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["glm-4.5-air"] = &ModelPricing{
		InputPricePerToken:     0.2e-6,
		OutputPricePerToken:    1.1e-6,
		CacheReadPricePerToken: 0.03e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["glm-4.5-airx"] = &ModelPricing{
		InputPricePerToken:     1.1e-6,
		OutputPricePerToken:    4.5e-6,
		CacheReadPricePerToken: 0.22e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["glm-4-32b-0414-128k"] = &ModelPricing{
		InputPricePerToken:     0.1e-6,
		OutputPricePerToken:    0.1e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["glm-4.5-flash"] = &ModelPricing{
		InputPricePerToken:     0,
		OutputPricePerToken:    0,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["glm-4.7-flash"] = &ModelPricing{
		InputPricePerToken:     0,
		OutputPricePerToken:    0,
		SupportsCacheBreakdown: false,
	}

	// ---- 月之暗面 Kimi（K 系列）----
	s.fallbackPrices["k3.1-pro"] = &ModelPricing{
		InputPricePerToken: 2e-6, OutputPricePerToken: 10e-6, CacheReadPricePerToken: 0.2e-6,
		CacheCreationPricePerToken: 2e-6, CacheCreation5mPrice: 2e-6, CacheCreation1hPrice: 4e-6,
		SupportsCacheBreakdown: true,
	}
	s.fallbackPrices["k3.1-pro-highspeed"] = &ModelPricing{
		InputPricePerToken: 4e-6, OutputPricePerToken: 20e-6, CacheReadPricePerToken: 0.2e-6,
		CacheCreationPricePerToken: 4e-6, CacheCreation5mPrice: 4e-6, CacheCreation1hPrice: 8e-6,
		SupportsCacheBreakdown: true,
	}
	for _, name := range []string{"opus", "sonnet"} {
		price := *s.fallbackPrices["claude-"+name+"-5-5"]
		s.fallbackPrices["claude-"+name+"-5-6"] = &price
	}
	// Exact USD/token rates take precedence over K2 and GLM family fallbacks.
	for id, card := range map[string][3]float64{
		"glm-4.6v":                 {.30e-6, .90e-6, .05e-6},
		"glm-4.6v-flashx":          {.04e-6, .40e-6, .004e-6},
		"glm-4.6v-flash":           {},
		"glm-4.5v":                 {.60e-6, 1.80e-6, .11e-6},
		"kimi-k2.7-code":           {.95e-6, 4e-6, .19e-6},
		"kimi-k2.7-code-highspeed": {1.90e-6, 8e-6, .38e-6},
		"minimax-m4-highspeed":     {1.60e-6, 6.20e-6, .10e-6},
	} {
		s.fallbackPrices[id] = &ModelPricing{InputPricePerToken: card[0], OutputPricePerToken: card[1], CacheReadPricePerToken: card[2]}
	}
	s.fallbackPrices["kimi-k3"] = &ModelPricing{
		InputPricePerToken:         3e-6,
		OutputPricePerToken:        15e-6,
		CacheReadPricePerToken:     0.30e-6,
		CacheCreationPricePerToken: 3e-6, CacheCreation5mPrice: 3e-6, CacheCreation1hPrice: 6e-6,
		SupportsCacheBreakdown: true,
	}
	s.fallbackPrices["kimi-k2.6"] = &ModelPricing{
		InputPricePerToken:     0.95e-6,
		OutputPricePerToken:    4e-6,
		CacheReadPricePerToken: 0.16e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["kimi-for-coding"] = &ModelPricing{
		InputPricePerToken:     0.95e-6,
		OutputPricePerToken:    4e-6,
		CacheReadPricePerToken: 0.15e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["kimi-k2.5"] = &ModelPricing{
		InputPricePerToken:     0.60e-6,
		OutputPricePerToken:    3e-6,
		CacheReadPricePerToken: 0.098e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["kimi-k2-thinking"] = &ModelPricing{
		InputPricePerToken:     0.56e-6,
		OutputPricePerToken:    2.24e-6,
		CacheReadPricePerToken: 0.14e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["kimi-k2"] = &ModelPricing{
		InputPricePerToken:     0.56e-6,
		OutputPricePerToken:    2.24e-6,
		CacheReadPricePerToken: 0.14e-6,
		SupportsCacheBreakdown: false,
	}

	// ---- MiniMax M 系列 ----
	s.fallbackPrices["minimax-m4"] = &ModelPricing{
		InputPricePerToken:     0.80e-6,
		OutputPricePerToken:    3.10e-6,
		CacheReadPricePerToken: 0.05e-6,
	}
	s.fallbackPrices["minimax-m3"] = &ModelPricing{
		InputPricePerToken:     0.60e-6,
		OutputPricePerToken:    2.40e-6,
		CacheReadPricePerToken: 0.12e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["minimax-m2.7"] = &ModelPricing{
		InputPricePerToken:     0.30e-6,
		OutputPricePerToken:    1.20e-6,
		CacheReadPricePerToken: 0.06e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["minimax-m2.7-highspeed"] = &ModelPricing{
		InputPricePerToken:     0.60e-6,
		OutputPricePerToken:    2.40e-6,
		CacheReadPricePerToken: 0.06e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["minimax-m2.5"] = &ModelPricing{
		InputPricePerToken:     0.30e-6,
		OutputPricePerToken:    1.20e-6,
		CacheReadPricePerToken: 0.03e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["minimax-m2.1"] = &ModelPricing{
		InputPricePerToken:     0.30e-6,
		OutputPricePerToken:    1.20e-6,
		CacheReadPricePerToken: 0.03e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["minimax-m2"] = &ModelPricing{
		InputPricePerToken:     0.30e-6,
		OutputPricePerToken:    1.20e-6,
		CacheReadPricePerToken: 0.03e-6,
		SupportsCacheBreakdown: false,
	}

	// ---- 火山方舟 豆包 Embedding（多模态向量化）----
	s.fallbackPrices["doubao-embedding-vision"] = &ModelPricing{
		InputPricePerToken:      0.098e-6,
		ImageInputPricePerToken: 0.252e-6,
		OutputPricePerToken:     0,
		SupportsCacheBreakdown:  false,
	}

	s.fallbackPrices["grok-4.5"] = &ModelPricing{
		InputPricePerToken: 2e-6, OutputPricePerToken: 6e-6, CacheReadPricePerToken: 0.3e-6,
		LongContextInputThreshold: 200000, LongContextThresholdInclusive: true,
		LongContextInputMultiplier: 2, LongContextOutputMultiplier: 2,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["grok-4.6"] = &ModelPricing{
		InputPricePerToken: 2e-6, OutputPricePerToken: 6e-6, CacheReadPricePerToken: 0.5e-6,
		LongContextInputThreshold: 200000, LongContextThresholdInclusive: true,
		LongContextInputMultiplier: 2, LongContextOutputMultiplier: 2,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["grok-4.7"] = &ModelPricing{
		InputPricePerToken: 2e-6, OutputPricePerToken: 6e-6, CacheReadPricePerToken: 0.5e-6,
		LongContextInputThreshold: 200000, LongContextThresholdInclusive: true,
		LongContextInputMultiplier: 2, LongContextOutputMultiplier: 2,
		SupportsCacheBreakdown: false,
	}
	// Fast has its own card; it must not fall through to the standard 4.7 price.
	s.fallbackPrices["grok-4.7-fast"] = &ModelPricing{
		InputPricePerToken: 4e-6, OutputPricePerToken: 12e-6, CacheReadPricePerToken: 1e-6,
		LongContextInputThreshold: 200000, LongContextThresholdInclusive: true,
		LongContextInputMultiplier: 1.5, LongContextOutputMultiplier: 1.5,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["grok-4.3"] = &ModelPricing{
		InputPricePerToken: 1.25e-6, OutputPricePerToken: 2.5e-6, CacheReadPricePerToken: 0.2e-6,
		LongContextInputThreshold: 200000, LongContextThresholdInclusive: true,
		LongContextInputMultiplier: 2, LongContextOutputMultiplier: 2,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["grok-build-0.1"] = &ModelPricing{
		InputPricePerToken: 1e-6, OutputPricePerToken: 2e-6, CacheReadPricePerToken: 0.2e-6,
		LongContextInputThreshold: 200000, LongContextThresholdInclusive: true,
		LongContextInputMultiplier: 2, LongContextOutputMultiplier: 2,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["grok-3-mini"] = &ModelPricing{
		InputPricePerToken: 0.30e-6, OutputPricePerToken: 0.50e-6, CacheReadPricePerToken: 0.075e-6,
		SupportsCacheBreakdown: false,
	}
	s.fallbackPrices["grok-3-mini-fast"] = &ModelPricing{
		InputPricePerToken: 0.60e-6, OutputPricePerToken: 4.00e-6, CacheReadPricePerToken: 0.15e-6,
		SupportsCacheBreakdown: false,
	}
}

// getFallbackPricing 根据模型系列获取回退价格
func (s *BillingService) getFallbackPricing(model string) *ModelPricing {
	if isGeminiNanoBanana3Model(model) {
		return &ModelPricing{InputPricePerToken: 1.5e-6, OutputPricePerToken: 7.5e-6, ImageOutputPricePerToken: 30e-6}
	}
	if requiresCodexDirectImages(strings.ToLower(model)) {
		return &ModelPricing{InputPricePerToken: 5e-6, CacheReadPricePerToken: 1.25e-6, ImageInputPricePerToken: 8e-6, ImageCacheReadPricePerToken: 2e-6, ImageCacheReadPriceExplicit: true, ImageOutputPricePerToken: 30e-6}
	}
	if base := gemini4BaseModel(model); base != "" {
		return applyGemini4OfficialPricing(base, &ModelPricing{}, time.Now())
	}
	if p := qwen3VectorFallback(model); p != nil {
		return p
	}
	modelLower := normalizeAntigravityClaudeTierAlias(strings.ToLower(model))
	if id := claude56PriceID(modelLower); id != "" {
		return s.fallbackPrices[id]
	}
	switch id := lastOpenAIModelSegment(strings.TrimSpace(modelLower)); id {
	case "glm-4.6v", "glm-4.6v-flashx", "glm-4.6v-flash", "glm-4.5v", "kimi-k2.7-code", "kimi-k2.7-code-highspeed", "minimax-m4-highspeed":
		return s.fallbackPrices[id]
	case "kimi-for-coding-highspeed":
		return s.fallbackPrices["kimi-k2.7-code-highspeed"]
	}

	if claude.IsFable52(modelLower) {
		return s.fallbackPrices["claude-fable-5-2"]
	}
	if claude.IsMythos52(modelLower) {
		return s.fallbackPrices["claude-mythos-5-2"]
	}
	if strings.Contains(modelLower, "gemini-4-argon-cyber") {
		return s.fallbackPrices["gemini-4-argon-cyber-permissive"]
	}
	if strings.Contains(modelLower, "gemini-4-argon") {
		return s.fallbackPrices["gemini-4-argon"]
	}
	if claude.IsHaiku55(modelLower) {
		return s.fallbackPrices["claude-haiku-5-5"]
	}

	// 按模型系列匹配
	if strings.Contains(modelLower, "opus") {
		if strings.Contains(modelLower, "opus-5-5") || strings.Contains(modelLower, "opus-5.5") {
			return s.fallbackPrices["claude-opus-5-5"]
		}
		if strings.Contains(modelLower, "opus-5") || strings.Contains(modelLower, "opus5") {
			return s.fallbackPrices["claude-opus-5"]
		}
		if strings.Contains(modelLower, "4.8") || strings.Contains(modelLower, "4-8") {
			return s.fallbackPrices["claude-opus-4.8"]
		}
		if strings.Contains(modelLower, "4.7") || strings.Contains(modelLower, "4-7") {
			return s.fallbackPrices["claude-opus-4.7"]
		}
		if strings.Contains(modelLower, "4.6") || strings.Contains(modelLower, "4-6") {
			return s.fallbackPrices["claude-opus-4.6"]
		}
		if strings.Contains(modelLower, "4.5") || strings.Contains(modelLower, "4-5") {
			return s.fallbackPrices["claude-opus-4.5"]
		}
		return s.fallbackPrices["claude-3-opus"]
	}
	if strings.Contains(modelLower, "sonnet") {
		if strings.Contains(modelLower, "5.5") || strings.Contains(modelLower, "5-5") {
			return s.fallbackPrices["claude-sonnet-5-5"]
		}
		if strings.Contains(modelLower, "4") && !strings.Contains(modelLower, "3") {
			return s.fallbackPrices["claude-sonnet-4"]
		}
		return s.fallbackPrices["claude-3-5-sonnet"]
	}
	if strings.Contains(modelLower, "haiku") {
		if strings.Contains(modelLower, "3-5") || strings.Contains(modelLower, "3.5") {
			return s.fallbackPrices["claude-3-5-haiku"]
		}
		return s.fallbackPrices["claude-3-haiku"]
	}
	// Claude 未知型号统一回退到 Sonnet，避免计费中断。
	if strings.Contains(modelLower, "claude") {
		return s.fallbackPrices["claude-sonnet-4"]
	}
	if strings.Contains(modelLower, "gemini-3.1-pro") || strings.Contains(modelLower, "gemini-3-1-pro") {
		return s.fallbackPrices["gemini-3.1-pro"]
	}
	if strings.Contains(modelLower, "gemini-3.6-flash") || strings.Contains(modelLower, "gemini-3-6-flash") {
		return s.fallbackPrices["gemini-3.6-flash"]
	}
	if strings.Contains(modelLower, "gemini-3.7-flash") || strings.Contains(modelLower, "gemini-3-7-flash") {
		return s.fallbackPrices["gemini-3.7-flash"]
	}
	if strings.Contains(modelLower, "gemini-3.8-flash") || strings.Contains(modelLower, "gemini-3-8-flash") {
		return s.fallbackPrices["gemini-3.8-flash"]
	}

	// DeepSeek V4 系列：显式 vision 分支必须先于 flash 前缀分支。
	if strings.HasPrefix(modelLower, "deepseek-v4-flash-vision-exp") {
		return s.fallbackPrices["deepseek-v4-flash-vision-exp"]
	}
	if strings.HasPrefix(modelLower, "deepseek-v4-flash") {
		return s.fallbackPrices["deepseek-v4-flash"]
	}
	if strings.HasPrefix(modelLower, "deepseek-v4-pro") {
		return s.fallbackPrices["deepseek-v4-pro"]
	}
	if modelLower == "deepseek-chat" || modelLower == "deepseek-reasoner" {
		return s.fallbackPrices["deepseek-v4-flash"]
	}
	// Do not silently price unknown DeepSeek model IDs as V4 Flash. Keep only
	// the documented compatibility aliases above and explicit V4 families;
	// new/unknown IDs must come from the remote catalog or fail closed.

	// 国产 LLM 兜底匹配：长 key 优先，未知 alias 不回退以避免误计价。
	if strings.HasPrefix(modelLower, "jev-") {
		return s.fallbackPrices["jev-latest"]
	}
	if name, _, _ := strings.Cut(modelLower, ":"); name == "clef" || name == "clef-2" {
		return s.fallbackPrices[name]
	}
	if strings.Contains(modelLower, "glm-5.4") {
		return s.fallbackPrices["glm-5.4"]
	}
	if strings.Contains(modelLower, "glm-5.3-flashx") || strings.Contains(modelLower, "glm-5.3flashx") {
		return s.fallbackPrices["glm-5.3-flashx"]
	}
	if strings.Contains(modelLower, "glm-5.2") {
		return s.fallbackPrices["glm-5.2"]
	}
	if strings.Contains(modelLower, "glm-5.1") {
		return s.fallbackPrices["glm-5.1"]
	}
	if strings.Contains(modelLower, "glm-5-turbo") || strings.Contains(modelLower, "glm-5turbo") {
		return s.fallbackPrices["glm-5-turbo"]
	}
	if strings.Contains(modelLower, "glm-5") {
		return s.fallbackPrices["glm-5"]
	}
	if strings.Contains(modelLower, "glm-4.7-flashx") {
		return s.fallbackPrices["glm-4.7-flashx"]
	}
	if strings.Contains(modelLower, "glm-4.7-flash") {
		return s.fallbackPrices["glm-4.7-flash"]
	}
	if strings.Contains(modelLower, "glm-4.7") {
		return s.fallbackPrices["glm-4.7"]
	}
	if strings.Contains(modelLower, "glm-4.6") {
		return s.fallbackPrices["glm-4.6"]
	}
	if strings.Contains(modelLower, "glm-4.5-flash") {
		return s.fallbackPrices["glm-4.5-flash"]
	}
	if strings.Contains(modelLower, "glm-4.5-x") || strings.Contains(modelLower, "glm-4.5x") {
		return s.fallbackPrices["glm-4.5-x"]
	}
	if strings.Contains(modelLower, "glm-4.5-airx") || strings.Contains(modelLower, "glm-4.5airx") {
		return s.fallbackPrices["glm-4.5-airx"]
	}
	if strings.Contains(modelLower, "glm-4.5-air") || strings.Contains(modelLower, "glm-4.5air") {
		return s.fallbackPrices["glm-4.5-air"]
	}
	if strings.Contains(modelLower, "glm-4.5") {
		return s.fallbackPrices["glm-4.5"]
	}
	if strings.Contains(modelLower, "glm-4-32b") {
		return s.fallbackPrices["glm-4-32b-0414-128k"]
	}

	if strings.Contains(modelLower, "kimi-for-coding") {
		return s.fallbackPrices["kimi-for-coding"]
	}
	if id := kimiK31FallbackID(modelLower); id != "" {
		return s.fallbackPrices[id]
	}
	// kimi-k3[1m] is client-side context syntax, not a Kimi API model ID.
	if modelLower == "kimi-k3" || strings.HasSuffix(modelLower, "/kimi-k3") ||
		modelLower == "k3" || modelLower == "k3-256k" ||
		strings.HasSuffix(modelLower, "/k3") || strings.HasSuffix(modelLower, "/k3-256k") {
		return s.fallbackPrices["kimi-k3"]
	}
	if strings.Contains(modelLower, "kimi-k2.6") || strings.Contains(modelLower, "kimi-k2-6") {
		return s.fallbackPrices["kimi-k2.6"]
	}
	if strings.Contains(modelLower, "kimi-k2.5") || strings.Contains(modelLower, "kimi-k2-5") {
		return s.fallbackPrices["kimi-k2.5"]
	}
	if strings.Contains(modelLower, "kimi-k2-thinking") || strings.Contains(modelLower, "kimi-k2-thinking-") {
		return s.fallbackPrices["kimi-k2-thinking"]
	}
	if strings.Contains(modelLower, "kimi-k2") || strings.Contains(modelLower, "kimi/k2") {
		return s.fallbackPrices["kimi-k2"]
	}

	if lastOpenAIModelSegment(modelLower) == "minimax-m4" {
		return s.fallbackPrices["minimax-m4"]
	}
	if strings.Contains(modelLower, "minimax-m3") {
		return s.fallbackPrices["minimax-m3"]
	}
	if strings.Contains(modelLower, "minimax-m2.7-highspeed") || strings.Contains(modelLower, "minimax-m2-7-highspeed") {
		return s.fallbackPrices["minimax-m2.7-highspeed"]
	}
	if strings.Contains(modelLower, "minimax-m2.7") || strings.Contains(modelLower, "minimax-m2-7") {
		return s.fallbackPrices["minimax-m2.7"]
	}
	if strings.Contains(modelLower, "minimax-m2.5") || strings.Contains(modelLower, "minimax-m2-5") {
		return s.fallbackPrices["minimax-m2.5"]
	}
	if strings.Contains(modelLower, "minimax-m2.1") || strings.Contains(modelLower, "minimax-m2-1") {
		return s.fallbackPrices["minimax-m2.1"]
	}
	if strings.Contains(modelLower, "minimax-m2") || strings.Contains(modelLower, "minimax-m-2") {
		return s.fallbackPrices["minimax-m2"]
	}

	if strings.Contains(modelLower, "doubao-embedding-vision") {
		return s.fallbackPrices["doubao-embedding-vision"]
	}

	// OpenAI 仅匹配已知 GPT-5/Codex 族，避免未知 OpenAI 型号误计价。
	if normalized := normalizeKnownOpenAICodexModel(modelLower); normalized != "" {
		switch normalized {
		case "gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.1-terra", "gpt-6-sol", "gpt-6.1-sol", "gpt-6-luna":
			return s.fallbackPrices[normalized]
		case "gpt-6-astra":
			return s.fallbackPrices["gpt-6-astra"]
		case "gpt-5.6-sol":
			return s.fallbackPrices["gpt-5.6-sol"]
		case "gpt-5.6-terra":
			return s.fallbackPrices["gpt-5.6-terra"]
		case "gpt-5.6-luna":
			return s.fallbackPrices["gpt-5.6-luna"]
		case "gpt-5.5-pro":
			return s.fallbackPrices["gpt-5.5-pro"]
		case "gpt-5.5":
			return s.fallbackPrices["gpt-5.5"]
		case "gpt-5.4-mini":
			return s.fallbackPrices["gpt-5.4-mini"]
		case "gpt-5.4-nano":
			return s.fallbackPrices["gpt-5.4-nano"]
		case "gpt-5.4":
			return s.fallbackPrices["gpt-5.4"]
		case "gpt-5.2":
			return s.fallbackPrices["gpt-5.2"]
		case "gpt-5.3-codex", "gpt-5.3-codex-spark":
			return s.fallbackPrices["gpt-5.3-codex"]
		}
	}

	// Provider-qualified Fast aliases must use the same card as native IDs.
	switch strings.ToLower(xai.StripGrokProviderPrefix(modelLower)) {
	case "grok-4.7-fast", "grok-4.7-build-fast":
		return s.fallbackPrices["grok-4.7-fast"]
	}
	switch modelLower {
	case "grok", "grok-latest", "grok-4.5", "grok-4.5-latest":
		return s.fallbackPrices["grok-4.5"]
	case "grok-4.7", "grok-4.7-latest":
		return s.fallbackPrices["grok-4.7"]
	case "grok-4.7-fast", "grok-4.7-build-fast":
		return s.fallbackPrices["grok-4.7-fast"]
	case "grok-4.6", "grok-4.6-latest":
		return s.fallbackPrices["grok-4.6"]
	case "grok-4.3",
		"grok-4.20-0309-reasoning",
		"grok-4.20-0309-non-reasoning",
		"grok-4.20-multi-agent-0309",
		"grok-4.20-reasoning",
		"grok-4.20-non-reasoning":
		return s.fallbackPrices["grok-4.3"]
	case "grok-build", "grok-build-latest", "grok-build-0.1", "grok-composer", "grok-composer-2.5-fast", "composer-2.5":
		return s.fallbackPrices["grok-build-0.1"]
	case "grok-3-mini":
		return s.fallbackPrices["grok-3-mini"]
	case "grok-3-mini-fast":
		return s.fallbackPrices["grok-3-mini-fast"]
	}
	if pricing := s.grokUnknownTextFamilyFallback(modelLower); pricing != nil {
		return pricing
	}

	return nil
}

func (s *BillingService) grokUnknownTextFamilyFallback(model string) *ModelPricing {
	if s == nil || !isGrokUnknownTextFamilyModel(model) {
		return nil
	}
	return s.fallbackPrices["grok-4.5"]
}

func isGrokUnknownTextFamilyModel(model string) bool {
	native := strings.ToLower(strings.TrimSpace(xai.StripGrokProviderPrefix(model)))
	switch {
	case native == "grok", native == "grok-latest":
		return true
	case strings.HasPrefix(native, "grok-build"), strings.HasPrefix(native, "grok-composer"), strings.HasPrefix(native, "composer-"):
		return true
	case len(native) > 5 && strings.HasPrefix(native, "grok-"):
		rest := native[len("grok-"):]
		return rest[0] >= '0' && rest[0] <= '9'
	default:
		return false
	}
}

// GetModelPricing 获取模型价格配置
func (s *BillingService) GetModelPricing(model string) (*ModelPricing, error) {
	return s.getModelPricing(model, false)
}

func (s *BillingService) getModelPricing(model string, ollamaExact bool) (*ModelPricing, error) {
	// 标准化模型名称（转小写）
	model = strings.ToLower(model)

	// 1. 优先从动态价格服务获取
	if s.pricingService != nil {
		var litellmPricing *LiteLLMModelPricing
		if ollamaExact {
			s.pricingService.mu.RLock()
			litellmPricing = s.pricingService.pricingData["ollama_cloud/"+model]
			if litellmPricing == nil {
				candidate := s.pricingService.pricingData[model]
				if candidate != nil && (isOllamaCloudCatalogPrice(model, candidate) || strings.EqualFold(candidate.LiteLLMProvider, "ollama")) {
					litellmPricing = candidate
				}
			}
			s.pricingService.mu.RUnlock()
		} else {
			litellmPricing = s.pricingService.GetModelPricing(model)
		}
		if litellmPricing != nil && litellmPricing.TokenPricingAbsent {
			litellmPricing = nil
		}
		if litellmPricing != nil {
			// 启用 5m/1h 分类计费的条件：
			// 1. 存在 1h 价格
			// 2. 1h 价格 > 5m 价格（防止 LiteLLM 数据错误导致少收费）
			price5m := litellmPricing.CacheCreationInputTokenCost
			price1h := litellmPricing.CacheCreationInputTokenCostAbove1hr
			enableBreakdown := price1h > 0 && price1h > price5m
			pricing := &ModelPricing{
				CacheStoragePricePerTokenHour:      litellmPricing.CacheStorageCostPerTokenPerHour,
				InputPricePerToken:                 litellmPricing.InputCostPerToken,
				InputPricePerTokenPriority:         litellmPricing.InputCostPerTokenPriority,
				OutputPricePerToken:                litellmPricing.OutputCostPerToken,
				OutputPricePerTokenPriority:        litellmPricing.OutputCostPerTokenPriority,
				CacheCreationPricePerToken:         litellmPricing.CacheCreationInputTokenCost,
				CacheCreationPricePerTokenPriority: litellmPricing.CacheCreationInputTokenCostPriority,
				CacheReadPricePerToken:             litellmPricing.CacheReadInputTokenCost,
				CacheReadPricePerTokenPriority:     litellmPricing.CacheReadInputTokenCostPriority,
				CacheCreation5mPrice:               price5m,
				CacheCreation1hPrice:               price1h,
				SupportsCacheBreakdown:             enableBreakdown,
				LongContextInputThreshold:          litellmPricing.LongContextInputTokenThreshold,
				LongContextInputMultiplier:         litellmPricing.LongContextInputCostMultiplier,
				LongContextOutputMultiplier:        litellmPricing.LongContextOutputCostMultiplier,
				ImageInputPricePerToken:            litellmPricing.InputCostPerImageToken,
				ImageCacheReadPricePerToken:        litellmPricing.CacheReadInputImageTokenCost,
				ImageCacheReadPriceExplicit:        litellmPricing.ImageCacheReadPriceExplicit,
				ImageOutputPricePerToken:           litellmPricing.OutputCostPerImageToken,
				vertexPriceOverrides:               litellmPricing.vertexPriceOverrides,
				PricingOverride:                    litellmPricing.PricingOverride,
				PricingOverrideInput:               litellmPricing.PricingOverrideInput,
				PricingOverrideOutput:              litellmPricing.PricingOverrideOutput,
				PricingOverrideCacheRead:           litellmPricing.PricingOverrideCacheRead,
			}
			if !ollamaExact {
				pricing = s.applyModelSpecificPricingPolicy(model, pricing)
			}
			return pricing, nil
		}
	}

	// 2. 使用硬编码回退价格
	var fallback *ModelPricing
	if ollamaExact {
		if price, ok := ollamaCloudFallbackPrices[model]; ok {
			fallback = &ModelPricing{
				InputPricePerToken:     price[0] * 1e-6,
				OutputPricePerToken:    price[1] * 1e-6,
				CacheReadPricePerToken: price[2] * 1e-6,
			}
		}
	} else {
		fallback = s.getFallbackPricing(model)
	}
	if fallback != nil {
		if _, seen := s.fallbackWarnSeen.LoadOrStore(model, struct{}{}); !seen {
			log.Printf("[Billing] Using fallback pricing for model: %s", model)
		}
		if !ollamaExact {
			fallback = s.applyModelSpecificPricingPolicy(model, fallback)
		}
		return fallback, nil
	}

	return nil, fmt.Errorf("%w for model: %s", ErrModelPricingUnavailable, model)
}

// GetModelPricingWithChannel 获取模型定价，渠道配置的价格覆盖默认值
// 渠道存在时，仅覆盖显式配置的图片输入/输出价格；未配置时保留基础价格。
func (s *BillingService) GetModelPricingWithChannel(model string, channelPricing *ChannelModelPricing) (*ModelPricing, error) {
	pricing, err := s.GetModelPricing(model)
	if err != nil {
		return nil, err
	}
	if channelPricing == nil {
		return pricing, nil
	}
	cloned := *pricing
	pricing = &cloned
	if channelPricing.InputPrice != nil {
		pricing.InputPricePerToken = *channelPricing.InputPrice
		pricing.InputPricePerTokenPriority = *channelPricing.InputPrice
	}
	if channelPricing.OutputPrice != nil {
		pricing.OutputPricePerToken = *channelPricing.OutputPrice
		pricing.OutputPricePerTokenPriority = *channelPricing.OutputPrice
	}
	if channelPricing.CacheWritePrice != nil {
		pricing.CacheCreationPricePerToken = *channelPricing.CacheWritePrice
		pricing.CacheCreationPricePerTokenPriority = *channelPricing.CacheWritePrice
		pricing.CacheCreationPriceExplicit = true
		pricing.CacheCreation5mPrice = *channelPricing.CacheWritePrice
		pricing.CacheCreation1hPrice = *channelPricing.CacheWritePrice
	}
	if channelPricing.CacheReadPrice != nil {
		pricing.CacheReadPricePerToken = *channelPricing.CacheReadPrice
		pricing.CacheReadPricePerTokenPriority = *channelPricing.CacheReadPrice
		// The channel exposes one cached-input rate. Its explicit override
		// applies to image cache tokens too, including a deliberately free 0.
		pricing.ImageCacheReadPricePerToken = *channelPricing.CacheReadPrice
		pricing.ImageCacheReadPriceExplicit = true
	}
	if channelPricing.ImageInputPrice != nil {
		pricing.ImageInputPricePerToken = *channelPricing.ImageInputPrice
	}
	if channelPricing.ImageOutputPrice != nil {
		pricing.ImageOutputPricePerToken = *channelPricing.ImageOutputPrice
		pricing.ImageOutputPriceExplicit = true
	}
	if channelPricing.MaxReasoningEffortMultiplier != nil {
		pricing.MaxReasoningEffortMultiplier = channelPricing.MaxReasoningEffortMultiplier
	}
	return pricing, nil
}

// --- 统一计费入口 ---

// CostInput 统一计费输入
type CostInput struct {
	VertexPriceMultiplier     float64
	Ctx                       context.Context
	Model                     string
	GroupID                   *int64 // 用于渠道定价查找
	Group                     *Group
	Tokens                    UsageTokens
	RequestCount              int
	UsageUnits                float64
	SizeTier                  string
	RateMultiplier            float64
	PricingAt                 time.Time
	GeminiLaunchOfferEligible *bool                 // nil preserves callers without provider identity
	ServiceTier               string                // "priority","flex","" 等
	ReasoningEffort           string                // 最终转发的推理等级；max 可触发模型/渠道倍率
	Resolver                  *ModelPricingResolver // 定价解析器
	Resolved                  *ResolvedPricing      // 可选：预解析的定价结果（避免重复 Resolve 调用）
	LongContextBillingEnabled *bool
}

// CalculateCostUnified 统一计费入口，支持三种计费模式。
// 使用 ModelPricingResolver 解析定价，然后根据 BillingMode 分发计算。
func (s *BillingService) CalculateCostUnified(input CostInput) (*CostBreakdown, error) {
	if err := validateBillingUsageTokens(input.Tokens); err != nil {
		return nil, err
	}
	if input.Resolver == nil {
		// 无 Resolver，回退到旧路径
		applyLongContextBilling := true
		if input.LongContextBillingEnabled != nil {
			applyLongContextBilling = *input.LongContextBillingEnabled
		}
		breakdown, err := s.calculateCostInternalWithPolicy(
			input.Model,
			input.Tokens,
			input.RateMultiplier,
			input.ServiceTier,
			nil,
			applyLongContextBilling,
			geminiBillingTime{at: input.PricingAt, eligible: input.GeminiLaunchOfferEligible},
		)
		if err == nil {
			applyCostBreakdownMultiplier(breakdown, maxReasoningEffortBillingMultiplier(input.Model, input.ReasoningEffort, nil))
		}
		return breakdown, err
	}

	// 优先使用预解析结果，避免重复 Resolve 调用
	resolved := input.Resolved
	if resolved == nil {
		resolved = input.Resolver.Resolve(input.Ctx, PricingInput{
			Model:   input.Model,
			GroupID: input.GroupID,
			Group:   input.Group,
		})
	}

	// 保存时强制 > 0；若仍有负数泄漏（缓存/迁移残留），按 0 处理避免按 1x 误扣。
	if input.RateMultiplier < 0 {
		input.RateMultiplier = 0
	}

	var breakdown *CostBreakdown
	var err error
	switch resolved.Mode {
	case BillingModePerRequest, BillingModeImage, BillingModeVideo:
		breakdown, err = s.calculatePerRequestCost(resolved, input)
	default: // BillingModeToken
		breakdown, err = s.calculateTokenCost(resolved, input)
	}
	if err == nil && breakdown != nil {
		pricingAt := input.PricingAt
		if pricingAt.IsZero() {
			pricingAt = time.Now()
		}
		applyCostBreakdownMultiplier(breakdown, resolvedChannelTimeMultiplier(resolved, pricingAt))
	}
	if err == nil && breakdown != nil {
		breakdown.BillingMode = string(resolved.Mode)
		if breakdown.BillingMode == "" {
			breakdown.BillingMode = string(BillingModeToken)
		}
	}
	return breakdown, err
}

// calculateTokenCost 按 token 区间计费
func (s *BillingService) calculateTokenCost(resolved *ResolvedPricing, input CostInput) (*CostBreakdown, error) {
	totalContext, validContext := usagetokens.Add(input.Tokens.InputTokens, input.Tokens.CacheCreationTokens, input.Tokens.CacheReadTokens)
	if !validContext {
		return nil, fmt.Errorf("invalid usage: input context token count overflow")
	}

	pricing := input.Resolver.GetIntervalPricing(resolved, totalContext)
	if pricing == nil {
		return nil, fmt.Errorf("no pricing available for model: %s: %w", input.Model, ErrModelPricingUnavailable)
	}

	useDefaultCatalogPricing := !resolved.ollamaExact && resolved.Source != PricingSourceGroup && resolved.Source != PricingSourceChannel
	if !resolved.ollamaExact {
		pricing = s.applyModelSpecificPricingPolicyEx(input.Model, pricing, useDefaultCatalogPricing)
	}
	if useDefaultCatalogPricing {
		pricingAt := input.PricingAt
		if input.GeminiLaunchOfferEligible != nil && !*input.GeminiLaunchOfferEligible {
			pricingAt = gemini36LaunchOfferEnd
		}
		pricing = applyGemini36OfficialPricing(input.Model, pricing, pricingAt)
		pricing = applyGemini4OfficialPricing(input.Model, pricing, input.PricingAt)
	}
	if useDefaultCatalogPricing && isDeepSeekModel(input.Model) {
		at := input.PricingAt
		if at.IsZero() {
			at = timezone.Now()
		}
		pricing = applyDeepSeekOfficialPeakPricing(input.Model, pricing, at)
	}

	if useDefaultCatalogPricing {
		pricing = applyVertexDefaultTokenPricing(pricing, input.VertexPriceMultiplier)
	}

	// 长上下文定价仅在无区间定价时应用（区间定价已包含上下文分层）
	applyLongCtx := len(resolved.Intervals) == 0 && resolved.longContextPricingEnabled
	if input.LongContextBillingEnabled != nil {
		applyLongCtx = applyLongCtx && *input.LongContextBillingEnabled
	}

	if useDefaultCatalogPricing {
		input.ServiceTier = claude56CatalogTier(input.Model, input.ServiceTier)
	}
	breakdown := s.computeTokenBreakdown(pricing, input.Tokens, input.RateMultiplier, input.ServiceTier, applyLongCtx)
	if resolved.channelPricing != nil {
		switch normalizeBillingServiceTier(input.ServiceTier) {
		case "priority", "fast", OpenAIFastTierUltrafast:
			if resolved.channelPricing.FastMultiplier != nil {
				applyCostBreakdownMultiplier(breakdown, *resolved.channelPricing.FastMultiplier)
			}
		case "flex":
			if resolved.channelPricing.FlexMultiplier != nil {
				applyCostBreakdownMultiplier(breakdown, *resolved.channelPricing.FlexMultiplier/0.5)
			}
		}
	}
	applyCostBreakdownMultiplier(breakdown, maxReasoningEffortBillingMultiplier(input.Model, input.ReasoningEffort, pricing))
	return breakdown, nil
}

// computeTokenBreakdown 是 token 计费的核心逻辑，由 calculateTokenCost 和 calculateCostInternal 共用。
// applyLongCtx 控制是否检查长上下文定价（区间定价已自含上下文分层，不需要额外应用）。
func (s *BillingService) computeTokenBreakdown(
	pricing *ModelPricing, tokens UsageTokens,
	rateMultiplier float64, serviceTier string,
	applyLongCtx bool,
) *CostBreakdown {
	// 保存时强制 > 0；若仍有负数泄漏，按 0 处理避免按 1x 误扣。
	if rateMultiplier < 0 {
		rateMultiplier = 0
	}

	inputPrice := pricing.InputPricePerToken
	imageInputPrice := pricing.ImageInputPricePerToken
	if imageInputPrice <= 0 {
		imageInputPrice = inputPrice
	}
	outputPrice := pricing.OutputPricePerToken
	cacheReadPrice := pricing.CacheReadPricePerToken
	imageCacheReadPrice := pricing.ImageCacheReadPricePerToken
	cacheCreationPrice := pricing.CacheCreationPricePerToken
	cacheCreationMultiplier := 1.0
	tierMultiplier := 1.0

	if usePriorityServiceTierPricing(serviceTier, pricing) {
		if pricing.InputPricePerTokenPriority > 0 {
			inputPrice = pricing.InputPricePerTokenPriority
			if pricing.ImageInputPricePerToken <= 0 {
				imageInputPrice = inputPrice
			}
		}
		if pricing.OutputPricePerTokenPriority > 0 {
			outputPrice = pricing.OutputPricePerTokenPriority
		}
		if pricing.CacheReadPricePerTokenPriority > 0 {
			cacheReadPrice = pricing.CacheReadPricePerTokenPriority
		}
		if pricing.CacheCreationPricePerTokenPriority > 0 {
			cacheCreationPrice = pricing.CacheCreationPricePerTokenPriority
			if pricing.ScaleCacheBreakdownWithTier && pricing.CacheCreationPricePerToken > 0 {
				cacheCreationMultiplier = cacheCreationPrice / pricing.CacheCreationPricePerToken
			}
		}
	} else {
		tierMultiplier = serviceTierCostMultiplier(serviceTier)
	}

	longContextPricingEligible := applyLongCtx && s.shouldApplySessionLongContextPricing(tokens, pricing)
	var baselineCost *CostBreakdown
	if longContextPricingEligible {
		baselineCost = s.computeTokenBreakdown(pricing, tokens, rateMultiplier, serviceTier, false)
		inputPrice *= pricing.LongContextInputMultiplier
		imageInputPrice *= pricing.LongContextInputMultiplier
		outputPrice *= pricing.LongContextOutputMultiplier
		// 缓存读取本质上是输入侧的复用，应与 input 一同应用长上下文倍率；
		// 否则 cache hit 越多，少计的费用越多（见 #2293）。
		cacheReadPrice *= pricing.LongContextInputMultiplier
		imageCacheReadPrice *= pricing.LongContextInputMultiplier
		// 缓存创建（cache_write）也是输入侧操作，三档价格（标准 / 5m / 1h）
		// 都通过 computeCacheCreationCost 直接读取 pricing.*，不会经过这里
		// 的倍率修改，因此显式向下传一个倍率，避免长上下文场景下被漏乘。
		cacheCreationMultiplier *= pricing.LongContextInputMultiplier
	}

	bd := &CostBreakdown{}
	if tokens.ImageInputTokens > 0 {
		imageInputTokens := tokens.ImageInputTokens
		textInputTokens := tokens.InputTokens - imageInputTokens
		if textInputTokens < 0 {
			textInputTokens = 0
			imageInputTokens = tokens.InputTokens
		}
		bd.InputCost = float64(textInputTokens) * inputPrice
		bd.ImageInputCost = float64(imageInputTokens) * imageInputPrice
	} else {
		bd.InputCost = float64(tokens.InputTokens) * inputPrice
	}

	// 分离图片输出 token 与文本输出 token
	textOutputTokens := tokens.OutputTokens - tokens.ImageOutputTokens
	if textOutputTokens < 0 {
		textOutputTokens = 0
	}
	bd.OutputCost = float64(textOutputTokens) * outputPrice

	// 图片输出 token 费用（独立费率）
	if tokens.ImageOutputTokens > 0 {
		imgPrice := pricing.ImageOutputPricePerToken
		if imgPrice == 0 && !pricing.ImageOutputPriceExplicit {
			imgPrice = outputPrice
		}
		bd.ImageOutputCost = float64(tokens.ImageOutputTokens) * imgPrice
	}

	// 缓存创建费用
	bd.CacheCreationCost = s.computeCacheCreationCost(pricing, tokens, cacheCreationPrice, cacheCreationMultiplier)

	bd.CacheReadCost = float64(tokens.CacheReadTokens) * cacheReadPrice
	if n := min(max(tokens.ImageCacheReadTokens, 0), max(tokens.CacheReadTokens, 0)); n > 0 && (pricing.ImageCacheReadPricePerToken > 0 || pricing.ImageCacheReadPriceExplicit) {
		bd.CacheReadCost = float64(tokens.CacheReadTokens-n)*cacheReadPrice + float64(n)*imageCacheReadPrice
	}

	if tierMultiplier != 1.0 {
		bd.InputCost *= tierMultiplier
		bd.ImageInputCost *= tierMultiplier
		bd.OutputCost *= tierMultiplier
		bd.ImageOutputCost *= tierMultiplier
		bd.CacheCreationCost *= tierMultiplier
		bd.CacheReadCost *= tierMultiplier
	}

	bd.TotalCost = bd.InputCost + bd.ImageInputCost + bd.OutputCost + bd.ImageOutputCost +
		bd.CacheCreationCost + bd.CacheReadCost
	bd.ActualCost = bd.TotalCost * rateMultiplier
	bd.LongContextBillingApplied = baselineCost != nil && bd.ActualCost > baselineCost.ActualCost

	return bd
}

// computeCacheCreationCost 计算缓存创建费用（支持 5m/1h 分类或标准计费）。
// multiplier 用于长上下文等场景下的整体价格缩放（普通调用传 1.0 即可）。
func (s *BillingService) computeCacheCreationCost(pricing *ModelPricing, tokens UsageTokens, price, multiplier float64) float64 {
	if pricing.SupportsCacheBreakdown && (pricing.CacheCreation5mPrice > 0 || pricing.CacheCreation1hPrice > 0) {
		cache5m, cache1h := normalizeCacheCreationBreakdown(tokens)
		if cache5m == 0 && cache1h == 0 && tokens.CacheCreationTokens > 0 {
			// API 未返回 ephemeral 明细，回退到全部按 5m 单价计费
			return float64(tokens.CacheCreationTokens) * pricing.CacheCreation5mPrice * multiplier
		}
		return float64(cache5m)*pricing.CacheCreation5mPrice*multiplier + float64(cache1h)*pricing.CacheCreation1hPrice*multiplier
	}
	return float64(tokens.CacheCreationTokens) * price * multiplier
}

func normalizeCacheCreationBreakdown(tokens UsageTokens) (int, int) {
	a, b, total := tokens.CacheCreation5mTokens, tokens.CacheCreation1hTokens, tokens.CacheCreationTokens
	if a < 0 {
		a = 0
	}
	if b < 0 {
		b = 0
	}
	if total <= 0 {
		// Some existing usage adapters expose the 5m/1h breakdown without
		// populating the aggregate. Preserve those billable details; a positive
		// aggregate is required before contradiction scaling is meaningful.
		return a, b
	}
	if a <= total && b <= total-a {
		return total - b, b
	}
	// Convert before summing so contradictory near-MaxInt details cannot wrap
	// the integer denominator and distort the proportional allocation.
	weightTotal := float64(a) + float64(b)
	if weightTotal <= 0 {
		return 0, 0
	}
	a = int(math.Round(float64(total) * float64(a) / weightTotal))
	if a < 0 {
		a = 0
	}
	if a > total {
		a = total
	}
	return a, total - a
}

// calculatePerRequestCost 按次/图片计费
func (s *BillingService) calculatePerRequestCost(resolved *ResolvedPricing, input CostInput) (*CostBreakdown, error) {
	units := input.UsageUnits
	if units <= 0 {
		count := input.RequestCount
		if count <= 0 {
			count = 1
		}
		units = float64(count)
	}

	var unitPrice float64
	matched := false

	if input.SizeTier != "" {
		unitPrice, matched = input.Resolver.getRequestTierPrice(resolved, input.SizeTier)
	}

	if !matched {
		totalContext, validContext := usagetokens.Add(input.Tokens.InputTokens, input.Tokens.CacheCreationTokens, input.Tokens.CacheReadTokens)
		if !validContext {
			return nil, fmt.Errorf("invalid usage: input context token count overflow")
		}
		unitPrice, matched = input.Resolver.getRequestTierPriceByContext(resolved, totalContext)
	}

	// 回退到默认按次价格
	if !matched {
		unitPrice = resolved.DefaultPerRequestPrice
	}

	if resolved.Source != PricingSourceGroup && resolved.Source != PricingSourceChannel {
		unitPrice *= s.vertexDefaultImagePriceMultiplier(input.Model, input.VertexPriceMultiplier)
	}
	totalCost := unitPrice * units
	actualCost := totalCost * input.RateMultiplier

	return &CostBreakdown{
		TotalCost:  totalCost,
		ActualCost: actualCost,
	}, nil
}

// CalculateCost 计算使用费用
func (s *BillingService) CalculateCost(model string, tokens UsageTokens, rateMultiplier float64) (*CostBreakdown, error) {
	return s.calculateCostInternal(model, tokens, rateMultiplier, "", nil)
}

func (s *BillingService) CalculateCostWithServiceTier(model string, tokens UsageTokens, rateMultiplier float64, serviceTier string) (*CostBreakdown, error) {
	return s.calculateCostInternal(model, tokens, rateMultiplier, serviceTier, nil)
}

func (s *BillingService) calculateCostWithServiceTierPolicy(
	model string,
	tokens UsageTokens,
	rateMultiplier float64,
	serviceTier string,
	longContextBillingEnabled bool,
) (*CostBreakdown, error) {
	return s.calculateCostInternalWithPolicy(model, tokens, rateMultiplier, serviceTier, nil, longContextBillingEnabled)
}

func (s *BillingService) calculateCostInternal(model string, tokens UsageTokens, rateMultiplier float64, serviceTier string, channelPricing *ChannelModelPricing) (*CostBreakdown, error) {
	return s.calculateCostInternalWithPolicy(model, tokens, rateMultiplier, serviceTier, channelPricing, true)
}

func (s *BillingService) calculateCostInternalWithPolicy(
	model string,
	tokens UsageTokens,
	rateMultiplier float64,
	serviceTier string,
	channelPricing *ChannelModelPricing,
	longContextBillingEnabled bool,
	geminiTime ...geminiBillingTime,
) (*CostBreakdown, error) {
	if err := validateBillingUsageTokens(tokens); err != nil {
		return nil, err
	}
	var pricing *ModelPricing
	var err error
	if channelPricing != nil {
		pricing, err = s.GetModelPricingWithChannel(model, channelPricing)
	} else {
		pricing, err = s.GetModelPricing(model)
	}
	if err != nil {
		return nil, err
	}
	if channelPricing == nil && isDeepSeekModel(model) {
		pricing = applyDeepSeekOfficialPeakPricing(model, pricing, timezone.Now())
	}
	if channelPricing == nil {
		at := time.Now()
		eligible := (*bool)(nil)
		if len(geminiTime) > 0 {
			at = geminiTime[0].at
			eligible = geminiTime[0].eligible
		}
		pricing = applyGemini36OfficialPricing(model, pricing, gemini36PricingAt(at, eligible))
		pricing = applyGemini4OfficialPricing(model, pricing, at)
	}
	if channelPricing == nil {
		serviceTier = claude56CatalogTier(model, serviceTier)
	}
	return s.computeTokenBreakdown(pricing, tokens, rateMultiplier, serviceTier, longContextBillingEnabled), nil
}

// Default Opus 5.6 fast pricing uses the absolute priority card exactly once.
func claude56CatalogTier(model, tier string) string {
	if normalizeBillingServiceTier(tier) == "fast" && claude56PriceID(model) == "claude-opus-5-6" {
		return "priority"
	}
	return tier
}

func applyDeepSeekOfficialPeakPricing(model string, pricing *ModelPricing, at time.Time) *ModelPricing {
	if pricing == nil || !isDeepSeekModel(model) {
		return pricing
	}
	cloned := *pricing
	multiplier := deepseekPeakMultiplierAt(at)
	var inputPrice, outputPrice, cacheReadPrice float64
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "deepseek-v4-pro") {
		inputPrice = deepseekProOffPeakInputPrice
		outputPrice = deepseekProOffPeakOutputPrice
		cacheReadPrice = deepseekProOffPeakCacheRead
	} else {
		inputPrice = deepseekFlashOffPeakInputPrice
		outputPrice = deepseekFlashOffPeakOutputPrice
		cacheReadPrice = deepseekFlashOffPeakCacheRead
	}
	if !cloned.PricingOverrideInput {
		cloned.InputPricePerToken = inputPrice * multiplier
	}
	if !cloned.PricingOverrideOutput {
		cloned.OutputPricePerToken = outputPrice * multiplier
	}
	if !cloned.PricingOverrideCacheRead {
		cloned.CacheReadPricePerToken = cacheReadPrice * multiplier
	}
	return &cloned
}

func (s *BillingService) applyModelSpecificPricingPolicy(model string, pricing *ModelPricing) *ModelPricing {
	return s.applyModelSpecificPricingPolicyEx(model, pricing, true)
}

func (s *BillingService) applyModelSpecificPricingPolicyEx(model string, pricing *ModelPricing, forceDeepSeekRates bool) *ModelPricing {
	if pricing == nil {
		return nil
	}
	if forceDeepSeekRates && gemini4BaseModel(model) != "" {
		return applyGemini4OfficialPricing(model, pricing, time.Now())
	}
	if claude.IsAdaptiveThinkingModel(model) || claude56PriceID(model) != "" {
		cloned := *pricing
		cloned.ScaleCacheBreakdownWithTier = true
		return &cloned
	}
	nativeModel := strings.ToLower(strings.TrimSpace(xai.StripGrokProviderPrefix(model)))
	if (nativeModel == "grok-4.7" || nativeModel == "grok-4.7-latest") && forceDeepSeekRates && !pricing.PricingOverride {
		cloned := *pricing
		cloned.LongContextInputThreshold = 200000
		cloned.LongContextThresholdInclusive = true
		cloned.LongContextInputMultiplier = 2
		cloned.LongContextOutputMultiplier = 2
		return &cloned
	}
	if (nativeModel == "grok-4.7-fast" || nativeModel == "grok-4.7-build-fast") && forceDeepSeekRates && !pricing.PricingOverride {
		cloned := *pricing
		cloned.LongContextInputThreshold = 200000
		cloned.LongContextThresholdInclusive = true
		cloned.LongContextInputMultiplier = 1.5
		cloned.LongContextOutputMultiplier = 1.5
		return &cloned
	}
	if forceDeepSeekRates && isDeepSeekModel(model) {
		return applyDeepSeekOfficialPeakPricing(model, pricing, time.Unix(0, 0))
	}
	normalized := normalizeKnownOpenAICodexModel(model)
	isGPT56 := isOpenAIGPT56Model(normalized) || openai.IsGPT61TerraModelSpelling(normalized)
	usesLegacyLongContextPricing := usesOpenAILegacyLongContextPricing(normalized)
	if !isGPT56 && !usesLegacyLongContextPricing {
		return pricing
	}
	needsLongContextPolicy := (isGPT56 || usesLegacyLongContextPricing) &&
		(pricing.LongContextInputThreshold <= 0 || pricing.LongContextInputMultiplier <= 0 || pricing.LongContextOutputMultiplier <= 0)
	needsCacheCreationPolicy := isGPT56 && !pricing.CacheCreationPriceExplicit && (pricing.CacheCreationPricePerToken <= 0 ||
		(pricing.InputPricePerTokenPriority > 0 && pricing.CacheCreationPricePerTokenPriority <= 0))
	if !needsLongContextPolicy && !needsCacheCreationPolicy {
		return pricing
	}
	cloned := *pricing
	if isGPT56 && !cloned.CacheCreationPriceExplicit {
		if cloned.CacheCreationPricePerToken <= 0 {
			cloned.CacheCreationPricePerToken = cloned.InputPricePerToken * 1.25
		}
		if cloned.CacheCreationPricePerTokenPriority <= 0 {
			cloned.CacheCreationPricePerTokenPriority = cloned.InputPricePerTokenPriority * 1.25
		}
	}
	if isGPT56 || usesLegacyLongContextPricing {
		if cloned.LongContextInputThreshold <= 0 {
			cloned.LongContextInputThreshold = openAIGPT54LongContextInputThreshold
		}
		if cloned.LongContextInputMultiplier <= 0 {
			cloned.LongContextInputMultiplier = openAIGPT54LongContextInputMultiplier
		}
		if cloned.LongContextOutputMultiplier <= 0 {
			cloned.LongContextOutputMultiplier = openAIGPT54LongContextOutputMultiplier
		}
	}
	return &cloned
}

func (s *BillingService) shouldApplySessionLongContextPricing(tokens UsageTokens, pricing *ModelPricing) bool {
	if pricing == nil || pricing.LongContextInputThreshold <= 0 {
		return false
	}
	if pricing.LongContextInputMultiplier <= 1 && pricing.LongContextOutputMultiplier <= 1 {
		return false
	}
	totalInputTokens := tokens.InputTokens + tokens.CacheCreationTokens + tokens.CacheReadTokens
	if pricing.LongContextThresholdInclusive {
		return totalInputTokens >= pricing.LongContextInputThreshold
	}
	return totalInputTokens > pricing.LongContextInputThreshold
}

func isOpenAIGPT54Model(model string) bool {
	// 仅当模型字符串实际属于已知 GPT-5/Codex 族时才做归一判定，避免
	// normalizeCodexModel 的默认兜底把非 OpenAI 模型（claude-*、gemini-*、gpt-4o）
	// 误识别为 gpt-5.4。
	normalized := normalizeKnownOpenAICodexModel(model)
	return usesOpenAILegacyLongContextPricing(normalized)
}

func usesOpenAILegacyLongContextPricing(normalized string) bool {
	return normalized == "gpt-5.4" || normalized == "gpt-5.5" || normalized == "gpt-5.5-pro"
}

// CalculateCostWithConfig 使用配置中的默认倍率计算费用
func (s *BillingService) CalculateCostWithConfig(model string, tokens UsageTokens) (*CostBreakdown, error) {
	multiplier := s.cfg.Default.RateMultiplier
	if multiplier <= 0 {
		multiplier = 1.0
	}
	return s.CalculateCost(model, tokens, multiplier)
}

// CalculateCostWithLongContext 计算费用，支持长上下文双倍计费
// threshold: 阈值（如 200000），超过此值的部分按 extraMultiplier 倍计费
// extraMultiplier: 超出部分的倍率（如 2.0 表示双倍）
//
// 示例：缓存 210k + 输入 10k = 220k，阈值 200k，倍率 2.0
// 拆分为：范围内 (200k, 0) + 范围外 (10k, 10k)
// 范围内正常计费，范围外 × 2 计费
func (s *BillingService) CalculateCostWithLongContext(model string, tokens UsageTokens, rateMultiplier float64, threshold int, extraMultiplier float64) (*CostBreakdown, error) {
	if err := validateBillingUsageTokens(tokens); err != nil {
		return nil, err
	}
	// 未启用长上下文计费，直接走正常计费
	if threshold <= 0 || extraMultiplier <= 1 {
		return s.CalculateCost(model, tokens, rateMultiplier)
	}

	// 计算总输入 token（缓存读取 + 新输入）
	total := tokens.CacheReadTokens + tokens.InputTokens
	if total <= threshold {
		return s.CalculateCost(model, tokens, rateMultiplier)
	}

	// 拆分成范围内和范围外
	var inRangeCacheTokens, inRangeInputTokens int
	var outRangeCacheTokens, outRangeInputTokens int

	if tokens.CacheReadTokens >= threshold {
		// 缓存已超过阈值：范围内只有缓存，范围外是超出的缓存+全部输入
		inRangeCacheTokens = threshold
		inRangeInputTokens = 0
		outRangeCacheTokens = tokens.CacheReadTokens - threshold
		outRangeInputTokens = tokens.InputTokens
	} else {
		// 缓存未超过阈值：范围内是全部缓存+部分输入，范围外是剩余输入
		inRangeCacheTokens = tokens.CacheReadTokens
		inRangeInputTokens = threshold - tokens.CacheReadTokens
		outRangeCacheTokens = 0
		outRangeInputTokens = tokens.InputTokens - inRangeInputTokens
	}

	// ImageInputTokens is a subset of InputTokens. Long-context splitting only
	// knows token counts, not the exact position of image items, so distribute
	// image tokens proportionally while preserving the total image-token count.
	imageInputTokens := tokens.ImageInputTokens
	if imageInputTokens < 0 {
		imageInputTokens = 0
	}
	if imageInputTokens > tokens.InputTokens {
		imageInputTokens = tokens.InputTokens
	}
	inRangeImageInputTokens := 0
	if tokens.InputTokens > 0 && imageInputTokens > 0 {
		inRangeImageInputTokens = imageInputTokens * inRangeInputTokens / tokens.InputTokens
		if inRangeImageInputTokens > imageInputTokens {
			inRangeImageInputTokens = imageInputTokens
		}
	}
	outRangeImageInputTokens := imageInputTokens - inRangeImageInputTokens
	// Cached image tokens are a subset of cached input. Preserve that subset
	// across the same split; assigning it all to the first range misprices the
	// cached images beyond the threshold. Use an exact, overflow-safe ratio.
	imageCacheTokens := min(max(tokens.ImageCacheReadTokens, 0), max(tokens.CacheReadTokens, 0))
	inRangeImageCacheTokens := 0
	if imageCacheTokens > 0 {
		hi, lo := bits.Mul64(uint64(imageCacheTokens), uint64(inRangeCacheTokens))
		count, _ := bits.Div64(hi, lo, uint64(tokens.CacheReadTokens))
		inRangeImageCacheTokens = int(count)
	}

	// 范围内部分：正常计费
	inRangeTokens := UsageTokens{
		InputTokens:           inRangeInputTokens,
		ImageInputTokens:      inRangeImageInputTokens,
		OutputTokens:          tokens.OutputTokens, // 输出只算一次
		CacheCreationTokens:   tokens.CacheCreationTokens,
		CacheReadTokens:       inRangeCacheTokens,
		CacheCreation5mTokens: tokens.CacheCreation5mTokens,
		CacheCreation1hTokens: tokens.CacheCreation1hTokens,
		ImageOutputTokens:     tokens.ImageOutputTokens,
		ImageCacheReadTokens:  inRangeImageCacheTokens,
	}
	inRangeCost, err := s.CalculateCost(model, inRangeTokens, rateMultiplier)
	if err != nil {
		return nil, err
	}

	// 范围外部分：× extraMultiplier 计费
	outRangeTokens := UsageTokens{
		InputTokens:          outRangeInputTokens,
		ImageInputTokens:     outRangeImageInputTokens,
		CacheReadTokens:      outRangeCacheTokens,
		ImageCacheReadTokens: imageCacheTokens - inRangeImageCacheTokens,
	}
	outRangeCost, err := s.CalculateCost(model, outRangeTokens, rateMultiplier*extraMultiplier)
	if err != nil {
		return inRangeCost, fmt.Errorf("out-range cost: %w", err)
	}

	// 合并成本
	return &CostBreakdown{
		InputCost:                 inRangeCost.InputCost + outRangeCost.InputCost,
		ImageInputCost:            inRangeCost.ImageInputCost + outRangeCost.ImageInputCost,
		OutputCost:                inRangeCost.OutputCost,
		ImageOutputCost:           inRangeCost.ImageOutputCost,
		CacheCreationCost:         inRangeCost.CacheCreationCost,
		CacheReadCost:             inRangeCost.CacheReadCost + outRangeCost.CacheReadCost,
		TotalCost:                 inRangeCost.TotalCost + outRangeCost.TotalCost,
		ActualCost:                inRangeCost.ActualCost + outRangeCost.ActualCost,
		LongContextBillingApplied: outRangeCost.ActualCost > 0,
	}, nil
}

// ListSupportedModels 列出所有支持的模型（现在总是返回true，因为有模糊匹配）
func (s *BillingService) ListSupportedModels() []string {
	models := make([]string, 0)
	// 返回回退价格支持的模型系列
	for model := range s.fallbackPrices {
		models = append(models, model)
	}
	return models
}

// IsModelSupported 检查模型是否支持（现在总是返回true，因为有模糊匹配回退）
func (s *BillingService) IsModelSupported(model string) bool {
	// 所有Claude模型都有回退价格支持
	modelLower := strings.ToLower(model)
	return strings.Contains(modelLower, "claude") ||
		strings.Contains(modelLower, "opus") ||
		strings.Contains(modelLower, "sonnet") ||
		strings.Contains(modelLower, "haiku")
}

// GetEstimatedCost 估算费用（用于前端展示）
func (s *BillingService) GetEstimatedCost(model string, estimatedInputTokens, estimatedOutputTokens int) (float64, error) {
	tokens := UsageTokens{
		InputTokens:  estimatedInputTokens,
		OutputTokens: estimatedOutputTokens,
	}

	breakdown, err := s.CalculateCostWithConfig(model, tokens)
	if err != nil {
		return 0, err
	}

	return breakdown.ActualCost, nil
}

// GetPricingServiceStatus 获取价格服务状态
func (s *BillingService) GetPricingServiceStatus() map[string]any {
	if s.pricingService != nil {
		return s.pricingService.GetStatus()
	}
	return map[string]any{
		"model_count":  len(s.fallbackPrices),
		"last_updated": "using fallback",
		"local_hash":   "N/A",
	}
}

// ForceUpdatePricing 强制更新价格数据
func (s *BillingService) ForceUpdatePricing() error {
	if s.pricingService != nil {
		return s.pricingService.ForceUpdate()
	}
	return fmt.Errorf("pricing service not initialized")
}

// ImagePriceConfig 图片计费配置
type ImagePriceConfig struct {
	Price1K *float64 // 1K 尺寸价格（nil 表示使用默认值）
	Price2K *float64 // 2K 尺寸价格（nil 表示使用默认值）
	Price4K *float64 // 4K 尺寸价格（nil 表示使用默认值）
	Price8K *float64 // 8K 尺寸价格（nil 表示使用默认值）
}

type VideoPriceConfig struct {
	Price480P   *float64 // 480p 每秒价格（nil 表示使用默认值）
	Price720P   *float64 // 720p 每秒价格（nil 表示使用默认值）
	Price1080P  *float64 // 1080p 每秒价格（nil 表示使用默认值）
	ModelPrices map[string]map[string]float64
}

const (
	defaultImageGenerationPrice = 0.134

	defaultGrokImagineImagePrice1K        = 0.02
	defaultGrokImagineImagePrice2K        = 0.02
	defaultGrokImagineImageQualityPrice1K = 0.05
	defaultGrokImagineImageQualityPrice2K = 0.07
	defaultGrokImagineImage20Price1K      = 0.06
	defaultGrokImagineImage20Price2K      = 0.08

	defaultGrokImagineVideoPrice480P    = 0.05
	defaultGrokImagineVideoPrice720P    = 0.07
	defaultGrokImagineVideo15Price480P  = 0.08
	defaultGrokImagineVideo15Price720P  = 0.14
	defaultGrokImagineVideo15Price1080P = 0.25
)

// CalculateImageCost 计算图片生成费用
// model: 请求的模型名称（用于获取 LiteLLM 默认价格）
// imageSize: 图片尺寸 "1K", "2K", "4K"
// imageCount: 生成的图片数量
// groupConfig: 分组配置的价格（可能为 nil，表示使用默认值）
// rateMultiplier: 费率倍数
func (s *BillingService) CalculateImageCost(model string, imageSize string, imageCount int, groupConfig *ImagePriceConfig, rateMultiplier float64) *CostBreakdown {
	if imageCount <= 0 {
		return &CostBreakdown{}
	}
	imageSize = NormalizeImageBillingTierOrDefault(imageSize)

	// 获取单价
	unitPrice := s.getImageUnitPrice(model, imageSize, groupConfig)

	// 计算总费用
	totalCost := unitPrice * float64(imageCount)

	// 应用倍率（保存时强制 > 0；负数按 0 处理避免按 1x 误扣）
	if rateMultiplier < 0 {
		rateMultiplier = 0
	}
	actualCost := totalCost * rateMultiplier

	return &CostBreakdown{
		TotalCost:   totalCost,
		ActualCost:  actualCost,
		BillingMode: string(BillingModeImage),
	}
}

func (s *BillingService) CalculateVideoCost(model string, resolution string, videoCount int, durationSeconds int, groupConfig *VideoPriceConfig, rateMultiplier float64) *CostBreakdown {
	if videoCount <= 0 {
		return &CostBreakdown{}
	}
	resolution = NormalizeVideoBillingResolutionOrDefault(resolution)
	durationSeconds = NormalizeVideoBillingDurationSecondsOrDefault(durationSeconds)

	unitPrice := s.getVideoUnitPrice(model, resolution, groupConfig)
	totalCost := unitPrice * float64(durationSeconds) * float64(videoCount)

	if rateMultiplier < 0 {
		rateMultiplier = 0
	}
	actualCost := totalCost * rateMultiplier

	return &CostBreakdown{
		TotalCost:   totalCost,
		ActualCost:  actualCost,
		BillingMode: string(BillingModeVideo),
	}
}

const defaultWebSearchPricePerCall = 0.01

// CalculateWebSearchCost calculates the standalone alpha/search per-call cost.
// A nil override uses the built-in price, while zero explicitly makes it free.
func (s *BillingService) CalculateWebSearchCost(callCount int, groupPrice *float64, rateMultiplier float64) *CostBreakdown {
	if callCount <= 0 {
		return &CostBreakdown{}
	}
	unitPrice := defaultWebSearchPricePerCall
	if groupPrice != nil && *groupPrice >= 0 {
		unitPrice = *groupPrice
	}
	if rateMultiplier < 0 {
		rateMultiplier = 0
	}
	totalCost := unitPrice * float64(callCount)
	return &CostBreakdown{
		TotalCost:   totalCost,
		ActualCost:  totalCost * rateMultiplier,
		BillingMode: string(BillingModePerRequest),
	}
}

// CalculateSearchCost bills native Grok search tool calls per 1,000 calls.
func (s *BillingService) CalculateSearchCost(callCount int, groupPricePer1k *float64, rateMultiplier float64) *CostBreakdown {
	if callCount <= 0 {
		return &CostBreakdown{}
	}
	price := 5.0
	if groupPricePer1k != nil {
		if *groupPricePer1k < 0 {
			return &CostBreakdown{}
		}
		price = *groupPricePer1k
	}
	if rateMultiplier < 0 {
		rateMultiplier = 0
	}
	total := price * float64(callCount) / 1000
	return &CostBreakdown{TotalCost: total, ActualCost: total * rateMultiplier, BillingMode: string(BillingModePerRequest)}
}

type audioPriceConfig struct {
	RealtimePerMin *float64
	TTSPerMChars   *float64
	STTPerHour     *float64
}

func audioPriceConfigFromAPIKey(apiKey *APIKey) *audioPriceConfig {
	if apiKey == nil || apiKey.Group == nil {
		return nil
	}
	return &audioPriceConfig{
		RealtimePerMin: apiKey.Group.AudioRealtimePricePerMin,
		TTSPerMChars:   apiKey.Group.AudioTTSPricePerMillionChars,
		STTPerHour:     apiKey.Group.AudioSTTPricePerHour,
	}
}

const (
	defaultAudioRealtimePricePerMin     = 0.05
	defaultAudioTTSPricePerMillionChars = 15.0
	defaultAudioSTTPricePerHour         = 0.10
)

func (s *BillingService) CalculateAudioCost(mode string, units float64, cfg *audioPriceConfig, rateMultiplier float64) *CostBreakdown {
	if units <= 0 {
		return &CostBreakdown{}
	}
	price := 0.0
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "realtime":
		price = defaultAudioRealtimePricePerMin
		if cfg != nil && cfg.RealtimePerMin != nil {
			price = *cfg.RealtimePerMin
		}
	case "tts":
		price = defaultAudioTTSPricePerMillionChars
		if cfg != nil && cfg.TTSPerMChars != nil {
			price = *cfg.TTSPerMChars
		}
	case "stt":
		price = defaultAudioSTTPricePerHour
		if cfg != nil && cfg.STTPerHour != nil {
			price = *cfg.STTPerHour
		}
	default:
		return &CostBreakdown{}
	}
	if price < 0 {
		price = 0
	}
	if rateMultiplier < 0 {
		rateMultiplier = 0
	}
	total := price * units
	return &CostBreakdown{TotalCost: total, ActualCost: total * rateMultiplier, BillingMode: string(BillingModePerRequest)}
}

func (s *BillingService) CalculateAudioCostFromUsage(usage *AudioUsage, cfg *audioPriceConfig, rateMultiplier float64) *CostBreakdown {
	if usage == nil {
		return &CostBreakdown{}
	}
	return s.CalculateAudioCost(usage.Mode, usage.DurationOrUnits, cfg, rateMultiplier)
}

// getImageUnitPrice 获取图片单价
func (s *BillingService) getImageUnitPrice(model string, imageSize string, groupConfig *ImagePriceConfig) float64 {
	// 优先使用分组配置的价格
	if groupConfig != nil {
		switch imageSize {
		case "1K":
			if groupConfig.Price1K != nil {
				return *groupConfig.Price1K
			}
		case "2K":
			if groupConfig.Price2K != nil {
				return *groupConfig.Price2K
			}
		case "4K":
			if groupConfig.Price4K != nil {
				return *groupConfig.Price4K
			}
		case "8K":
			if groupConfig.Price8K != nil {
				return *groupConfig.Price8K
			}
		}
	}

	// 回退到 LiteLLM 默认价格
	return s.getDefaultImagePrice(model, imageSize)
}

func (s *BillingService) getVideoUnitPrice(model string, resolution string, groupConfig *VideoPriceConfig) float64 {
	if groupConfig != nil {
		if price := LookupVideoModelPrice(groupConfig.ModelPrices, model, resolution); price != nil {
			return *price
		}
		switch resolution {
		case VideoBillingResolution480P:
			if groupConfig.Price480P != nil {
				return *groupConfig.Price480P
			}
		case VideoBillingResolution720P:
			if groupConfig.Price720P != nil {
				return *groupConfig.Price720P
			}
		case VideoBillingResolution1080P:
			if groupConfig.Price1080P != nil {
				return *groupConfig.Price1080P
			}
		}
	}
	return s.getDefaultVideoPrice(model, resolution)
}

// getDefaultImagePrice 获取 LiteLLM 默认图片价格
func (s *BillingService) getDefaultImagePrice(model string, imageSize string) float64 {
	if price, ok := getDefaultGeminiNanoBanana3ImagePrice(model, imageSize); ok {
		return price
	}
	if price, ok := getDefaultGrokImagineImagePrice(model, imageSize); ok {
		return price
	}

	basePrice := 0.0

	// 从 PricingService 获取 output_cost_per_image
	if s.pricingService != nil {
		pricing := s.pricingService.GetModelPricing(model)
		if pricing != nil && pricing.OutputCostPerImage > 0 {
			basePrice = pricing.OutputCostPerImage
		}
	}

	// 如果没有找到价格，使用硬编码默认值（$0.134，来自 gemini-3-pro-image-preview）
	if basePrice <= 0 {
		basePrice = defaultImageGenerationPrice
	}

	// 2K 尺寸 1.5 倍，4K 尺寸翻倍
	if imageSize == "2K" {
		return basePrice * 1.5
	}
	if imageSize == "8K" {
		return basePrice * 4
	}
	if imageSize == "4K" {
		return basePrice * 2
	}

	return basePrice
}

func (s *BillingService) getDefaultVideoPrice(model string, resolution string) float64 {
	if price, ok := getDefaultGrokImagineVideoPrice(model, resolution); ok {
		return price
	}
	return s.getDefaultImagePrice(model, ImageBillingSize2K)
}

func getDefaultGrokImagineImagePrice(model string, imageSize string) (float64, bool) {
	model = strings.ToLower(strings.TrimSpace(model))
	switch model {
	case "grok-imagine-image-2.0":
		return getGrokImagineImageTierPrice(imageSize, defaultGrokImagineImage20Price1K, defaultGrokImagineImage20Price2K), true
	case "grok-imagine-image-quality":
		return getGrokImagineImageTierPrice(imageSize, defaultGrokImagineImageQualityPrice1K, defaultGrokImagineImageQualityPrice2K), true
	case "grok-imagine", "grok-imagine-image", "grok-imagine-edit":
		return getGrokImagineImageTierPrice(imageSize, defaultGrokImagineImagePrice1K, defaultGrokImagineImagePrice2K), true
	default:
		return 0, false
	}
}

func getGrokImagineImageTierPrice(imageSize string, price1K float64, price2K float64) float64 {
	switch NormalizeImageBillingTierOrDefault(imageSize) {
	case ImageBillingSize1K:
		return price1K
	case ImageBillingSize2K, ImageBillingSize4K, ImageBillingSize8K:
		return price2K
	default:
		return price2K
	}
}

func getDefaultGrokImagineVideoPrice(model string, resolution string) (float64, bool) {
	model = strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(model, "grok-imagine-video-1.5"):
		switch NormalizeVideoBillingResolutionOrDefault(resolution) {
		case VideoBillingResolution480P:
			return defaultGrokImagineVideo15Price480P, true
		case VideoBillingResolution720P:
			return defaultGrokImagineVideo15Price720P, true
		case VideoBillingResolution1080P:
			return defaultGrokImagineVideo15Price1080P, true
		default:
			return defaultGrokImagineVideo15Price480P, true
		}
	case strings.HasPrefix(model, "grok-imagine-video"):
		switch NormalizeVideoBillingResolutionOrDefault(resolution) {
		case VideoBillingResolution480P:
			return defaultGrokImagineVideoPrice480P, true
		case VideoBillingResolution720P, VideoBillingResolution1080P:
			return defaultGrokImagineVideoPrice720P, true
		default:
			return defaultGrokImagineVideoPrice480P, true
		}
	default:
		return 0, false
	}
}

func isGeminiNanoBanana3Model(model string) bool {
	normalized := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(model)), "models/")
	return normalized == "gemini-nano-banana-3" || strings.HasPrefix(normalized, "gemini-nano-banana-3-")
}

func getDefaultGeminiNanoBanana3ImagePrice(model string, imageSize string) (float64, bool) {
	if !isGeminiNanoBanana3Model(model) {
		return 0, false
	}
	switch NormalizeImageBillingTierOrDefault(imageSize) {
	case ImageBillingSize1K:
		return 0.0336, true
	case ImageBillingSize2K:
		return 0.0504, true
	case ImageBillingSize4K:
		return 0.1130, true
	case ImageBillingSize8K:
		return 0.3402, true
	default:
		return 0.0504, true
	}
}
