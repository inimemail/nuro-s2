package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/authidentity"
	"github.com/Wei-Shaw/sub2api/ent/authidentitychannel"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/geminicli"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httpclient"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/util/httputil"
)

// AdminService interface defines admin management operations
type AdminService interface {
	// User management
	ListUsers(ctx context.Context, page, pageSize int, filters UserListFilters, sortBy, sortOrder string) ([]User, int64, error)
	GetUser(ctx context.Context, id int64) (*User, error)
	GetUserIncludeDeleted(ctx context.Context, id int64) (*User, error)
	CreateUser(ctx context.Context, input *CreateUserInput) (*User, error)
	UpdateUser(ctx context.Context, id int64, input *UpdateUserInput) (*User, error)
	DeleteUser(ctx context.Context, id int64) error
	UpdateUserBalance(ctx context.Context, userID int64, balance float64, operation string, notes string) (*User, error)
	BatchUpdateConcurrency(ctx context.Context, userIDs []int64, value int, mode string) (int, error)
	GetUserAPIKeys(ctx context.Context, userID int64, page, pageSize int, sortBy, sortOrder string) ([]APIKey, int64, error)
	GetUserUsageStats(ctx context.Context, userID int64, period string) (any, error)
	GetUserRPMStatus(ctx context.Context, userID int64) (*UserRPMStatus, error)
	// GetUserBalanceHistory returns paginated balance/concurrency change records for a user.
	// codeType is optional - pass empty string to return all types.
	// Also returns totalRecharged (sum of all positive balance top-ups).
	GetUserBalanceHistory(ctx context.Context, userID int64, page, pageSize int, codeType string) ([]RedeemCode, int64, float64, error)
	BindUserAuthIdentity(ctx context.Context, userID int64, input AdminBindAuthIdentityInput) (*AdminBoundAuthIdentity, error)

	// Group management
	ListGroups(ctx context.Context, page, pageSize int, platform, status, search string, isExclusive *bool, sortBy, sortOrder string) ([]Group, int64, error)
	GetAllGroups(ctx context.Context) ([]Group, error)
	GetAllGroupsByPlatform(ctx context.Context, platform string) ([]Group, error)
	GetGroup(ctx context.Context, id int64) (*Group, error)
	GetGroupModelsListCandidates(ctx context.Context, id int64, platform string) ([]string, error)
	CreateGroup(ctx context.Context, input *CreateGroupInput) (*Group, error)
	UpdateGroup(ctx context.Context, id int64, input *UpdateGroupInput) (*Group, error)
	DeleteGroup(ctx context.Context, id int64) error
	GetGroupAPIKeys(ctx context.Context, groupID int64, page, pageSize int) ([]APIKey, int64, error)
	GetGroupRateMultipliers(ctx context.Context, groupID int64) ([]UserGroupRateEntry, error)
	ClearGroupRateMultipliers(ctx context.Context, groupID int64) error
	BatchSetGroupRateMultipliers(ctx context.Context, groupID int64, entries []GroupRateMultiplierInput) error
	ClearGroupRPMOverrides(ctx context.Context, groupID int64) error
	BatchSetGroupRPMOverrides(ctx context.Context, groupID int64, entries []GroupRPMOverrideInput) error
	UpdateGroupSortOrders(ctx context.Context, updates []GroupSortOrderUpdate) error

	// API Key management (admin)
	AdminUpdateAPIKeyGroupID(ctx context.Context, keyID int64, groupID *int64) (*AdminUpdateAPIKeyGroupIDResult, error)
	AdminResetAPIKeyRateLimitUsage(ctx context.Context, keyID int64) (*APIKey, error)

	// ReplaceUserGroup 替换用户的专属分组：授予新分组权限、迁移 Key、移除旧分组权限
	ReplaceUserGroup(ctx context.Context, userID, oldGroupID, newGroupID int64) (*ReplaceUserGroupResult, error)

	// Account management
	ListAccounts(ctx context.Context, page, pageSize int, platform, accountType, status, search string, groupID int64, privacyMode, poolMode string, sortBy, sortOrder string) ([]Account, int64, error)
	GetAccount(ctx context.Context, id int64) (*Account, error)
	GetAccountsByIDs(ctx context.Context, ids []int64) ([]*Account, error)
	CreateAccount(ctx context.Context, input *CreateAccountInput) (*Account, error)
	UpdateAccount(ctx context.Context, id int64, input *UpdateAccountInput) (*Account, error)
	// UpdateAccountExtra 仅对 Extra 做 JSONB 增量合并（key 级覆盖），不会影响其它字段或运行态键。
	// 用于刷新流程持久化 account_uuid / org_uuid 等少量键，避免被全量快照覆盖。
	UpdateAccountExtra(ctx context.Context, id int64, updates map[string]any) error
	DeleteAccount(ctx context.Context, id int64) error
	RefreshAccountCredentials(ctx context.Context, id int64) (*Account, error)
	ClearAccountError(ctx context.Context, id int64) (*Account, error)
	RevertAccountProxyFallback(ctx context.Context, id int64) error
	SetAccountError(ctx context.Context, id int64, errorMsg string) error
	// EnsureOpenAIPrivacy 检查 OpenAI OAuth 账号 privacy_mode，未设置则尝试关闭训练数据共享并持久化。
	EnsureOpenAIPrivacy(ctx context.Context, account *Account) string
	// EnsureAntigravityPrivacy 检查 Antigravity OAuth 账号 privacy_mode，未设置则调用 setUserSettings 并持久化。
	EnsureAntigravityPrivacy(ctx context.Context, account *Account) string
	// ForceOpenAIPrivacy 强制重新设置 OpenAI OAuth 账号隐私，无论当前状态。
	ForceOpenAIPrivacy(ctx context.Context, account *Account) string
	// ForceAntigravityPrivacy 强制重新设置 Antigravity OAuth 账号隐私，无论当前状态。
	ForceAntigravityPrivacy(ctx context.Context, account *Account) string
	SetAccountSchedulable(ctx context.Context, id int64, schedulable bool) (*Account, error)
	BulkUpdateAccounts(ctx context.Context, input *BulkUpdateAccountsInput) (*BulkUpdateAccountsResult, error)
	CheckMixedChannelRisk(ctx context.Context, currentAccountID int64, currentAccountPlatform string, groupIDs []int64) error

	// Proxy management
	ListProxies(ctx context.Context, page, pageSize int, protocol, status, search string, sortBy, sortOrder string) ([]Proxy, int64, error)
	ListProxiesWithAccountCount(ctx context.Context, page, pageSize int, protocol, status, search string, sortBy, sortOrder string) ([]ProxyWithAccountCount, int64, error)
	GetAllProxies(ctx context.Context) ([]Proxy, error)
	GetAllProxiesWithAccountCount(ctx context.Context) ([]ProxyWithAccountCount, error)
	GetProxy(ctx context.Context, id int64) (*Proxy, error)
	GetProxiesByIDs(ctx context.Context, ids []int64) ([]Proxy, error)
	CreateProxy(ctx context.Context, input *CreateProxyInput) (*Proxy, error)
	UpdateProxy(ctx context.Context, id int64, input *UpdateProxyInput) (*Proxy, error)
	DeleteProxy(ctx context.Context, id int64) error
	BatchDeleteProxies(ctx context.Context, ids []int64) (*ProxyBatchDeleteResult, error)
	GetProxyAccounts(ctx context.Context, proxyID int64) ([]ProxyAccountSummary, error)
	CheckProxyExists(ctx context.Context, host string, port int, username, password string) (bool, error)
	TestProxy(ctx context.Context, id int64) (*ProxyTestResult, error)
	CheckProxyQuality(ctx context.Context, id int64) (*ProxyQualityCheckResult, error)

	// Redeem code management
	ListRedeemCodes(ctx context.Context, page, pageSize int, codeType, status, search string, sortBy, sortOrder string) ([]RedeemCode, int64, error)
	GetRedeemCode(ctx context.Context, id int64) (*RedeemCode, error)
	GenerateRedeemCodes(ctx context.Context, input *GenerateRedeemCodesInput) ([]RedeemCode, error)
	DeleteRedeemCode(ctx context.Context, id int64) error
	BatchDeleteRedeemCodes(ctx context.Context, ids []int64) (int64, error)
	ExpireRedeemCode(ctx context.Context, id int64) (*RedeemCode, error)
	ResetAccountQuota(ctx context.Context, id int64) error
}

// AdminUserLimitsService is optional so existing lightweight admin test
// doubles and integrations do not need to implement the newer batch endpoint.
type AdminUserLimitsService interface {
	BatchUpdateLimits(context.Context, []int64, *int, *int) (int, error)
}

// CreateUserInput represents input for creating a new user via admin operations.
type CreateUserInput struct {
	Email                string
	Password             string
	Username             string
	Notes                string
	Role                 string
	Balance              float64
	Concurrency          int
	RPMLimit             int
	AllowedGroups        []int64
	RestrictPublicGroups bool
	ActorAdminID         int64
}

type UpdateUserInput struct {
	Email                string
	Password             string
	Username             *string
	Notes                *string
	Role                 string
	Balance              *float64 // 使用指针区分"未提供"和"设置为0"
	Concurrency          *int     // 使用指针区分"未提供"和"设置为0"
	RPMLimit             *int     // 使用指针区分"未提供"和"设置为0"
	Status               string
	AllowedGroups        *[]int64 // 使用指针区分"未提供"和"设置为空数组"
	RestrictPublicGroups *bool
	// GroupRates 用户专属分组倍率配置
	// map[groupID]*rate，nil 表示删除该分组的专属倍率
	GroupRates   map[int64]*float64
	ActorAdminID int64
}

type AdminBindAuthIdentityInput struct {
	ProviderType    string
	ProviderKey     string
	ProviderSubject string
	Issuer          *string
	Metadata        map[string]any
	Channel         *AdminBindAuthIdentityChannelInput
}

type AdminBindAuthIdentityChannelInput struct {
	Channel        string
	ChannelAppID   string
	ChannelSubject string
	Metadata       map[string]any
}

type AdminBoundAuthIdentity struct {
	UserID          int64                          `json:"user_id"`
	ProviderType    string                         `json:"provider_type"`
	ProviderKey     string                         `json:"provider_key"`
	ProviderSubject string                         `json:"provider_subject"`
	VerifiedAt      *time.Time                     `json:"verified_at,omitempty"`
	Issuer          *string                        `json:"issuer,omitempty"`
	Metadata        map[string]any                 `json:"metadata"`
	CreatedAt       time.Time                      `json:"created_at"`
	UpdatedAt       time.Time                      `json:"updated_at"`
	Channel         *AdminBoundAuthIdentityChannel `json:"channel,omitempty"`
}

type AdminBoundAuthIdentityChannel struct {
	Channel        string         `json:"channel"`
	ChannelAppID   string         `json:"channel_app_id"`
	ChannelSubject string         `json:"channel_subject"`
	Metadata       map[string]any `json:"metadata"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

type CreateGroupInput struct {
	I18n                              GroupI18n
	Name                              string
	Description                       string
	Platform                          string
	RateMultiplier                    float64
	UpstreamBillingGuardMaxMultiplier *float64
	UpstreamBillingGuardMinMultiplier *float64
	IsExclusive                       bool
	SubscriptionType                  string   // standard/subscription
	DailyLimitUSD                     *float64 // 日限额 (USD)
	WeeklyLimitUSD                    *float64 // 周限额 (USD)
	MonthlyLimitUSD                   *float64 // 月限额 (USD)
	// 图片生成计费配置（仅 antigravity 平台使用）
	AllowImageGeneration         bool
	ImageCountBilling            bool
	AllowBatchImageGeneration    bool
	ImageRateIndependent         bool
	ImageRateMultiplier          *float64
	BatchImageDiscountMultiplier *float64
	BatchImageHoldMultiplier     *float64
	PeakRateEnabled              bool
	PeakStart                    string
	PeakEnd                      string
	PeakRateMultiplier           *float64
	ImagePrice1K                 *float64
	ImagePrice2K                 *float64
	ImagePrice4K                 *float64
	ImagePrice8K                 *float64
	VideoRateIndependent         bool
	VideoRateMultiplier          *float64
	VideoPrice480P               *float64
	VideoPrice720P               *float64
	VideoPrice1080P              *float64
	VideoModelPrices             map[string]map[string]float64
	WebSearchPricePerCall        *float64
	SearchPricePer1K             *float64
	AudioRealtimePricePerMin     *float64
	AudioTTSPricePerMillionChars *float64
	AudioSTTPricePerHour         *float64
	LongContextPricingEnabled    *bool
	ModelPricing                 []ChannelModelPricing
	ClaudeCodeOnly               bool   // 仅允许 Claude Code 客户端
	FallbackGroupID              *int64 // 降级分组 ID
	// 无效请求兜底分组 ID（仅 anthropic 平台使用）
	FallbackGroupIDOnInvalidRequest *int64
	// 模型路由配置（仅 anthropic 平台使用）
	ModelRouting        map[string][]int64
	ModelRoutingEnabled bool // 是否启用模型路由
	MCPXMLInject        *bool
	// 支持的模型系列（仅 antigravity 平台使用）
	SupportedModelScopes []string
	// OpenAI Messages 调度配置（仅 openai 平台使用）
	AllowMessagesDispatch                bool
	AllowLive                            bool
	EdgeProtectionEnabled                *bool
	DefaultMappedModel                   string
	RequireOAuthOnly                     bool
	RequirePrivacySet                    bool
	MessagesDispatchModelConfig          OpenAIMessagesDispatchModelConfig
	ModelsListConfig                     GroupModelsListConfig
	CodexModelsManifestConfig            GroupCodexModelsManifestConfig
	StrictModelPriorityOnModelMismatch   bool
	AccountSchedulingStrategy            string
	AdaptiveTTFTSwitchEnabled            *bool
	AdaptiveTTFTSwitchThresholdSeconds   *int
	AdaptiveHealthSampleFreshnessMinutes *int
	// RPMLimit 分组 RPM 上限（0 = 不限制）
	RPMLimit                    int
	ForceOpenAIFast             bool
	MaxReasoningEffort          string
	MaxReasoningEffortOverLimit string
	ReasoningEffortMappings     []ReasoningEffortMapping
	// 从指定分组复制账号（创建分组后在同一事务内绑定）
	CopyAccountsFromGroupIDs []int64
}

type UpdateGroupInput struct {
	I18n           *GroupI18n
	Name           string
	Description    string
	Platform       string
	RateMultiplier *float64 // 使用指针以支持设置为0
	// nil means omitted; a non-nil pointer containing nil clears the threshold.
	UpstreamBillingGuardMaxMultiplier **float64
	// nil means omitted; a non-nil pointer containing nil clears the threshold.
	UpstreamBillingGuardMinMultiplier **float64
	IsExclusive                       *bool
	Status                            string
	SubscriptionType                  string   // standard/subscription
	DailyLimitUSD                     *float64 // 日限额 (USD)
	WeeklyLimitUSD                    *float64 // 周限额 (USD)
	MonthlyLimitUSD                   *float64 // 月限额 (USD)
	// 图片生成计费配置（仅 antigravity 平台使用）
	AllowImageGeneration         *bool
	ImageCountBilling            *bool
	AllowBatchImageGeneration    *bool
	ImageRateIndependent         *bool
	ImageRateMultiplier          *float64
	BatchImageDiscountMultiplier *float64
	BatchImageHoldMultiplier     *float64
	PeakRateEnabled              *bool
	PeakStart                    *string
	PeakEnd                      *string
	PeakRateMultiplier           *float64
	ImagePrice1K                 *float64
	ImagePrice2K                 *float64
	ImagePrice4K                 *float64
	ImagePrice8K                 *float64
	VideoRateIndependent         *bool
	VideoRateMultiplier          *float64
	VideoPrice480P               *float64
	VideoPrice720P               *float64
	VideoPrice1080P              *float64
	VideoModelPrices             map[string]map[string]float64
	WebSearchPricePerCall        *float64
	SearchPricePer1K             *float64
	AudioRealtimePricePerMin     *float64
	AudioTTSPricePerMillionChars *float64
	AudioSTTPricePerHour         *float64
	LongContextPricingEnabled    *bool
	ModelPricing                 *[]ChannelModelPricing
	ClaudeCodeOnly               *bool  // 仅允许 Claude Code 客户端
	FallbackGroupID              *int64 // 降级分组 ID
	// 无效请求兜底分组 ID（仅 anthropic 平台使用）
	FallbackGroupIDOnInvalidRequest *int64
	// 模型路由配置（仅 anthropic 平台使用）
	ModelRouting        map[string][]int64
	ModelRoutingEnabled *bool // 是否启用模型路由
	MCPXMLInject        *bool
	// 支持的模型系列（仅 antigravity 平台使用）
	SupportedModelScopes *[]string
	// OpenAI Messages 调度配置（仅 openai 平台使用）
	AllowMessagesDispatch                *bool
	AllowLive                            *bool
	EdgeProtectionEnabled                **bool
	DefaultMappedModel                   *string
	RequireOAuthOnly                     *bool
	RequirePrivacySet                    *bool
	MessagesDispatchModelConfig          *OpenAIMessagesDispatchModelConfig
	ModelsListConfig                     *GroupModelsListConfig
	CodexModelsManifestConfig            *GroupCodexModelsManifestConfig
	StrictModelPriorityOnModelMismatch   *bool
	AccountSchedulingStrategy            *string
	AdaptiveTTFTSwitchEnabled            *bool
	AdaptiveTTFTSwitchThresholdSeconds   *int
	AdaptiveHealthSampleFreshnessMinutes *int
	// RPMLimit 分组 RPM 上限（0 = 不限制），nil 表示未提供不改动。
	RPMLimit                    *int
	ForceOpenAIFast             *bool
	MaxReasoningEffort          *string
	MaxReasoningEffortOverLimit *string
	ReasoningEffortMappings     *[]ReasoningEffortMapping
	// 从指定分组复制账号（同步操作：先清空当前分组的账号绑定，再绑定源分组的账号）
	CopyAccountsFromGroupIDs []int64
}

type CreateAccountInput struct {
	Name               string
	Notes              *string
	Platform           string
	Type               string
	Credentials        map[string]any
	Extra              map[string]any
	ProxyID            *int64
	Concurrency        int
	Priority           int
	RateMultiplier     *float64 // 账号计费倍率（>=0，允许 0）
	LoadFactor         *int
	GroupIDs           []int64
	ExpiresAt          *int64
	AutoPauseOnExpired *bool
	ProbeEnabled       *bool
	// SkipDefaultGroupBind prevents auto-binding to platform default group when GroupIDs is empty.
	SkipDefaultGroupBind bool
	// SkipMixedChannelCheck skips the mixed channel risk check when binding groups.
	// This should only be set when the caller has explicitly confirmed the risk.
	SkipMixedChannelCheck bool
}

// ShadowOptions is the input for creating a spark shadow account.
type ShadowOptions struct {
	Name        string
	Priority    int
	Concurrency int
	GroupIDs    []int64
}

type UpdateAccountInput struct {
	Name                        string
	Notes                       *string
	Type                        string // Account type: oauth, setup-token, apikey
	Credentials                 map[string]any
	Extra                       map[string]any
	ProxyID                     *int64
	Concurrency                 *int     // 使用指针区分"未提供"和"设置为0"
	Priority                    *int     // 使用指针区分"未提供"和"设置为0"
	RateMultiplier              *float64 // 账号计费倍率（>=0，允许 0）
	LoadFactor                  *int
	Status                      string
	GroupIDs                    *[]int64
	UpstreamBillingGuardEnabled *bool
	// UpstreamBillingGuardGroupLimits contains account x group overrides.
	// Omitted means unchanged; an empty map clears every override (inherit all).
	UpstreamBillingGuardGroupLimits    *map[int64]float64
	UpstreamBillingGuardGroupMinLimits *map[int64]float64
	ExpiresAt                          *int64
	AutoPauseOnExpired                 *bool
	ProbeEnabled                       *bool
	RateSyncEnabled                    *bool
	SkipMixedChannelCheck              bool // 跳过混合渠道检查（用户已确认风险）
}

// BulkUpdateAccountsInput describes the payload for bulk updating accounts.
type BulkUpdateAccountsInput struct {
	AccountIDs            []int64
	Filters               *BulkUpdateAccountFilters
	Name                  string
	ProxyID               *int64
	Concurrency           *int
	Priority              *int
	RateMultiplier        *float64 // 账号计费倍率（>=0，允许 0）
	LoadFactor            *int
	Status                string
	Schedulable           *bool
	GroupIDs              *[]int64
	Credentials           map[string]any
	CredentialsRemoveKeys []string
	Extra                 map[string]any
	ExtraRemoveKeys       []string
	ProbeEnabled          *bool
	// SkipMixedChannelCheck skips the mixed channel risk check when binding groups.
	// This should only be set when the caller has explicitly confirmed the risk.
	SkipMixedChannelCheck bool
}

type BulkUpdateAccountFilters struct {
	Platform    string
	Type        string
	Status      string
	Group       string
	Search      string
	PrivacyMode string
	PoolMode    string
}

// BulkUpdateAccountResult captures the result for a single account update.
type BulkUpdateAccountResult struct {
	AccountID int64  `json:"account_id"`
	Success   bool   `json:"success"`
	Error     string `json:"error,omitempty"`
}

// AdminUpdateAPIKeyGroupIDResult is the result of AdminUpdateAPIKeyGroupID.
type AdminUpdateAPIKeyGroupIDResult struct {
	APIKey                 *APIKey
	AutoGrantedGroupAccess bool   // true if a new exclusive group permission was auto-added
	GrantedGroupID         *int64 // the group ID that was auto-granted
	GrantedGroupName       string // the group name that was auto-granted
}

// ReplaceUserGroupResult 分组替换操作的结果
type ReplaceUserGroupResult struct {
	MigratedKeys int64 // 迁移的 Key 数量
}

// UserRPMStatus describes a user's current per-minute RPM usage.
type UserRPMStatus struct {
	UserRPMUsed  int                  `json:"user_rpm_used"`
	UserRPMLimit int                  `json:"user_rpm_limit"`
	PerGroup     []UserGroupRPMStatus `json:"per_group"`
}

// UserGroupRPMStatus describes current per-minute RPM usage for one user/group pair.
type UserGroupRPMStatus struct {
	GroupID   int64  `json:"group_id"`
	GroupName string `json:"group_name"`
	Used      int    `json:"used"`
	Limit     int    `json:"limit"`
	Source    string `json:"source"` // "group" | "override"
}

// BulkUpdateAccountsResult is the aggregated response for bulk updates.
type BulkUpdateAccountsResult struct {
	Success    int                       `json:"success"`
	Failed     int                       `json:"failed"`
	SuccessIDs []int64                   `json:"success_ids"`
	FailedIDs  []int64                   `json:"failed_ids"`
	Results    []BulkUpdateAccountResult `json:"results"`
}

type CreateProxyInput struct {
	Name           string
	Protocol       string
	Host           string
	Port           int
	Username       string
	Password       string
	ExpiresAt      *time.Time
	FallbackMode   string
	BackupProxyID  *int64
	ExpiryWarnDays int
}

type UpdateProxyInput struct {
	Name           string
	Protocol       string
	Host           string
	Port           int
	Username       *string
	Password       *string
	Status         string
	ExpiresAt      *time.Time
	FallbackMode   string
	BackupProxyID  *int64
	ExpiryWarnDays int
}

type GenerateRedeemCodesInput struct {
	Count        int
	Type         string
	Value        float64
	GroupID      *int64 // 订阅类型专用：关联的分组ID
	ValidityDays int    // 订阅类型专用：有效天数
	ExpiresAt    *time.Time
}

type ProxyBatchDeleteResult struct {
	DeletedIDs []int64                   `json:"deleted_ids"`
	Skipped    []ProxyBatchDeleteSkipped `json:"skipped"`
}

type ProxyBatchDeleteSkipped struct {
	ID     int64  `json:"id"`
	Reason string `json:"reason"`
}

// ProxyTestResult represents the result of testing a proxy
type ProxyTestResult struct {
	CheckedAt   *time.Time `json:"checked_at,omitempty"`
	Success     bool       `json:"success"`
	Message     string     `json:"message"`
	LatencyMs   int64      `json:"latency_ms,omitempty"`
	IPAddress   string     `json:"ip_address,omitempty"`
	City        string     `json:"city,omitempty"`
	Region      string     `json:"region,omitempty"`
	Country     string     `json:"country,omitempty"`
	CountryCode string     `json:"country_code,omitempty"`
}

type ProxyQualityCheckResult struct {
	ProxyID                   int64                   `json:"proxy_id"`
	Score                     int                     `json:"score"`
	Grade                     string                  `json:"grade"`
	Summary                   string                  `json:"summary"`
	ExitIP                    string                  `json:"exit_ip,omitempty"`
	Country                   string                  `json:"country,omitempty"`
	CountryCode               string                  `json:"country_code,omitempty"`
	BaseLatencyMs             int64                   `json:"base_latency_ms,omitempty"`
	PassedCount               int                     `json:"passed_count"`
	WarnCount                 int                     `json:"warn_count"`
	FailedCount               int                     `json:"failed_count"`
	ChallengeCount            int                     `json:"challenge_count"`
	CheckedAt                 int64                   `json:"checked_at"`
	LatencyCheckedAt          *time.Time              `json:"latency_checked_at,omitempty"`
	QualityCheckedAtUnixMilli int64                   `json:"-"`
	Items                     []ProxyQualityCheckItem `json:"items"`
}

type ProxyQualityCheckItem struct {
	Target     string `json:"target"`
	Status     string `json:"status"` // pass/warn/fail/challenge
	HTTPStatus int    `json:"http_status,omitempty"`
	LatencyMs  int64  `json:"latency_ms,omitempty"`
	Message    string `json:"message,omitempty"`
	CFRay      string `json:"cf_ray,omitempty"`
}

// ProxyExitInfo represents proxy exit information from ip-api.com
type ProxyExitInfo struct {
	IP          string
	City        string
	Region      string
	Country     string
	CountryCode string
}

// ProxyExitInfoProber tests proxy connectivity and retrieves exit information
type ProxyExitInfoProber interface {
	ProbeProxy(ctx context.Context, proxyURL string) (*ProxyExitInfo, int64, error)
}

type groupExistenceBatchReader interface {
	ExistsByIDs(ctx context.Context, ids []int64) (map[int64]bool, error)
}

type proxyQualityTarget struct {
	Target          string
	URL             string
	Method          string
	AllowedStatuses map[int]struct{}
}

var proxyQualityTargets = []proxyQualityTarget{
	{
		Target: "openai",
		URL:    "https://api.openai.com/v1/models",
		Method: http.MethodGet,
		AllowedStatuses: map[int]struct{}{
			http.StatusUnauthorized: {},
		},
	},
	{
		Target: "anthropic",
		URL:    "https://api.anthropic.com/v1/messages",
		Method: http.MethodGet,
		AllowedStatuses: map[int]struct{}{
			http.StatusUnauthorized:     {},
			http.StatusMethodNotAllowed: {},
			http.StatusNotFound:         {},
			http.StatusBadRequest:       {},
		},
	},
	{
		Target: "gemini",
		URL:    "https://generativelanguage.googleapis.com/$discovery/rest?version=v1beta",
		Method: http.MethodGet,
		AllowedStatuses: map[int]struct{}{
			http.StatusOK: {},
		},
	},
	{
		Target: "grok",
		URL:    "https://api.x.ai/v1/models",
		Method: http.MethodGet,
		AllowedStatuses: map[int]struct{}{
			http.StatusUnauthorized: {},
		},
	},
}

const (
	proxyQualityRequestTimeout        = 15 * time.Second
	proxyQualityResponseHeaderTimeout = 10 * time.Second
	proxyQualityMaxBodyBytes          = int64(8 * 1024)
	proxyQualityClientUserAgent       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36"
)

var ErrRPMStatusUnavailable = infraerrors.New(http.StatusNotImplemented, "RPM_STATUS_UNAVAILABLE", "RPM cache not available")

func normalizeReasoningOverLimit(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "deny") {
		return "deny"
	}
	return "downgrade"
}

// adminServiceImpl implements AdminService
type adminServiceImpl struct {
	userRepo                UserRepository
	userLimitRepo           userBatchLimitRepository
	groupRepo               GroupRepository
	groupDuplicateRepo      AdminGroupDuplicateRepository
	accountRepo             AccountRepository
	proxyRepo               ProxyRepository
	apiKeyRepo              APIKeyRepository
	redeemCodeRepo          RedeemCodeRepository
	userGroupRateRepo       UserGroupRateRepository
	userRPMCache            UserRPMCache
	billingCacheService     *BillingCacheService
	proxyProber             ProxyExitInfoProber
	proxyLatencyCache       ProxyLatencyCache
	authCacheInvalidator    APIKeyAuthCacheInvalidator
	entClient               *dbent.Client // 用于开启数据库事务
	settingService          *SettingService
	affiliateService        AffiliateRebateAccruer
	defaultSubAssigner      DefaultSubscriptionAssigner
	userSubRepo             UserSubscriptionRepository
	userPlatformQuotaRepo   UserPlatformQuotaRepository
	privacyClientFactory    PrivacyClientFactory
	runtimeBlocker          AccountRuntimeBlocker
	channelCacheInvalidator ChannelCacheInvalidator
}

type ChannelCacheInvalidator interface{ InvalidateCache() }

type AffiliateRebateAccruer interface {
	AccrueInviteRebate(ctx context.Context, inviteeUserID int64, baseRechargeAmount float64) (float64, error)
}

type userGroupRateBatchReader interface {
	GetByUserIDs(ctx context.Context, userIDs []int64) (map[int64]map[int64]float64, error)
}

// NewAdminService creates a new AdminService
func NewAdminService(
	userRepo UserRepository,
	groupRepo GroupRepository,
	accountRepo AccountRepository,
	proxyRepo ProxyRepository,
	apiKeyRepo APIKeyRepository,
	redeemCodeRepo RedeemCodeRepository,
	userGroupRateRepo UserGroupRateRepository,
	userRPMCache UserRPMCache,
	billingCacheService *BillingCacheService,
	proxyProber ProxyExitInfoProber,
	proxyLatencyCache ProxyLatencyCache,
	authCacheInvalidator APIKeyAuthCacheInvalidator,
	entClient *dbent.Client,
	settingService *SettingService,
	affiliateService AffiliateRebateAccruer,
	defaultSubAssigner DefaultSubscriptionAssigner,
	userSubRepo UserSubscriptionRepository,
	privacyClientFactory PrivacyClientFactory,
	runtimeBlocker AccountRuntimeBlocker,
	channelCacheInvalidator ChannelCacheInvalidator,
) AdminService {
	return &adminServiceImpl{
		userRepo:                userRepo,
		userLimitRepo:           userBatchLimitRepositoryFrom(userRepo),
		groupRepo:               groupRepo,
		groupDuplicateRepo:      adminGroupDuplicateRepositoryFrom(groupRepo),
		accountRepo:             accountRepo,
		proxyRepo:               proxyRepo,
		apiKeyRepo:              apiKeyRepo,
		redeemCodeRepo:          redeemCodeRepo,
		userGroupRateRepo:       userGroupRateRepo,
		userRPMCache:            userRPMCache,
		billingCacheService:     billingCacheService,
		proxyProber:             proxyProber,
		proxyLatencyCache:       proxyLatencyCache,
		authCacheInvalidator:    authCacheInvalidator,
		entClient:               entClient,
		settingService:          settingService,
		affiliateService:        affiliateService,
		defaultSubAssigner:      defaultSubAssigner,
		userSubRepo:             userSubRepo,
		privacyClientFactory:    privacyClientFactory,
		runtimeBlocker:          runtimeBlocker,
		channelCacheInvalidator: channelCacheInvalidator,
	}
}

func ProvideAdminService(
	userRepo UserRepository,
	groupRepo GroupRepository,
	accountRepo AccountRepository,
	proxyRepo ProxyRepository,
	apiKeyRepo APIKeyRepository,
	redeemCodeRepo RedeemCodeRepository,
	userGroupRateRepo UserGroupRateRepository,
	userRPMCache UserRPMCache,
	billingCacheService *BillingCacheService,
	proxyProber ProxyExitInfoProber,
	proxyLatencyCache ProxyLatencyCache,
	authCacheInvalidator APIKeyAuthCacheInvalidator,
	entClient *dbent.Client,
	settingService *SettingService,
	affiliateService *AffiliateService,
	defaultSubAssigner DefaultSubscriptionAssigner,
	userSubRepo UserSubscriptionRepository,
	privacyClientFactory PrivacyClientFactory,
	runtimeBlocker *CompositeAccountRuntimeBlocker,
	channelCacheInvalidator ChannelCacheInvalidator,
	userPlatformQuotaRepo UserPlatformQuotaRepository,
) AdminService {
	admin := NewAdminService(
		userRepo,
		groupRepo,
		accountRepo,
		proxyRepo,
		apiKeyRepo,
		redeemCodeRepo,
		userGroupRateRepo,
		userRPMCache,
		billingCacheService,
		proxyProber,
		proxyLatencyCache,
		authCacheInvalidator,
		entClient,
		settingService,
		affiliateService,
		defaultSubAssigner,
		userSubRepo,
		privacyClientFactory,
		runtimeBlocker,
		channelCacheInvalidator,
	)
	admin.(*adminServiceImpl).userPlatformQuotaRepo = userPlatformQuotaRepo
	return admin
}

func SetAdminServiceRuntimeBlocker(adminService AdminService, runtimeBlocker AccountRuntimeBlocker) {
	if impl, ok := adminService.(*adminServiceImpl); ok {
		impl.runtimeBlocker = runtimeBlocker
	}
}

// User management implementations
func (s *adminServiceImpl) ListUsers(ctx context.Context, page, pageSize int, filters UserListFilters, sortBy, sortOrder string) ([]User, int64, error) {
	params := pagination.PaginationParams{Page: page, PageSize: pageSize, SortBy: sortBy, SortOrder: sortOrder}
	users, result, err := s.userRepo.ListWithFilters(ctx, params, filters)
	if err != nil {
		return nil, 0, err
	}
	if len(users) > 0 {
		userIDs := make([]int64, 0, len(users))
		for i := range users {
			userIDs = append(userIDs, users[i].ID)
		}
		lastUsedByUserID, latestErr := s.userRepo.GetLatestUsedAtByUserIDs(ctx, userIDs)
		if latestErr != nil {
			logger.LegacyPrintf("service.admin", "failed to load user last_used_at in batch: err=%v", latestErr)
		} else {
			for i := range users {
				users[i].LastUsedAt = lastUsedByUserID[users[i].ID]
			}
		}
	}
	// 批量加载用户专属分组倍率
	if s.userGroupRateRepo != nil && len(users) > 0 {
		if batchRepo, ok := s.userGroupRateRepo.(userGroupRateBatchReader); ok {
			userIDs := make([]int64, 0, len(users))
			for i := range users {
				userIDs = append(userIDs, users[i].ID)
			}
			ratesByUser, err := batchRepo.GetByUserIDs(ctx, userIDs)
			if err != nil {
				logger.LegacyPrintf("service.admin", "failed to load user group rates in batch: err=%v", err)
				s.loadUserGroupRatesOneByOne(ctx, users)
			} else {
				for i := range users {
					if rates, ok := ratesByUser[users[i].ID]; ok {
						users[i].GroupRates = rates
					}
				}
			}
		} else {
			s.loadUserGroupRatesOneByOne(ctx, users)
		}
	}
	return users, result.Total, nil
}

func (s *adminServiceImpl) loadUserGroupRatesOneByOne(ctx context.Context, users []User) {
	if s.userGroupRateRepo == nil {
		return
	}
	for i := range users {
		rates, err := s.userGroupRateRepo.GetByUserID(ctx, users[i].ID)
		if err != nil {
			logger.LegacyPrintf("service.admin", "failed to load user group rates: user_id=%d err=%v", users[i].ID, err)
			continue
		}
		users[i].GroupRates = rates
	}
}

func (s *adminServiceImpl) GetUser(ctx context.Context, id int64) (*User, error) {
	user, err := s.userRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	lastUsedAt, latestErr := s.userRepo.GetLatestUsedAtByUserID(ctx, id)
	if latestErr != nil {
		logger.LegacyPrintf("service.admin", "failed to load user last_used_at: user_id=%d err=%v", id, latestErr)
	} else {
		user.LastUsedAt = lastUsedAt
	}
	// 加载用户专属分组倍率
	if s.userGroupRateRepo != nil {
		rates, err := s.userGroupRateRepo.GetByUserID(ctx, id)
		if err != nil {
			logger.LegacyPrintf("service.admin", "failed to load user group rates: user_id=%d err=%v", id, err)
		} else {
			user.GroupRates = rates
		}
	}
	return user, nil
}

func (s *adminServiceImpl) GetUserIncludeDeleted(ctx context.Context, id int64) (*User, error) {
	user, err := s.userRepo.GetByIDIncludeDeleted(ctx, id)
	if err != nil {
		return nil, err
	}
	lastUsedAt, latestErr := s.userRepo.GetLatestUsedAtByUserID(ctx, id)
	if latestErr != nil {
		logger.LegacyPrintf("service.admin", "failed to load user last_used_at: user_id=%d err=%v", id, latestErr)
	} else {
		user.LastUsedAt = lastUsedAt
	}
	if s.userGroupRateRepo != nil {
		rates, err := s.userGroupRateRepo.GetByUserID(ctx, id)
		if err != nil {
			logger.LegacyPrintf("service.admin", "failed to load user group rates: user_id=%d err=%v", id, err)
		} else {
			user.GroupRates = rates
		}
	}
	return user, nil
}

func normalizeUserRole(role, fallback string) (string, error) {
	if role == "" {
		return fallback, nil
	}
	if role != RoleAdmin && role != RoleUser {
		return "", fmt.Errorf("invalid role: %q (must be %s or %s)", role, RoleAdmin, RoleUser)
	}
	return role, nil
}

func (s *adminServiceImpl) CreateUser(ctx context.Context, input *CreateUserInput) (*User, error) {
	role, err := normalizeUserRole(input.Role, RoleUser)
	if err != nil {
		return nil, err
	}

	user := &User{
		Email:                input.Email,
		Username:             input.Username,
		Notes:                input.Notes,
		Role:                 role,
		Balance:              input.Balance,
		Concurrency:          input.Concurrency,
		RPMLimit:             input.RPMLimit,
		Status:               StatusActive,
		AllowedGroups:        input.AllowedGroups,
		RestrictPublicGroups: input.RestrictPublicGroups,
	}
	if err := user.SetPassword(input.Password); err != nil {
		return nil, err
	}
	if err := s.userRepo.Create(ctx, user); err != nil {
		return nil, err
	}
	if user.Role == RoleAdmin {
		logger.LegacyPrintf("service.admin", "audit: admin user created actor_admin_id=%d target_user_id=%d",
			input.ActorAdminID, user.ID)
	}
	if s.settingService != nil && s.userPlatformQuotaRepo != nil {
		quotas, err := s.settingService.GetDefaultPlatformQuotas(ctx)
		if err == nil {
			records := make([]UserPlatformQuotaRecord, 0, len(quotas))
			for platform, quota := range quotas {
				if quota == nil || (quota.DailyLimitUSD == nil && quota.WeeklyLimitUSD == nil && quota.MonthlyLimitUSD == nil) {
					continue
				}
				records = append(records, UserPlatformQuotaRecord{
					UserID: user.ID, Platform: platform,
					DailyLimitUSD: quota.DailyLimitUSD, WeeklyLimitUSD: quota.WeeklyLimitUSD, MonthlyLimitUSD: quota.MonthlyLimitUSD,
				})
			}
			if len(records) != 0 {
				err = s.userPlatformQuotaRepo.BulkInsertInitial(ctx, records)
			}
		}
		if err != nil {
			logger.LegacyPrintf("service.admin", "default platform quota snapshot failed for user %d: %v", user.ID, err)
		}
	}
	s.assignDefaultSubscriptions(ctx, user.ID)
	return user, nil
}

func (s *adminServiceImpl) ensureNotLastAdmin(ctx context.Context) error {
	noSubs := false
	_, result, err := s.userRepo.ListWithFilters(ctx,
		pagination.PaginationParams{Page: 1, PageSize: 1},
		UserListFilters{Role: RoleAdmin, IncludeSubscriptions: &noSubs},
	)
	if err != nil {
		return fmt.Errorf("count admin users: %w", err)
	}
	if result == nil || result.Total <= 1 {
		return infraerrors.BadRequest("LAST_ADMIN_DEMOTE_FORBIDDEN", "cannot demote the last admin user")
	}
	return nil
}

func (s *adminServiceImpl) assignDefaultSubscriptions(ctx context.Context, userID int64) {
	if s.settingService == nil || s.defaultSubAssigner == nil || userID <= 0 {
		return
	}
	items := s.settingService.GetDefaultSubscriptions(ctx)
	for _, item := range items {
		if _, _, err := s.defaultSubAssigner.AssignOrExtendSubscription(ctx, &AssignSubscriptionInput{
			UserID:       userID,
			GroupID:      item.GroupID,
			ValidityDays: item.ValidityDays,
			Notes:        "auto assigned by default user subscriptions setting",
		}); err != nil {
			logger.LegacyPrintf("service.admin", "failed to assign default subscription: user_id=%d group_id=%d err=%v", userID, item.GroupID, err)
		}
	}
}

func (s *adminServiceImpl) UpdateUser(ctx context.Context, id int64, input *UpdateUserInput) (*User, error) {
	// 校验用户专属分组倍率：必须 > 0（nil 合法，表示清除专属倍率）
	if input.GroupRates != nil {
		for groupID, rate := range input.GroupRates {
			if rate != nil && *rate <= 0 {
				return nil, fmt.Errorf("rate_multiplier must be > 0 (group_id=%d)", groupID)
			}
		}
	}

	user, err := s.userRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	// Protect admin users: cannot disable admin accounts
	if user.Role == RoleAdmin && input.Status == "disabled" {
		return nil, infraerrors.BadRequest("ADMIN_DISABLE_FORBIDDEN", "cannot disable admin user; change the role to user first")
	}

	oldConcurrency := user.Concurrency
	oldStatus := user.Status
	oldRole := user.Role
	oldRPMLimit := user.RPMLimit
	oldRestrictPublicGroups := user.RestrictPublicGroups
	oldAllowedGroups := append([]int64(nil), user.AllowedGroups...)
	var fields UserUpdateFields

	if input.Email != "" {
		user.Email = input.Email
		fields.Email = true
	}
	if input.Password != "" {
		if err := user.SetPassword(input.Password); err != nil {
			return nil, err
		}
		fields.PasswordHash = true
	}

	if input.Username != nil {
		user.Username = *input.Username
		fields.Username = true
	}
	if input.Notes != nil {
		user.Notes = *input.Notes
		fields.Notes = true
	}

	if input.Status != "" {
		user.Status = input.Status
		fields.Status = true
	}

	if input.Role != "" {
		role, err := normalizeUserRole(input.Role, user.Role)
		if err != nil {
			return nil, err
		}
		if user.Role == RoleAdmin && role == RoleUser {
			if input.ActorAdminID > 0 && input.ActorAdminID == user.ID {
				return nil, errors.New("cannot demote yourself from admin")
			}
			if err := s.ensureNotLastAdmin(ctx); err != nil {
				return nil, err
			}
		}
		user.Role = role
		fields.Role = true
	}

	if input.Concurrency != nil {
		user.Concurrency = *input.Concurrency
		fields.Concurrency = true
	}

	if input.RPMLimit != nil {
		user.RPMLimit = *input.RPMLimit
		fields.RPMLimit = true
	}

	if input.AllowedGroups != nil {
		user.AllowedGroups = *input.AllowedGroups
		fields.AllowedGroups = true
	}
	if input.RestrictPublicGroups != nil {
		user.RestrictPublicGroups = *input.RestrictPublicGroups
		fields.RestrictPublicGroups = true
	}

	if err := s.userRepo.Update(ctx, user, fields); err != nil {
		return nil, err
	}

	if user.Role != oldRole {
		logger.LegacyPrintf("service.admin", "audit: user role changed actor_admin_id=%d target_user_id=%d old_role=%s new_role=%s",
			input.ActorAdminID, user.ID, oldRole, user.Role)
	}

	// 同步用户专属分组倍率
	if input.GroupRates != nil && s.userGroupRateRepo != nil {
		if err := s.userGroupRateRepo.SyncUserGroupRates(ctx, user.ID, input.GroupRates); err != nil {
			logger.LegacyPrintf("service.admin", "failed to sync user group rates: user_id=%d err=%v", user.ID, err)
		}
	}

	if s.authCacheInvalidator != nil {
		// RPMLimit 直接参与 billing_cache_service.checkRPM 的三级级联，
		// allowed_groups 参与 API Key 专属分组授权判断；不失效缓存会让修改在一个 L2 TTL 内失去效果。
		if user.Concurrency != oldConcurrency || user.Status != oldStatus || user.Role != oldRole || user.RPMLimit != oldRPMLimit || user.RestrictPublicGroups != oldRestrictPublicGroups || !sameInt64Set(user.AllowedGroups, oldAllowedGroups) {
			s.authCacheInvalidator.InvalidateAuthCacheByUserID(ctx, user.ID)
		}
	}

	concurrencyDiff := user.Concurrency - oldConcurrency
	if concurrencyDiff != 0 {
		code, err := GenerateRedeemCode()
		if err != nil {
			logger.LegacyPrintf("service.admin", "failed to generate adjustment redeem code: %v", err)
			return user, nil
		}
		adjustmentRecord := &RedeemCode{
			Code:   code,
			Type:   AdjustmentTypeAdminConcurrency,
			Value:  float64(concurrencyDiff),
			Status: StatusUsed,
			UsedBy: &user.ID,
		}
		now := time.Now()
		adjustmentRecord.UsedAt = &now
		if err := s.redeemCodeRepo.Create(ctx, adjustmentRecord); err != nil {
			logger.LegacyPrintf("service.admin", "failed to create concurrency adjustment redeem code: %v", err)
		}
	}

	return user, nil
}

func sameInt64Set(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	counts := make(map[int64]int, len(a))
	for _, v := range a {
		counts[v]++
	}
	for _, v := range b {
		if counts[v] == 0 {
			return false
		}
		counts[v]--
	}
	return true
}

func (s *adminServiceImpl) DeleteUser(ctx context.Context, id int64) error {
	// Protect admin users: cannot delete admin accounts
	user, err := s.userRepo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if user.Role == "admin" {
		return infraerrors.BadRequest("ADMIN_DELETE_FORBIDDEN", "cannot delete admin user; change the role to user first")
	}

	apiKeys, err := s.listUserAPIKeysForDeletion(ctx, id)
	if err != nil {
		return fmt.Errorf("list user api keys: %w", err)
	}

	if s.entClient != nil {
		tx, txErr := s.entClient.Tx(ctx)
		if txErr != nil {
			return fmt.Errorf("begin delete user transaction: %w", txErr)
		}
		defer func() { _ = tx.Rollback() }()

		opCtx := dbent.NewTxContext(ctx, tx)
		if err := s.deleteUserWithAPIKeys(opCtx, id, apiKeys); err != nil {
			logger.LegacyPrintf("service.admin", "delete user failed: user_id=%d err=%v", id, err)
			return err
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit delete user transaction: %w", err)
		}
	} else if err := s.deleteUserWithAPIKeys(ctx, id, apiKeys); err != nil {
		logger.LegacyPrintf("service.admin", "delete user failed: user_id=%d err=%v", id, err)
		return err
	}

	if s.authCacheInvalidator != nil {
		for i := range apiKeys {
			if key := strings.TrimSpace(apiKeys[i].Key); key != "" {
				s.authCacheInvalidator.InvalidateAuthCacheByKey(ctx, key)
			}
		}
		s.authCacheInvalidator.InvalidateAuthCacheByUserID(ctx, id)
	}
	return nil
}

func (s *adminServiceImpl) listUserAPIKeysForDeletion(ctx context.Context, userID int64) ([]APIKey, error) {
	if s == nil || s.apiKeyRepo == nil || userID <= 0 {
		return nil, nil
	}

	keys := make([]APIKey, 0)
	for page := 1; ; page++ {
		params := pagination.PaginationParams{
			Page:      page,
			PageSize:  1000,
			SortBy:    "id",
			SortOrder: "asc",
		}
		pageKeys, result, err := s.apiKeyRepo.ListByUserID(ctx, userID, params, APIKeyListFilters{})
		if err != nil {
			return nil, err
		}
		keys = append(keys, pageKeys...)
		if len(pageKeys) < params.Limit() || result == nil || int64(len(keys)) >= result.Total {
			break
		}
	}
	return keys, nil
}

func (s *adminServiceImpl) deleteUserWithAPIKeys(ctx context.Context, userID int64, apiKeys []APIKey) error {
	if s == nil || s.userRepo == nil {
		return errors.New("admin service is unavailable")
	}
	if s.apiKeyRepo != nil {
		for i := range apiKeys {
			if err := s.apiKeyRepo.Delete(ctx, apiKeys[i].ID); err != nil && !errors.Is(err, ErrAPIKeyNotFound) {
				return fmt.Errorf("delete user api key %d: %w", apiKeys[i].ID, err)
			}
		}
	}
	return s.userRepo.Delete(ctx, userID)
}

func (s *adminServiceImpl) BatchUpdateConcurrency(ctx context.Context, userIDs []int64, value int, mode string) (int, error) {
	cleaned := make([]int64, 0, len(userIDs))
	for _, uid := range userIDs {
		if uid > 0 {
			cleaned = append(cleaned, uid)
		}
	}
	if len(cleaned) == 0 {
		return 0, nil
	}

	var affected int
	var err error
	switch mode {
	case "set":
		affected, err = s.userRepo.BatchSetConcurrency(ctx, cleaned, value)
	case "add":
		affected, err = s.userRepo.BatchAddConcurrency(ctx, cleaned, value)
	default:
		return 0, errors.New("invalid mode: must be 'set' or 'add'")
	}
	if err != nil {
		return 0, err
	}

	if s.authCacheInvalidator != nil {
		for _, uid := range cleaned {
			s.authCacheInvalidator.InvalidateAuthCacheByUserID(ctx, uid)
		}
	}
	return affected, nil
}

type userBatchLimitRepository interface {
	BatchUpdateLimits(context.Context, []int64, *int, *int) (int, error)
}

func userBatchLimitRepositoryFrom(repo UserRepository) userBatchLimitRepository {
	limitRepo, _ := repo.(userBatchLimitRepository)
	return limitRepo
}

func (s *adminServiceImpl) BatchUpdateLimits(ctx context.Context, userIDs []int64, concurrency, rpmLimit *int) (int, error) {
	if concurrency == nil && rpmLimit == nil {
		return 0, errors.New("at least one of concurrency or rpm_limit is required")
	}
	if (concurrency != nil && *concurrency < 0) || (rpmLimit != nil && *rpmLimit < 0) {
		return 0, errors.New("limits must be greater than or equal to 0")
	}
	cleaned := make([]int64, 0, len(userIDs))
	seen := make(map[int64]struct{}, len(userIDs))
	for _, userID := range userIDs {
		if userID <= 0 {
			continue
		}
		if _, ok := seen[userID]; ok {
			continue
		}
		seen[userID] = struct{}{}
		cleaned = append(cleaned, userID)
	}
	if len(cleaned) == 0 {
		return 0, nil
	}
	if s.userLimitRepo == nil {
		return 0, errors.New("batch user limit repository is not configured")
	}
	affected, err := s.userLimitRepo.BatchUpdateLimits(ctx, cleaned, concurrency, rpmLimit)
	if err != nil {
		return 0, err
	}
	if s.authCacheInvalidator != nil {
		for _, userID := range cleaned {
			s.authCacheInvalidator.InvalidateAuthCacheByUserID(ctx, userID)
		}
	}
	return affected, nil
}

func (s *adminServiceImpl) UpdateUserBalance(ctx context.Context, userID int64, balance float64, operation string, notes string) (*User, error) {
	if operation != "set" && operation != "add" && operation != "subtract" {
		return nil, fmt.Errorf("unsupported balance operation: %q", operation)
	}
	// Read before the atomic mutation. A post-mutation read can fail after the
	// balance has already committed, making a retry apply the adjustment twice.
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	var change BalanceChange
	switch operation {
	case "set":
		change, err = s.userRepo.SetBalance(ctx, userID, balance)
	case "add":
		change, err = s.userRepo.AdjustBalance(ctx, userID, balance)
	case "subtract":
		change, err = s.userRepo.AdjustBalance(ctx, userID, -balance)
	}
	if errors.Is(err, ErrBalanceNegative) {
		return nil, fmt.Errorf("balance cannot be negative, current balance: %.2f, requested operation would result in: %.2f", change.Old, change.New)
	}
	if err != nil {
		return nil, err
	}
	user.Balance = change.New
	balanceDiff := change.New - change.Old
	if s.authCacheInvalidator != nil && balanceDiff != 0 {
		s.authCacheInvalidator.InvalidateAuthCacheByUserID(ctx, userID)
	}
	s.tryAccrueAffiliateRebateForAdminRecharge(ctx, userID, operation, balance)

	if s.billingCacheService != nil {
		go func() {
			cacheCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.billingCacheService.InvalidateUserBalance(cacheCtx, userID); err != nil {
				logger.LegacyPrintf("service.admin", "invalidate user balance cache failed: user_id=%d err=%v", userID, err)
			}
		}()
	}

	if balanceDiff != 0 {
		code, err := GenerateRedeemCode()
		if err != nil {
			logger.LegacyPrintf("service.admin", "failed to generate adjustment redeem code: %v", err)
			return user, nil
		}

		adjustmentRecord := &RedeemCode{
			Code:   code,
			Type:   AdjustmentTypeAdminBalance,
			Value:  balanceDiff,
			Status: StatusUsed,
			UsedBy: &user.ID,
			Notes:  notes,
		}
		now := time.Now()
		adjustmentRecord.UsedAt = &now

		if err := s.redeemCodeRepo.Create(ctx, adjustmentRecord); err != nil {
			logger.LegacyPrintf("service.admin", "failed to create balance adjustment redeem code: %v", err)
		}
	}

	return user, nil
}

func (s *adminServiceImpl) tryAccrueAffiliateRebateForAdminRecharge(ctx context.Context, userID int64, operation string, amount float64) {
	if operation != "add" || amount <= 0 || s.settingService == nil || s.affiliateService == nil {
		return
	}
	if !s.settingService.IsAffiliateAdminRechargeEnabled(ctx) {
		return
	}

	rebate, err := s.affiliateService.AccrueInviteRebate(ctx, userID, amount)
	if err != nil {
		logger.LegacyPrintf("service.admin", "affiliate rebate failed for admin recharge: user_id=%d amount=%.8f err=%v", userID, amount, err)
		return
	}
	if rebate > 0 {
		logger.LegacyPrintf("service.admin", "affiliate rebate accrued for admin recharge: user_id=%d amount=%.8f rebate=%.8f", userID, amount, rebate)
	}
}

func (s *adminServiceImpl) GetUserAPIKeys(ctx context.Context, userID int64, page, pageSize int, sortBy, sortOrder string) ([]APIKey, int64, error) {
	params := pagination.PaginationParams{Page: page, PageSize: pageSize, SortBy: sortBy, SortOrder: sortOrder}
	keys, result, err := s.apiKeyRepo.ListByUserID(ctx, userID, params, APIKeyListFilters{})
	if err != nil {
		return nil, 0, err
	}
	return keys, result.Total, nil
}

func (s *adminServiceImpl) GetUserRPMStatus(ctx context.Context, userID int64) (*UserRPMStatus, error) {
	if s.userRPMCache == nil {
		return nil, ErrRPMStatusUnavailable
	}

	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}

	userRPMUsed, err := s.userRPMCache.GetUserRPM(ctx, userID)
	if err != nil {
		logger.LegacyPrintf("service.admin", "failed to get user rpm: user_id=%d err=%v", userID, err)
	}

	keys, _, err := s.GetUserAPIKeys(ctx, userID, 1, 1000, "", "")
	if err != nil {
		return nil, err
	}

	groupIDSet := make(map[int64]struct{})
	for _, key := range keys {
		if key.GroupID != nil && *key.GroupID > 0 {
			groupIDSet[*key.GroupID] = struct{}{}
		}
	}

	groupIDs := make([]int64, 0, len(groupIDSet))
	for groupID := range groupIDSet {
		groupIDs = append(groupIDs, groupID)
	}
	sort.Slice(groupIDs, func(i, j int) bool { return groupIDs[i] < groupIDs[j] })

	var perGroup []UserGroupRPMStatus
	for _, groupID := range groupIDs {
		used, getErr := s.userRPMCache.GetUserGroupRPM(ctx, userID, groupID)
		if getErr != nil {
			logger.LegacyPrintf("service.admin", "failed to get user group rpm: user_id=%d group_id=%d err=%v", userID, groupID, getErr)
		}

		entry := UserGroupRPMStatus{
			GroupID: groupID,
			Used:    used,
		}

		if s.groupRepo != nil {
			if group, groupErr := s.groupRepo.GetByIDLite(ctx, groupID); groupErr == nil && group != nil {
				entry.GroupName = group.Name
				entry.Limit = group.RPMLimit
				entry.Source = "group"
			} else if groupErr != nil {
				logger.LegacyPrintf("service.admin", "failed to get group rpm status metadata: group_id=%d err=%v", groupID, groupErr)
			}
		}

		if s.userGroupRateRepo != nil {
			override, overrideErr := s.userGroupRateRepo.GetRPMOverrideByUserAndGroup(ctx, userID, groupID)
			if overrideErr != nil {
				logger.LegacyPrintf("service.admin", "failed to get rpm override: user_id=%d group_id=%d err=%v", userID, groupID, overrideErr)
			} else if override != nil {
				entry.Limit = *override
				entry.Source = "override"
			}
		}

		perGroup = append(perGroup, entry)
	}

	return &UserRPMStatus{
		UserRPMUsed:  userRPMUsed,
		UserRPMLimit: user.RPMLimit,
		PerGroup:     perGroup,
	}, nil
}

func (s *adminServiceImpl) GetUserUsageStats(ctx context.Context, userID int64, period string) (any, error) {
	// Return mock data for now
	return map[string]any{
		"period":          period,
		"total_requests":  0,
		"total_cost":      0.0,
		"total_tokens":    0,
		"avg_duration_ms": 0,
	}, nil
}

// GetUserBalanceHistory returns paginated balance/concurrency change records for a user.
func (s *adminServiceImpl) GetUserBalanceHistory(ctx context.Context, userID int64, page, pageSize int, codeType string) ([]RedeemCode, int64, float64, error) {
	params := pagination.PaginationParams{Page: page, PageSize: pageSize}
	if codeType == RedeemTypeAffiliateBalance {
		codes, total, err := s.listAffiliateBalanceHistory(ctx, userID, params)
		if err != nil {
			return nil, 0, 0, err
		}
		totalRecharged, err := s.redeemCodeRepo.SumPositiveBalanceByUser(ctx, userID)
		if err != nil {
			return nil, 0, 0, err
		}
		return codes, total, totalRecharged, nil
	}

	if codeType == "" {
		return s.getAllUserBalanceHistory(ctx, userID, params)
	}

	codes, result, err := s.redeemCodeRepo.ListByUserPaginated(ctx, userID, params, codeType)
	if err != nil {
		return nil, 0, 0, err
	}
	total := result.Total
	// Aggregate total recharged amount (only once, regardless of type filter)
	totalRecharged, err := s.redeemCodeRepo.SumPositiveBalanceByUser(ctx, userID)
	if err != nil {
		return nil, 0, 0, err
	}
	return codes, total, totalRecharged, nil
}

func (s *adminServiceImpl) getAllUserBalanceHistory(ctx context.Context, userID int64, params pagination.PaginationParams) ([]RedeemCode, int64, float64, error) {
	needed := params.Offset() + params.Limit()
	if needed < params.Limit() {
		needed = params.Limit()
	}

	redeemCodes, redeemTotal, err := s.listRedeemBalanceHistoryForMerge(ctx, userID, needed)
	if err != nil {
		return nil, 0, 0, err
	}
	affiliateCodes, affiliateTotal, err := s.listAffiliateBalanceHistoryForMerge(ctx, userID, needed)
	if err != nil {
		return nil, 0, 0, err
	}
	codes := mergeBalanceHistoryCodes(redeemCodes, affiliateCodes, params)

	totalRecharged, err := s.redeemCodeRepo.SumPositiveBalanceByUser(ctx, userID)
	if err != nil {
		return nil, 0, 0, err
	}
	return codes, redeemTotal + affiliateTotal, totalRecharged, nil
}

func (s *adminServiceImpl) listRedeemBalanceHistoryForMerge(ctx context.Context, userID int64, needed int) ([]RedeemCode, int64, error) {
	if needed <= 0 {
		return nil, 0, nil
	}

	var (
		out   []RedeemCode
		total int64
	)
	for page := 1; len(out) < needed; page++ {
		params := pagination.PaginationParams{Page: page, PageSize: 1000}
		codes, result, err := s.redeemCodeRepo.ListByUserPaginated(ctx, userID, params, "")
		if err != nil {
			return nil, 0, err
		}
		if result != nil {
			total = result.Total
		}
		out = append(out, codes...)
		if len(codes) < params.Limit() || int64(len(out)) >= total {
			break
		}
	}
	if len(out) > needed {
		out = out[:needed]
	}
	return out, total, nil
}

func (s *adminServiceImpl) listAffiliateBalanceHistoryForMerge(ctx context.Context, userID int64, needed int) ([]RedeemCode, int64, error) {
	if needed <= 0 {
		return nil, 0, nil
	}

	var (
		out   []RedeemCode
		total int64
	)
	for page := 1; len(out) < needed; page++ {
		params := pagination.PaginationParams{Page: page, PageSize: 1000}
		codes, currentTotal, err := s.listAffiliateBalanceHistory(ctx, userID, params)
		if err != nil {
			return nil, 0, err
		}
		total = currentTotal
		out = append(out, codes...)
		if len(codes) < params.Limit() || int64(len(out)) >= total {
			break
		}
	}
	if len(out) > needed {
		out = out[:needed]
	}
	return out, total, nil
}

func (s *adminServiceImpl) listAffiliateBalanceHistory(ctx context.Context, userID int64, params pagination.PaginationParams) ([]RedeemCode, int64, error) {
	if s == nil || s.entClient == nil || userID <= 0 {
		return nil, 0, nil
	}

	rows, err := s.entClient.QueryContext(ctx, `
SELECT id,
       amount::double precision,
       created_at
FROM user_affiliate_ledger
WHERE user_id = $1
  AND action = 'transfer'
ORDER BY created_at DESC, id DESC
OFFSET $2
LIMIT $3`, userID, params.Offset(), params.Limit())
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	codes := make([]RedeemCode, 0, params.Limit())
	for rows.Next() {
		var id int64
		var amount float64
		var createdAt time.Time
		if err := rows.Scan(&id, &amount, &createdAt); err != nil {
			return nil, 0, err
		}
		usedBy := userID
		usedAt := createdAt
		codes = append(codes, RedeemCode{
			ID:        -id,
			Code:      fmt.Sprintf("AFF-%d", id),
			Type:      RedeemTypeAffiliateBalance,
			Value:     amount,
			Status:    StatusUsed,
			UsedBy:    &usedBy,
			UsedAt:    &usedAt,
			CreatedAt: createdAt,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	total, err := countAffiliateBalanceHistory(ctx, s.entClient, userID)
	if err != nil {
		return nil, 0, err
	}
	return codes, total, nil
}

func countAffiliateBalanceHistory(ctx context.Context, client *dbent.Client, userID int64) (int64, error) {
	rows, err := client.QueryContext(ctx, `
SELECT COUNT(*)
FROM user_affiliate_ledger
WHERE user_id = $1
  AND action = 'transfer'`, userID)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()

	var total sql.NullInt64
	if rows.Next() {
		if err := rows.Scan(&total); err != nil {
			return 0, err
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if !total.Valid {
		return 0, nil
	}
	return total.Int64, nil
}

func mergeBalanceHistoryCodes(redeemCodes, affiliateCodes []RedeemCode, params pagination.PaginationParams) []RedeemCode {
	combined := append(append([]RedeemCode{}, redeemCodes...), affiliateCodes...)
	sort.SliceStable(combined, func(i, j int) bool {
		return redeemCodeHistoryTime(combined[i]).After(redeemCodeHistoryTime(combined[j]))
	})
	offset := params.Offset()
	if offset >= len(combined) {
		return []RedeemCode{}
	}
	end := offset + params.Limit()
	if end > len(combined) {
		end = len(combined)
	}
	return combined[offset:end]
}

func redeemCodeHistoryTime(code RedeemCode) time.Time {
	if code.UsedAt != nil {
		return *code.UsedAt
	}
	return code.CreatedAt
}

func (s *adminServiceImpl) BindUserAuthIdentity(ctx context.Context, userID int64, input AdminBindAuthIdentityInput) (*AdminBoundAuthIdentity, error) {
	if userID <= 0 {
		return nil, infraerrors.BadRequest("INVALID_INPUT", "user_id must be greater than 0")
	}
	if s == nil || s.entClient == nil || s.userRepo == nil {
		return nil, infraerrors.InternalServer("ADMIN_AUTH_IDENTITY_BIND_UNAVAILABLE", "auth identity binding service is unavailable")
	}
	if _, err := s.userRepo.GetByID(ctx, userID); err != nil {
		return nil, err
	}

	providerType := normalizeAdminAuthIdentityProviderType(input.ProviderType)
	providerKey := strings.TrimSpace(input.ProviderKey)
	providerSubject := strings.TrimSpace(input.ProviderSubject)
	if providerType == "" {
		return nil, infraerrors.BadRequest("INVALID_INPUT", "provider_type must be one of email, linuxdo, oidc, wechat, or dingtalk")
	}
	if providerKey == "" || providerSubject == "" {
		return nil, infraerrors.BadRequest("INVALID_INPUT", "provider_type, provider_key, and provider_subject are required")
	}
	canonicalProviderKey := canonicalAdminAuthIdentityProviderKey(providerType, "", providerKey)
	compatibleProviderKeys := compatibleAdminAuthIdentityProviderKeys(providerType, providerKey)

	var issuer *string
	if input.Issuer != nil {
		trimmed := strings.TrimSpace(*input.Issuer)
		if trimmed != "" {
			issuer = &trimmed
		}
	}

	channelInput := normalizeAdminBindChannelInput(input.Channel)
	if input.Channel != nil && channelInput == nil {
		return nil, infraerrors.BadRequest("INVALID_INPUT", "channel, channel_app_id, and channel_subject are required when channel binding is provided")
	}

	verifiedAt := time.Now().UTC()
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return nil, infraerrors.InternalServer("ADMIN_AUTH_IDENTITY_BIND_TX_FAILED", "failed to start auth identity bind transaction").WithCause(err)
	}
	defer func() { _ = tx.Rollback() }()

	identityRecords, err := tx.AuthIdentity.Query().
		Where(
			authidentity.ProviderTypeEQ(providerType),
			authidentity.ProviderKeyIn(compatibleProviderKeys...),
			authidentity.ProviderSubjectEQ(providerSubject),
		).
		All(ctx)
	if err != nil {
		return nil, infraerrors.InternalServer("ADMIN_AUTH_IDENTITY_BIND_LOOKUP_FAILED", "failed to inspect auth identity ownership").WithCause(err)
	}
	if hasAdminAuthIdentityOwnershipConflict(identityRecords, userID) {
		return nil, infraerrors.Conflict("AUTH_IDENTITY_OWNERSHIP_CONFLICT", "auth identity already belongs to another user")
	}
	identity := selectOwnedAdminAuthIdentity(identityRecords, userID)

	if identity == nil {
		create := tx.AuthIdentity.Create().
			SetUserID(userID).
			SetProviderType(providerType).
			SetProviderKey(canonicalProviderKey).
			SetProviderSubject(providerSubject).
			SetVerifiedAt(verifiedAt)
		if issuer != nil {
			create = create.SetIssuer(*issuer)
		}
		if input.Metadata != nil {
			create = create.SetMetadata(cloneAdminAuthIdentityMetadata(input.Metadata))
		}
		identity, err = create.Save(ctx)
		if err != nil {
			return nil, infraerrors.InternalServer("ADMIN_AUTH_IDENTITY_BIND_SAVE_FAILED", "failed to save auth identity").WithCause(err)
		}
	} else {
		update := tx.AuthIdentity.UpdateOneID(identity.ID).
			SetVerifiedAt(verifiedAt).
			SetProviderKey(canonicalProviderKey)
		if issuer != nil {
			update = update.SetIssuer(*issuer)
		}
		if input.Metadata != nil {
			update = update.SetMetadata(cloneAdminAuthIdentityMetadata(input.Metadata))
		}
		identity, err = update.Save(ctx)
		if err != nil {
			return nil, infraerrors.InternalServer("ADMIN_AUTH_IDENTITY_BIND_SAVE_FAILED", "failed to save auth identity").WithCause(err)
		}
	}

	var channel *dbent.AuthIdentityChannel
	if channelInput != nil {
		channelRecords, err := tx.AuthIdentityChannel.Query().
			Where(
				authidentitychannel.ProviderTypeEQ(providerType),
				authidentitychannel.ProviderKeyIn(compatibleProviderKeys...),
				authidentitychannel.ChannelEQ(channelInput.Channel),
				authidentitychannel.ChannelAppIDEQ(channelInput.ChannelAppID),
				authidentitychannel.ChannelSubjectEQ(channelInput.ChannelSubject),
			).
			WithIdentity().
			All(ctx)
		if err != nil {
			return nil, infraerrors.InternalServer("ADMIN_AUTH_IDENTITY_CHANNEL_LOOKUP_FAILED", "failed to inspect auth identity channel ownership").WithCause(err)
		}
		if hasAdminAuthIdentityChannelOwnershipConflict(channelRecords, userID) {
			return nil, infraerrors.Conflict("AUTH_IDENTITY_CHANNEL_OWNERSHIP_CONFLICT", "auth identity channel already belongs to another user")
		}
		channel = selectOwnedAdminAuthIdentityChannel(channelRecords, userID)
		if channel == nil {
			create := tx.AuthIdentityChannel.Create().
				SetIdentityID(identity.ID).
				SetProviderType(providerType).
				SetProviderKey(canonicalProviderKey).
				SetChannel(channelInput.Channel).
				SetChannelAppID(channelInput.ChannelAppID).
				SetChannelSubject(channelInput.ChannelSubject)
			if channelInput.Metadata != nil {
				create = create.SetMetadata(cloneAdminAuthIdentityMetadata(channelInput.Metadata))
			}
			channel, err = create.Save(ctx)
			if err != nil {
				return nil, infraerrors.InternalServer("ADMIN_AUTH_IDENTITY_CHANNEL_SAVE_FAILED", "failed to save auth identity channel").WithCause(err)
			}
		} else {
			update := tx.AuthIdentityChannel.UpdateOneID(channel.ID).
				SetIdentityID(identity.ID).
				SetProviderKey(canonicalProviderKey)
			if channelInput.Metadata != nil {
				update = update.SetMetadata(cloneAdminAuthIdentityMetadata(channelInput.Metadata))
			}
			channel, err = update.Save(ctx)
			if err != nil {
				return nil, infraerrors.InternalServer("ADMIN_AUTH_IDENTITY_CHANNEL_SAVE_FAILED", "failed to save auth identity channel").WithCause(err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, infraerrors.InternalServer("ADMIN_AUTH_IDENTITY_BIND_COMMIT_FAILED", "failed to commit auth identity bind").WithCause(err)
	}
	return buildAdminBoundAuthIdentity(identity, channel), nil
}

func compatibleAdminAuthIdentityProviderKeys(providerType, providerKey string) []string {
	providerType = strings.TrimSpace(strings.ToLower(providerType))
	providerKey = strings.TrimSpace(providerKey)
	if providerKey == "" {
		return []string{providerKey}
	}
	if providerType != "wechat" {
		return []string{providerKey}
	}

	keys := []string{providerKey}
	if !strings.EqualFold(providerKey, "wechat-main") {
		keys = append(keys, "wechat-main")
	}
	if !strings.EqualFold(providerKey, "wechat") {
		keys = append(keys, "wechat")
	}
	return keys
}

func canonicalAdminAuthIdentityProviderKey(providerType, existingKey, requestedKey string) string {
	providerType = strings.TrimSpace(strings.ToLower(providerType))
	existingKey = strings.TrimSpace(existingKey)
	requestedKey = strings.TrimSpace(requestedKey)
	if providerType != "wechat" {
		if requestedKey != "" {
			return requestedKey
		}
		return existingKey
	}
	if strings.EqualFold(existingKey, "wechat") || strings.EqualFold(existingKey, "wechat-main") || strings.EqualFold(requestedKey, "wechat-main") {
		return "wechat-main"
	}
	if requestedKey != "" {
		return requestedKey
	}
	return existingKey
}

func adminAuthIdentityProviderKeyRank(providerType, providerKey string) int {
	providerType = strings.TrimSpace(strings.ToLower(providerType))
	providerKey = strings.TrimSpace(providerKey)
	if providerType != "wechat" {
		return 0
	}
	switch {
	case strings.EqualFold(providerKey, "wechat-main"):
		return 0
	case strings.EqualFold(providerKey, "wechat"):
		return 2
	default:
		return 1
	}
}

func selectOwnedAdminAuthIdentity(records []*dbent.AuthIdentity, userID int64) *dbent.AuthIdentity {
	var selected *dbent.AuthIdentity
	for _, record := range records {
		if record.UserID != userID {
			continue
		}
		if selected == nil || adminAuthIdentityProviderKeyRank(record.ProviderType, record.ProviderKey) < adminAuthIdentityProviderKeyRank(selected.ProviderType, selected.ProviderKey) {
			selected = record
		}
	}
	return selected
}

func hasAdminAuthIdentityOwnershipConflict(records []*dbent.AuthIdentity, userID int64) bool {
	for _, record := range records {
		if record.UserID != userID {
			return true
		}
	}
	return false
}

func selectOwnedAdminAuthIdentityChannel(records []*dbent.AuthIdentityChannel, userID int64) *dbent.AuthIdentityChannel {
	var selected *dbent.AuthIdentityChannel
	for _, record := range records {
		if record.Edges.Identity == nil || record.Edges.Identity.UserID != userID {
			continue
		}
		if selected == nil || adminAuthIdentityProviderKeyRank(record.ProviderType, record.ProviderKey) < adminAuthIdentityProviderKeyRank(selected.ProviderType, selected.ProviderKey) {
			selected = record
		}
	}
	return selected
}

func hasAdminAuthIdentityChannelOwnershipConflict(records []*dbent.AuthIdentityChannel, userID int64) bool {
	for _, record := range records {
		if record.Edges.Identity != nil && record.Edges.Identity.UserID != userID {
			return true
		}
	}
	return false
}

func normalizeAdminBindChannelInput(input *AdminBindAuthIdentityChannelInput) *AdminBindAuthIdentityChannelInput {
	if input == nil {
		return nil
	}
	channel := &AdminBindAuthIdentityChannelInput{
		Channel:        strings.TrimSpace(input.Channel),
		ChannelAppID:   strings.TrimSpace(input.ChannelAppID),
		ChannelSubject: strings.TrimSpace(input.ChannelSubject),
		Metadata:       cloneAdminAuthIdentityMetadata(input.Metadata),
	}
	if channel.Channel == "" || channel.ChannelAppID == "" || channel.ChannelSubject == "" {
		return nil
	}
	return channel
}

func normalizeAdminAuthIdentityProviderType(input string) string {
	switch strings.ToLower(strings.TrimSpace(input)) {
	case "email":
		return "email"
	case "linuxdo":
		return "linuxdo"
	case "oidc":
		return "oidc"
	case "wechat":
		return "wechat"
	case "dingtalk":
		return "dingtalk"
	default:
		return ""
	}
}

func buildAdminBoundAuthIdentity(identity *dbent.AuthIdentity, channel *dbent.AuthIdentityChannel) *AdminBoundAuthIdentity {
	if identity == nil {
		return nil
	}
	result := &AdminBoundAuthIdentity{
		UserID:          identity.UserID,
		ProviderType:    strings.TrimSpace(identity.ProviderType),
		ProviderKey:     strings.TrimSpace(identity.ProviderKey),
		ProviderSubject: strings.TrimSpace(identity.ProviderSubject),
		VerifiedAt:      identity.VerifiedAt,
		Issuer:          identity.Issuer,
		Metadata:        cloneAdminAuthIdentityMetadata(identity.Metadata),
		CreatedAt:       identity.CreatedAt,
		UpdatedAt:       identity.UpdatedAt,
	}
	if channel != nil {
		result.Channel = &AdminBoundAuthIdentityChannel{
			Channel:        strings.TrimSpace(channel.Channel),
			ChannelAppID:   strings.TrimSpace(channel.ChannelAppID),
			ChannelSubject: strings.TrimSpace(channel.ChannelSubject),
			Metadata:       cloneAdminAuthIdentityMetadata(channel.Metadata),
			CreatedAt:      channel.CreatedAt,
			UpdatedAt:      channel.UpdatedAt,
		}
	}
	return result
}

func cloneAdminAuthIdentityMetadata(input map[string]any) map[string]any {
	if input == nil {
		return nil
	}
	if len(input) == 0 {
		return map[string]any{}
	}
	data, err := json.Marshal(input)
	if err != nil {
		out := make(map[string]any, len(input))
		for key, value := range input {
			out[key] = value
		}
		return out
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		out = make(map[string]any, len(input))
		for key, value := range input {
			out[key] = value
		}
	}
	return out
}

// Group management implementations
func (s *adminServiceImpl) ListGroups(ctx context.Context, page, pageSize int, platform, status, search string, isExclusive *bool, sortBy, sortOrder string) ([]Group, int64, error) {
	params := pagination.PaginationParams{Page: page, PageSize: pageSize, SortBy: sortBy, SortOrder: sortOrder}
	groups, result, err := s.groupRepo.ListWithFilters(ctx, params, platform, status, search, isExclusive)
	if err != nil {
		return nil, 0, err
	}
	return groups, result.Total, nil
}

func (s *adminServiceImpl) GetAllGroups(ctx context.Context) ([]Group, error) {
	return s.groupRepo.ListActive(ctx)
}

func (s *adminServiceImpl) GetAllGroupsByPlatform(ctx context.Context, platform string) ([]Group, error) {
	return s.groupRepo.ListActiveByPlatform(ctx, platform)
}

func (s *adminServiceImpl) GetGroup(ctx context.Context, id int64) (*Group, error) {
	return s.groupRepo.GetByID(ctx, id)
}

func (s *adminServiceImpl) GetGroupModelsListCandidates(ctx context.Context, id int64, platform string) ([]string, error) {
	platform = strings.TrimSpace(platform)
	if id > 0 {
		group, err := s.groupRepo.GetByIDLite(ctx, id)
		if err != nil {
			return nil, err
		}
		if platform == "" {
			platform = group.Platform
		}
	}
	if platform == "" {
		platform = PlatformAnthropic
	}

	candidates := defaultModelsListCandidateIDs(platform)
	if id <= 0 || s.accountRepo == nil {
		return candidates, nil
	}

	accounts, err := s.accountRepo.ListSchedulableByGroupID(ctx, id)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{}, len(candidates))
	for _, model := range candidates {
		seen[model] = struct{}{}
	}
	for _, acc := range accounts {
		if acc.Platform != platform {
			continue
		}
		for model := range acc.GetModelMapping() {
			model = strings.TrimSpace(model)
			if model == "" {
				continue
			}
			if _, ok := seen[model]; ok {
				continue
			}
			seen[model] = struct{}{}
			candidates = append(candidates, model)
		}
	}
	return candidates, nil
}

func defaultModelsListCandidateIDs(platform string) []string {
	switch platform {
	case PlatformTypeSafe:
		return []string{"jev-latest"}
	case PlatformOpenAI:
		return openai.DefaultModelIDs()
	case PlatformGemini:
		ids := make([]string, 0, len(geminicli.DefaultModels))
		for _, model := range geminicli.DefaultModels {
			ids = append(ids, model.ID)
		}
		return ids
	case PlatformAntigravity:
		models := antigravity.DefaultModels()
		ids := make([]string, 0, len(models))
		for _, model := range models {
			ids = append(ids, model.ID)
		}
		return ids
	default:
		ids := make([]string, 0, len(claude.DefaultModels))
		for _, model := range claude.DefaultModels {
			ids = append(ids, model.ID)
		}
		return ids
	}
}

func validOptionalGuardBound(value *float64) bool {
	return value == nil || (*value >= 0 && !math.IsNaN(*value) && !math.IsInf(*value, 0))
}

func guardBoundsInvalid(min, max *float64) bool {
	return min != nil && max != nil && *min >= *max
}

func (s *adminServiceImpl) CreateGroup(ctx context.Context, input *CreateGroupInput) (*Group, error) {
	normalizedI18n, i18nErr := normalizeGroupI18n(input.I18n)
	if i18nErr != nil {
		return nil, infraerrors.BadRequest("INVALID_GROUP_I18N", i18nErr.Error())
	}
	if input.RateMultiplier <= 0 {
		return nil, errors.New("rate_multiplier must be > 0")
	}
	adaptiveTTFTSwitchEnabled := true
	if input.AdaptiveTTFTSwitchEnabled != nil {
		adaptiveTTFTSwitchEnabled = *input.AdaptiveTTFTSwitchEnabled
	}
	adaptiveTTFTSwitchThresholdSeconds := DefaultAdaptiveTTFTSwitchThresholdSeconds
	if input.AdaptiveTTFTSwitchThresholdSeconds != nil {
		if *input.AdaptiveTTFTSwitchThresholdSeconds < MinAdaptiveTTFTSwitchThresholdSeconds || *input.AdaptiveTTFTSwitchThresholdSeconds > MaxAdaptiveTTFTSwitchThresholdSeconds {
			return nil, infraerrors.BadRequest("INVALID_ADAPTIVE_TTFT_SWITCH_THRESHOLD", "adaptive_ttft_switch_threshold_seconds must be between 1 and 3600")
		}
		adaptiveTTFTSwitchThresholdSeconds = *input.AdaptiveTTFTSwitchThresholdSeconds
	}
	adaptiveHealthSampleFreshnessMinutes := DefaultAdaptiveHealthSampleFreshnessMinutes
	if input.AdaptiveHealthSampleFreshnessMinutes != nil {
		if *input.AdaptiveHealthSampleFreshnessMinutes < MinAdaptiveHealthSampleFreshnessMinutes || *input.AdaptiveHealthSampleFreshnessMinutes > MaxAdaptiveHealthSampleFreshnessMinutes {
			return nil, infraerrors.BadRequest("INVALID_ADAPTIVE_HEALTH_SAMPLE_FRESHNESS", "adaptive_health_sample_freshness_minutes must be between 1 and 120")
		}
		adaptiveHealthSampleFreshnessMinutes = *input.AdaptiveHealthSampleFreshnessMinutes
	}

	platform := input.Platform
	if platform == "" {
		platform = PlatformAnthropic
	}
	if input.ImageCountBilling && (!input.AllowImageGeneration || (platform != PlatformOpenAI && platform != PlatformComposite)) {
		return nil, infraerrors.BadRequest("IMAGE_COUNT_BILLING_INVALID", "Per-image billing requires an OpenAI or composite group with image generation enabled")
	}
	modelPricing, err := normalizeGroupModelPricing(platform, input.ModelPricing)
	if err != nil {
		return nil, err
	}
	guardLimit := input.UpstreamBillingGuardMaxMultiplier
	guardMin := input.UpstreamBillingGuardMinMultiplier
	if guardLimit != nil || guardMin != nil {
		if !IsUpstreamBillingProbeIdentity(platform, AccountTypeAPIKey) {
			return nil, infraerrors.BadRequest(
				"UPSTREAM_BILLING_GUARD_GROUP_PLATFORM_UNSUPPORTED",
				"upstream billing guard is only supported for API-key billing probe platforms",
			)
		}
		if !validOptionalGuardBound(guardMin) || !validOptionalGuardBound(guardLimit) || guardBoundsInvalid(guardMin, guardLimit) {
			return nil, infraerrors.BadRequest(
				"INVALID_UPSTREAM_BILLING_GUARD_GROUP_MULTIPLIER",
				"upstream billing guard bounds must be finite numbers >= 0 with min < max",
			)
		}
	}

	subscriptionType := input.SubscriptionType
	if subscriptionType == "" {
		subscriptionType = SubscriptionTypeStandard
	}

	// 限额字段：nil/负数 表示"无限制"，0 表示"不允许用量"，正数表示具体限额
	dailyLimit := normalizeLimit(input.DailyLimitUSD)
	weeklyLimit := normalizeLimit(input.WeeklyLimitUSD)
	monthlyLimit := normalizeLimit(input.MonthlyLimitUSD)

	// 图片价格：负数表示清除（使用默认价格），0 保留（表示免费）
	imagePrice1K := normalizePrice(input.ImagePrice1K)
	imagePrice2K := normalizePrice(input.ImagePrice2K)
	imagePrice4K := normalizePrice(input.ImagePrice4K)
	imagePrice8K := normalizePrice(input.ImagePrice8K)
	videoPrice480P := normalizePrice(input.VideoPrice480P)
	videoPrice720P := normalizePrice(input.VideoPrice720P)
	videoPrice1080P := normalizePrice(input.VideoPrice1080P)
	webSearchPricePerCall := normalizePrice(input.WebSearchPricePerCall)
	searchPricePer1K := normalizePrice(input.SearchPricePer1K)
	audioRealtimePricePerMin := normalizePrice(input.AudioRealtimePricePerMin)
	audioTTSPricePerMillionChars := normalizePrice(input.AudioTTSPricePerMillionChars)
	audioSTTPricePerHour := normalizePrice(input.AudioSTTPricePerHour)
	imageRateMultiplier := 1.0
	if input.ImageRateMultiplier != nil {
		if *input.ImageRateMultiplier < 0 {
			return nil, errors.New("image_rate_multiplier must be >= 0")
		}
		imageRateMultiplier = *input.ImageRateMultiplier
	}
	videoRateMultiplier := 1.0
	if input.VideoRateMultiplier != nil {
		if *input.VideoRateMultiplier < 0 {
			return nil, errors.New("video_rate_multiplier must be >= 0")
		}
		videoRateMultiplier = *input.VideoRateMultiplier
	}
	batchImageDiscountMultiplier := defaultBatchImageDiscountMultiplier
	if input.BatchImageDiscountMultiplier != nil {
		if *input.BatchImageDiscountMultiplier < 0 {
			return nil, errors.New("batch_image_discount_multiplier must be >= 0")
		}
		batchImageDiscountMultiplier = *input.BatchImageDiscountMultiplier
	}
	batchImageHoldMultiplier := defaultBatchImageHoldMultiplier
	if input.BatchImageHoldMultiplier != nil {
		if *input.BatchImageHoldMultiplier < 0 {
			return nil, errors.New("batch_image_hold_multiplier must be >= 0")
		}
		batchImageHoldMultiplier = *input.BatchImageHoldMultiplier
	}
	peakRateMultiplier := 1.0
	if input.PeakRateMultiplier != nil {
		peakRateMultiplier = *input.PeakRateMultiplier
	}
	peakRateEnabled, peakStart, peakEnd, peakRateMultiplier := NormalizePeakRateConfig(
		subscriptionType,
		input.PeakRateEnabled,
		input.PeakStart,
		input.PeakEnd,
		peakRateMultiplier,
	)
	if err := ValidatePeakRateConfig(subscriptionType, peakRateEnabled, peakStart, peakEnd, peakRateMultiplier); err != nil {
		return nil, infraerrors.BadRequest("VALIDATION_ERROR", err.Error())
	}
	// 校验降级分组
	if input.FallbackGroupID != nil {
		if err := s.validateFallbackGroup(ctx, 0, *input.FallbackGroupID); err != nil {
			return nil, err
		}
	}
	fallbackOnInvalidRequest := input.FallbackGroupIDOnInvalidRequest
	if fallbackOnInvalidRequest != nil && *fallbackOnInvalidRequest <= 0 {
		fallbackOnInvalidRequest = nil
	}
	// 校验无效请求兜底分组
	if fallbackOnInvalidRequest != nil {
		if err := s.validateFallbackGroupOnInvalidRequest(ctx, 0, platform, subscriptionType, *fallbackOnInvalidRequest); err != nil {
			return nil, err
		}
	}

	// MCPXMLInject：默认为 true，仅当显式传入 false 时关闭
	mcpXMLInject := true
	if input.MCPXMLInject != nil {
		mcpXMLInject = *input.MCPXMLInject
	}

	// 如果指定了复制账号的源分组，先获取账号 ID 列表
	var accountIDsToCopy []int64
	if len(input.CopyAccountsFromGroupIDs) > 0 {
		// 去重源分组 IDs
		seen := make(map[int64]struct{})
		uniqueSourceGroupIDs := make([]int64, 0, len(input.CopyAccountsFromGroupIDs))
		for _, srcGroupID := range input.CopyAccountsFromGroupIDs {
			if _, exists := seen[srcGroupID]; !exists {
				seen[srcGroupID] = struct{}{}
				uniqueSourceGroupIDs = append(uniqueSourceGroupIDs, srcGroupID)
			}
		}

		// 校验源分组的平台是否与新分组一致
		for _, srcGroupID := range uniqueSourceGroupIDs {
			srcGroup, err := s.groupRepo.GetByIDLite(ctx, srcGroupID)
			if err != nil {
				return nil, fmt.Errorf("source group %d not found: %w", srcGroupID, err)
			}
			if srcGroup.Platform != platform {
				return nil, fmt.Errorf("source group %d platform mismatch: expected %s, got %s", srcGroupID, platform, srcGroup.Platform)
			}
		}

		// 获取所有源分组的账号（去重）
		var err error
		accountIDsToCopy, err = s.groupRepo.GetAccountIDsByGroupIDs(ctx, uniqueSourceGroupIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to get accounts from source groups: %w", err)
		}
	}

	maxReasoningEffort, err := normalizeMaxReasoningEffortForPlatform(platform, input.MaxReasoningEffort)
	if err != nil {
		return nil, infraerrors.Newf(http.StatusBadRequest, "INVALID_MAX_REASONING_EFFORT", "%v", err)
	}
	reasoningEffortMappings, err := NormalizeReasoningEffortMappings(platform, input.ReasoningEffortMappings)
	if err != nil {
		return nil, infraerrors.Newf(http.StatusBadRequest, "INVALID_REASONING_EFFORT_MAPPING", "%v", err)
	}
	codexManifestConfig := normalizeCodexModelsManifestConfig(platform, input.CodexModelsManifestConfig)
	if err := validatePinnedCodexModelsManifestConfig(codexManifestConfig); err != nil {
		return nil, infraerrors.Newf(http.StatusBadRequest, "INVALID_CODEX_MODELS_MANIFEST_CONFIG", "%v", err)
	}

	longContextPricingEnabled := true
	if input.LongContextPricingEnabled != nil {
		longContextPricingEnabled = *input.LongContextPricingEnabled
	}
	group := &Group{
		I18n:                                 normalizedI18n,
		Name:                                 input.Name,
		Description:                          input.Description,
		Platform:                             platform,
		RateMultiplier:                       input.RateMultiplier,
		UpstreamBillingGuardMaxMultiplier:    guardLimit,
		UpstreamBillingGuardMinMultiplier:    guardMin,
		IsExclusive:                          input.IsExclusive,
		Status:                               StatusActive,
		SubscriptionType:                     subscriptionType,
		DailyLimitUSD:                        dailyLimit,
		WeeklyLimitUSD:                       weeklyLimit,
		MonthlyLimitUSD:                      monthlyLimit,
		AllowImageGeneration:                 input.AllowImageGeneration,
		ImageCountBilling:                    input.ImageCountBilling,
		AllowBatchImageGeneration:            input.AllowBatchImageGeneration,
		ImageRateIndependent:                 input.ImageRateIndependent,
		ImageRateMultiplier:                  imageRateMultiplier,
		PeakRateEnabled:                      peakRateEnabled,
		PeakStart:                            peakStart,
		PeakEnd:                              peakEnd,
		PeakRateMultiplier:                   peakRateMultiplier,
		ImagePrice1K:                         imagePrice1K,
		ImagePrice2K:                         imagePrice2K,
		ImagePrice4K:                         imagePrice4K,
		ImagePrice8K:                         imagePrice8K,
		BatchImageDiscountMultiplier:         batchImageDiscountMultiplier,
		BatchImageHoldMultiplier:             batchImageHoldMultiplier,
		VideoRateIndependent:                 input.VideoRateIndependent,
		VideoRateMultiplier:                  videoRateMultiplier,
		VideoPrice480P:                       videoPrice480P,
		VideoPrice720P:                       videoPrice720P,
		VideoPrice1080P:                      videoPrice1080P,
		VideoModelPrices:                     NormalizeVideoModelPrices(input.VideoModelPrices),
		WebSearchPricePerCall:                webSearchPricePerCall,
		SearchPricePer1K:                     searchPricePer1K,
		AudioRealtimePricePerMin:             audioRealtimePricePerMin,
		AudioTTSPricePerMillionChars:         audioTTSPricePerMillionChars,
		AudioSTTPricePerHour:                 audioSTTPricePerHour,
		LongContextPricingEnabled:            longContextPricingEnabled,
		ModelPricing:                         modelPricing,
		ClaudeCodeOnly:                       input.ClaudeCodeOnly,
		FallbackGroupID:                      input.FallbackGroupID,
		FallbackGroupIDOnInvalidRequest:      fallbackOnInvalidRequest,
		ModelRouting:                         input.ModelRouting,
		MCPXMLInject:                         mcpXMLInject,
		SupportedModelScopes:                 input.SupportedModelScopes,
		AllowMessagesDispatch:                input.AllowMessagesDispatch,
		AllowLive:                            input.AllowLive,
		EdgeProtectionEnabled:                input.EdgeProtectionEnabled,
		RequireOAuthOnly:                     input.RequireOAuthOnly,
		RequirePrivacySet:                    input.RequirePrivacySet,
		DefaultMappedModel:                   input.DefaultMappedModel,
		MessagesDispatchModelConfig:          normalizeOpenAIMessagesDispatchModelConfig(input.MessagesDispatchModelConfig),
		ModelsListConfig:                     normalizeGroupModelsListConfig(input.ModelsListConfig),
		CodexModelsManifestConfig:            codexManifestConfig,
		StrictModelPriorityOnModelMismatch:   input.StrictModelPriorityOnModelMismatch,
		AccountSchedulingStrategy:            NormalizeAccountSchedulingStrategy(input.AccountSchedulingStrategy),
		AdaptiveTTFTSwitchEnabled:            adaptiveTTFTSwitchEnabled,
		AdaptiveTTFTSwitchThresholdSeconds:   adaptiveTTFTSwitchThresholdSeconds,
		AdaptiveHealthSampleFreshnessMinutes: adaptiveHealthSampleFreshnessMinutes,
		RPMLimit:                             input.RPMLimit,
		ForceOpenAIFast:                      input.ForceOpenAIFast,
		MaxReasoningEffort:                   maxReasoningEffort,
		MaxReasoningEffortOverLimit:          normalizeReasoningOverLimit(input.MaxReasoningEffortOverLimit),
		ReasoningEffortMappings:              reasoningEffortMappings,
	}
	sanitizeGroupMessagesDispatchFields(group)
	if group.Platform != PlatformOpenAI {
		group.AllowLive = false
		group.EdgeProtectionEnabled = nil
	} else if group.EdgeProtectionEnabled != nil && *group.EdgeProtectionEnabled {
		group.EdgeProtectionEnabled = nil
	}
	if err := s.groupRepo.Create(ctx, group); err != nil {
		return nil, err
	}

	// require_oauth_only: 过滤掉 apikey 类型账号
	if group.RequireOAuthOnly && (group.Platform == PlatformOpenAI || group.Platform == PlatformAntigravity || group.Platform == PlatformAnthropic || group.Platform == PlatformGemini) && len(accountIDsToCopy) > 0 {
		accounts, err := s.accountRepo.GetByIDs(ctx, accountIDsToCopy)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch accounts for oauth filter: %w", err)
		}
		oauthIDs := make(map[int64]struct{}, len(accounts))
		for _, acc := range accounts {
			if acc.Type != AccountTypeAPIKey {
				oauthIDs[acc.ID] = struct{}{}
			}
		}
		var filtered []int64
		for _, aid := range accountIDsToCopy {
			if _, ok := oauthIDs[aid]; ok {
				filtered = append(filtered, aid)
			}
		}
		accountIDsToCopy = filtered
	}

	// 如果有需要复制的账号，绑定到新分组
	if len(accountIDsToCopy) > 0 {
		if err := s.groupRepo.BindAccountsToGroup(ctx, group.ID, accountIDsToCopy); err != nil {
			return nil, fmt.Errorf("failed to bind accounts to new group: %w", err)
		}
		group.AccountCount = int64(len(accountIDsToCopy))
	}

	return group, nil
}

// normalizeLimit 将负数转换为 nil（表示无限制），0 保留（表示限额为零）
func normalizeLimit(limit *float64) *float64 {
	if limit == nil || *limit < 0 {
		return nil
	}
	return limit
}

// normalizePrice 将负数转换为 nil（表示使用默认价格），0 保留（表示免费）
func normalizePrice(price *float64) *float64 {
	if price == nil || *price < 0 {
		return nil
	}
	return price
}

func normalizeGroupModelPricing(platform string, pricing []ChannelModelPricing) ([]ChannelModelPricing, error) {
	out := make([]ChannelModelPricing, len(pricing))
	for i := range pricing {
		out[i] = pricing[i].Clone()
		out[i].ID = 0
		out[i].ChannelID = 0
		// Group pricing is scoped to its owning group. Ignore client-supplied
		// platform values so it cannot become an implicit cross-provider map.
		out[i].Platform = platform
		models := make([]string, 0, len(out[i].Models))
		for _, model := range out[i].Models {
			model = normalizeChannelPricingModelName(model)
			if model != "" {
				models = append(models, model)
			}
		}
		out[i].Models = models
		if len(out[i].Models) == 0 {
			return nil, infraerrors.BadRequest("GROUP_MODEL_PRICING_MODELS_REQUIRED", "group model pricing entry requires at least one model")
		}
		if !out[i].BillingMode.IsValid() {
			return nil, infraerrors.BadRequest("GROUP_MODEL_PRICING_MODE_INVALID", "invalid group model pricing billing mode")
		}
		// Group token pricing deliberately has no context tiers. Clear any stale
		// client payload here as well as in the resolver so hidden data cannot
		// reappear if the entry is later switched to another billing mode.
		if out[i].BillingMode == "" || out[i].BillingMode == BillingModeToken {
			out[i].Intervals = nil
		}
	}
	if err := validatePricingEntries(out); err != nil {
		return nil, err
	}
	return out, nil
}

// validateFallbackGroup 校验降级分组的有效性
// currentGroupID: 当前分组 ID（新建时为 0）
// fallbackGroupID: 降级分组 ID
func (s *adminServiceImpl) validateFallbackGroup(ctx context.Context, currentGroupID, fallbackGroupID int64) error {
	// 不能将自己设置为降级分组
	if currentGroupID > 0 && currentGroupID == fallbackGroupID {
		return fmt.Errorf("cannot set self as fallback group")
	}

	visited := map[int64]struct{}{}
	nextID := fallbackGroupID
	for {
		if _, seen := visited[nextID]; seen {
			return fmt.Errorf("fallback group cycle detected")
		}
		visited[nextID] = struct{}{}
		if currentGroupID > 0 && nextID == currentGroupID {
			return fmt.Errorf("fallback group cycle detected")
		}

		// 检查降级分组是否存在
		fallbackGroup, err := s.groupRepo.GetByIDLite(ctx, nextID)
		if err != nil {
			return fmt.Errorf("fallback group not found: %w", err)
		}

		// 降级分组不能启用 claude_code_only，否则会造成死循环
		if nextID == fallbackGroupID && fallbackGroup.ClaudeCodeOnly {
			return fmt.Errorf("fallback group cannot have claude_code_only enabled")
		}

		if fallbackGroup.FallbackGroupID == nil {
			return nil
		}
		nextID = *fallbackGroup.FallbackGroupID
	}
}

// validateFallbackGroupOnInvalidRequest 校验无效请求兜底分组的有效性
// currentGroupID: 当前分组 ID（新建时为 0）
// platform/subscriptionType: 当前分组的有效平台/订阅类型
// fallbackGroupID: 兜底分组 ID
func (s *adminServiceImpl) validateFallbackGroupOnInvalidRequest(ctx context.Context, currentGroupID int64, platform, subscriptionType string, fallbackGroupID int64) error {
	if platform != PlatformAnthropic && platform != PlatformAntigravity {
		return fmt.Errorf("invalid request fallback only supported for anthropic or antigravity groups")
	}
	if subscriptionType == SubscriptionTypeSubscription {
		return fmt.Errorf("subscription groups cannot set invalid request fallback")
	}
	if currentGroupID > 0 && currentGroupID == fallbackGroupID {
		return fmt.Errorf("cannot set self as invalid request fallback group")
	}

	fallbackGroup, err := s.groupRepo.GetByIDLite(ctx, fallbackGroupID)
	if err != nil {
		return fmt.Errorf("fallback group not found: %w", err)
	}
	if fallbackGroup.Platform != PlatformAnthropic {
		return fmt.Errorf("fallback group must be anthropic platform")
	}
	if fallbackGroup.SubscriptionType == SubscriptionTypeSubscription {
		return fmt.Errorf("fallback group cannot be subscription type")
	}
	if fallbackGroup.FallbackGroupIDOnInvalidRequest != nil {
		return fmt.Errorf("fallback group cannot have invalid request fallback configured")
	}
	return nil
}

func (s *adminServiceImpl) UpdateGroup(ctx context.Context, id int64, input *UpdateGroupInput) (*Group, error) {
	group, err := s.groupRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if input.I18n != nil {
		normalized, err := normalizeGroupI18n(*input.I18n)
		if err != nil {
			return nil, infraerrors.BadRequest("INVALID_GROUP_I18N", err.Error())
		}
		group.I18n = normalized
	}

	previousPlatform := group.Platform
	if input.Name != "" {
		group.Name = input.Name
	}
	if input.Description != "" {
		group.Description = input.Description
	}
	if input.Platform != "" {
		group.Platform = input.Platform
		// The pinned Codex manifest is OpenAI-only. Clear stale configuration
		// when a group changes platform so switching back later cannot silently
		// re-enable an old account list.
		if group.Platform != PlatformOpenAI {
			group.CodexModelsManifestConfig = GroupCodexModelsManifestConfig{}
		}
	}
	if previousPlatform != group.Platform && input.ModelPricing == nil && len(group.ModelPricing) > 0 {
		modelPricing, normalizeErr := normalizeGroupModelPricing(group.Platform, group.ModelPricing)
		if normalizeErr != nil {
			return nil, normalizeErr
		}
		group.ModelPricing = modelPricing
	}
	if input.UpstreamBillingGuardMaxMultiplier != nil || input.UpstreamBillingGuardMinMultiplier != nil {
		guardLimit := group.UpstreamBillingGuardMaxMultiplier
		guardMin := group.UpstreamBillingGuardMinMultiplier
		if input.UpstreamBillingGuardMaxMultiplier != nil {
			guardLimit = *input.UpstreamBillingGuardMaxMultiplier
		}
		if input.UpstreamBillingGuardMinMultiplier != nil {
			guardMin = *input.UpstreamBillingGuardMinMultiplier
		}
		if guardLimit != nil || guardMin != nil {
			if !IsUpstreamBillingProbeIdentity(group.Platform, AccountTypeAPIKey) {
				return nil, infraerrors.BadRequest(
					"UPSTREAM_BILLING_GUARD_GROUP_PLATFORM_UNSUPPORTED",
					"upstream billing guard is only supported for API-key billing probe platforms",
				)
			}
			if !validOptionalGuardBound(guardMin) || !validOptionalGuardBound(guardLimit) || guardBoundsInvalid(guardMin, guardLimit) {
				return nil, infraerrors.BadRequest(
					"INVALID_UPSTREAM_BILLING_GUARD_GROUP_MULTIPLIER",
					"upstream billing guard bounds must be finite numbers >= 0 with min < max",
				)
			}
		}
		group.UpstreamBillingGuardMaxMultiplier = guardLimit
		group.UpstreamBillingGuardMinMultiplier = guardMin
	}
	if !IsUpstreamBillingProbeIdentity(group.Platform, AccountTypeAPIKey) {
		group.UpstreamBillingGuardMaxMultiplier = nil
		group.UpstreamBillingGuardMinMultiplier = nil
	}
	if input.RateMultiplier != nil {
		if *input.RateMultiplier <= 0 {
			return nil, errors.New("rate_multiplier must be > 0")
		}
		group.RateMultiplier = *input.RateMultiplier
	}
	if input.IsExclusive != nil {
		group.IsExclusive = *input.IsExclusive
	}
	if input.Status != "" {
		group.Status = input.Status
	}
	if input.LongContextPricingEnabled != nil {
		group.LongContextPricingEnabled = *input.LongContextPricingEnabled
	}
	if input.ModelPricing != nil {
		modelPricing, normalizeErr := normalizeGroupModelPricing(group.Platform, *input.ModelPricing)
		if normalizeErr != nil {
			return nil, normalizeErr
		}
		group.ModelPricing = modelPricing
	}

	// 订阅相关字段
	if input.SubscriptionType != "" {
		group.SubscriptionType = input.SubscriptionType
	}
	// 限额字段：nil/负数 表示"无限制"，0 表示"不允许用量"，正数表示具体限额
	// 前端始终发送这三个字段，无需 nil 守卫
	group.DailyLimitUSD = normalizeLimit(input.DailyLimitUSD)
	group.WeeklyLimitUSD = normalizeLimit(input.WeeklyLimitUSD)
	group.MonthlyLimitUSD = normalizeLimit(input.MonthlyLimitUSD)
	// 图片生成计费配置：负数表示清除（使用默认价格）
	if input.AllowImageGeneration != nil {
		group.AllowImageGeneration = *input.AllowImageGeneration
	}
	if input.ImageCountBilling != nil {
		group.ImageCountBilling = *input.ImageCountBilling
	}
	if group.ImageCountBilling && (!group.AllowImageGeneration || (group.Platform != PlatformOpenAI && group.Platform != PlatformComposite)) {
		if input.ImageCountBilling != nil && *input.ImageCountBilling {
			return nil, infraerrors.BadRequest("IMAGE_COUNT_BILLING_INVALID", "Per-image billing requires an OpenAI or composite group with image generation enabled")
		}
		group.ImageCountBilling = false
	}
	if input.AllowBatchImageGeneration != nil {
		group.AllowBatchImageGeneration = *input.AllowBatchImageGeneration
	}
	if input.ImageRateIndependent != nil {
		group.ImageRateIndependent = *input.ImageRateIndependent
	}
	if input.ImageRateMultiplier != nil {
		if *input.ImageRateMultiplier < 0 {
			return nil, errors.New("image_rate_multiplier must be >= 0")
		}
		group.ImageRateMultiplier = *input.ImageRateMultiplier
	}
	if input.ImagePrice1K != nil {
		group.ImagePrice1K = normalizePrice(input.ImagePrice1K)
	}
	if input.ImagePrice2K != nil {
		group.ImagePrice2K = normalizePrice(input.ImagePrice2K)
	}
	if input.ImagePrice4K != nil {
		group.ImagePrice4K = normalizePrice(input.ImagePrice4K)
	}
	if input.ImagePrice8K != nil {
		group.ImagePrice8K = normalizePrice(input.ImagePrice8K)
	}
	if input.BatchImageDiscountMultiplier != nil {
		if *input.BatchImageDiscountMultiplier < 0 {
			return nil, errors.New("batch_image_discount_multiplier must be >= 0")
		}
		group.BatchImageDiscountMultiplier = *input.BatchImageDiscountMultiplier
	}
	if input.BatchImageHoldMultiplier != nil {
		if *input.BatchImageHoldMultiplier < 0 {
			return nil, errors.New("batch_image_hold_multiplier must be >= 0")
		}
		group.BatchImageHoldMultiplier = *input.BatchImageHoldMultiplier
	}
	if input.VideoRateIndependent != nil {
		group.VideoRateIndependent = *input.VideoRateIndependent
	}
	if input.VideoRateMultiplier != nil {
		if *input.VideoRateMultiplier < 0 {
			return nil, errors.New("video_rate_multiplier must be >= 0")
		}
		group.VideoRateMultiplier = *input.VideoRateMultiplier
	}
	if input.VideoPrice480P != nil {
		group.VideoPrice480P = normalizePrice(input.VideoPrice480P)
	}
	if input.VideoPrice720P != nil {
		group.VideoPrice720P = normalizePrice(input.VideoPrice720P)
	}
	if input.VideoPrice1080P != nil {
		group.VideoPrice1080P = normalizePrice(input.VideoPrice1080P)
	}
	if input.VideoModelPrices != nil {
		group.VideoModelPrices = NormalizeVideoModelPrices(input.VideoModelPrices)
	}
	if input.WebSearchPricePerCall != nil {
		group.WebSearchPricePerCall = normalizePrice(input.WebSearchPricePerCall)
	}
	if input.SearchPricePer1K != nil {
		group.SearchPricePer1K = normalizePrice(input.SearchPricePer1K)
	}
	if input.AudioRealtimePricePerMin != nil {
		group.AudioRealtimePricePerMin = normalizePrice(input.AudioRealtimePricePerMin)
	}
	if input.AudioTTSPricePerMillionChars != nil {
		group.AudioTTSPricePerMillionChars = normalizePrice(input.AudioTTSPricePerMillionChars)
	}
	if input.AudioSTTPricePerHour != nil {
		group.AudioSTTPricePerHour = normalizePrice(input.AudioSTTPricePerHour)
	}
	peakRateEnabled := group.PeakRateEnabled
	if input.PeakRateEnabled != nil {
		peakRateEnabled = *input.PeakRateEnabled
	}
	peakStart := group.PeakStart
	if input.PeakStart != nil {
		peakStart = *input.PeakStart
	}
	peakEnd := group.PeakEnd
	if input.PeakEnd != nil {
		peakEnd = *input.PeakEnd
	}
	peakRateMultiplier := group.PeakRateMultiplier
	if input.PeakRateMultiplier != nil {
		peakRateMultiplier = *input.PeakRateMultiplier
	}
	peakRateEnabled, peakStart, peakEnd, peakRateMultiplier = NormalizePeakRateConfig(group.SubscriptionType, peakRateEnabled, peakStart, peakEnd, peakRateMultiplier)
	if err := ValidatePeakRateConfig(group.SubscriptionType, peakRateEnabled, peakStart, peakEnd, peakRateMultiplier); err != nil {
		return nil, infraerrors.BadRequest("VALIDATION_ERROR", err.Error())
	}
	group.PeakRateEnabled = peakRateEnabled
	group.PeakStart = peakStart
	group.PeakEnd = peakEnd
	group.PeakRateMultiplier = peakRateMultiplier
	// Claude Code 客户端限制
	if input.ClaudeCodeOnly != nil {
		group.ClaudeCodeOnly = *input.ClaudeCodeOnly
	}
	if input.FallbackGroupID != nil {
		// 校验降级分组
		if *input.FallbackGroupID > 0 {
			if err := s.validateFallbackGroup(ctx, id, *input.FallbackGroupID); err != nil {
				return nil, err
			}
			group.FallbackGroupID = input.FallbackGroupID
		} else {
			// 传入 0 或负数表示清除降级分组
			group.FallbackGroupID = nil
		}
	}
	fallbackOnInvalidRequest := group.FallbackGroupIDOnInvalidRequest
	if input.FallbackGroupIDOnInvalidRequest != nil {
		if *input.FallbackGroupIDOnInvalidRequest > 0 {
			fallbackOnInvalidRequest = input.FallbackGroupIDOnInvalidRequest
		} else {
			fallbackOnInvalidRequest = nil
		}
	}
	if fallbackOnInvalidRequest != nil {
		if err := s.validateFallbackGroupOnInvalidRequest(ctx, id, group.Platform, group.SubscriptionType, *fallbackOnInvalidRequest); err != nil {
			return nil, err
		}
	}
	group.FallbackGroupIDOnInvalidRequest = fallbackOnInvalidRequest

	// 模型路由配置
	if input.ModelRouting != nil {
		group.ModelRouting = input.ModelRouting
	}
	if input.ModelRoutingEnabled != nil {
		group.ModelRoutingEnabled = *input.ModelRoutingEnabled
	}
	if input.MCPXMLInject != nil {
		group.MCPXMLInject = *input.MCPXMLInject
	}

	// 支持的模型系列（仅 antigravity 平台使用）
	if input.SupportedModelScopes != nil {
		group.SupportedModelScopes = *input.SupportedModelScopes
	}

	// OpenAI Messages 调度配置
	if input.AllowMessagesDispatch != nil {
		group.AllowMessagesDispatch = *input.AllowMessagesDispatch
	}
	if input.AllowLive != nil {
		group.AllowLive = *input.AllowLive
	}
	if input.EdgeProtectionEnabled != nil {
		group.EdgeProtectionEnabled = *input.EdgeProtectionEnabled
	}
	if input.RequireOAuthOnly != nil {
		group.RequireOAuthOnly = *input.RequireOAuthOnly
	}
	if input.RequirePrivacySet != nil {
		group.RequirePrivacySet = *input.RequirePrivacySet
	}
	if input.DefaultMappedModel != nil {
		group.DefaultMappedModel = *input.DefaultMappedModel
	}
	if input.MessagesDispatchModelConfig != nil {
		group.MessagesDispatchModelConfig = normalizeOpenAIMessagesDispatchModelConfig(*input.MessagesDispatchModelConfig)
	}
	if input.ModelsListConfig != nil {
		group.ModelsListConfig = normalizeGroupModelsListConfig(*input.ModelsListConfig)
	}
	if input.CodexModelsManifestConfig != nil {
		group.CodexModelsManifestConfig = normalizeCodexModelsManifestConfig(group.Platform, *input.CodexModelsManifestConfig)
		if err := validatePinnedCodexModelsManifestConfig(group.CodexModelsManifestConfig); err != nil {
			return nil, infraerrors.Newf(http.StatusBadRequest, "INVALID_CODEX_MODELS_MANIFEST_CONFIG", "%v", err)
		}
	}
	if input.StrictModelPriorityOnModelMismatch != nil {
		group.StrictModelPriorityOnModelMismatch = *input.StrictModelPriorityOnModelMismatch
	}
	if input.AccountSchedulingStrategy != nil {
		group.AccountSchedulingStrategy = NormalizeAccountSchedulingStrategy(*input.AccountSchedulingStrategy)
	}
	if input.AdaptiveTTFTSwitchEnabled != nil {
		group.AdaptiveTTFTSwitchEnabled = *input.AdaptiveTTFTSwitchEnabled
	}
	if input.AdaptiveTTFTSwitchThresholdSeconds != nil {
		if *input.AdaptiveTTFTSwitchThresholdSeconds < MinAdaptiveTTFTSwitchThresholdSeconds || *input.AdaptiveTTFTSwitchThresholdSeconds > MaxAdaptiveTTFTSwitchThresholdSeconds {
			return nil, infraerrors.BadRequest("INVALID_ADAPTIVE_TTFT_SWITCH_THRESHOLD", "adaptive_ttft_switch_threshold_seconds must be between 1 and 3600")
		}
		group.AdaptiveTTFTSwitchThresholdSeconds = *input.AdaptiveTTFTSwitchThresholdSeconds
	}
	if input.AdaptiveHealthSampleFreshnessMinutes != nil {
		if *input.AdaptiveHealthSampleFreshnessMinutes < MinAdaptiveHealthSampleFreshnessMinutes || *input.AdaptiveHealthSampleFreshnessMinutes > MaxAdaptiveHealthSampleFreshnessMinutes {
			return nil, infraerrors.BadRequest("INVALID_ADAPTIVE_HEALTH_SAMPLE_FRESHNESS", "adaptive_health_sample_freshness_minutes must be between 1 and 120")
		}
		group.AdaptiveHealthSampleFreshnessMinutes = *input.AdaptiveHealthSampleFreshnessMinutes
	}
	if input.RPMLimit != nil {
		group.RPMLimit = *input.RPMLimit
	}
	if input.ForceOpenAIFast != nil {
		group.ForceOpenAIFast = *input.ForceOpenAIFast
	}
	if input.MaxReasoningEffortOverLimit != nil {
		group.MaxReasoningEffortOverLimit = normalizeReasoningOverLimit(*input.MaxReasoningEffortOverLimit)
	}
	if input.MaxReasoningEffort != nil {
		maxReasoningEffort, err := normalizeMaxReasoningEffortForPlatform(group.Platform, *input.MaxReasoningEffort)
		if err != nil {
			return nil, infraerrors.Newf(http.StatusBadRequest, "INVALID_MAX_REASONING_EFFORT", "%v", err)
		}
		group.MaxReasoningEffort = maxReasoningEffort
	}
	if input.ReasoningEffortMappings != nil {
		reasoningEffortMappings, err := NormalizeReasoningEffortMappings(group.Platform, *input.ReasoningEffortMappings)
		if err != nil {
			return nil, infraerrors.Newf(http.StatusBadRequest, "INVALID_REASONING_EFFORT_MAPPING", "%v", err)
		}
		group.ReasoningEffortMappings = reasoningEffortMappings
	}
	sanitizeGroupMessagesDispatchFields(group)
	if group.Platform != PlatformOpenAI {
		group.AllowLive = false
		group.EdgeProtectionEnabled = nil
	} else if group.EdgeProtectionEnabled != nil && *group.EdgeProtectionEnabled {
		group.EdgeProtectionEnabled = nil
	}

	if err := s.groupRepo.Update(ctx, group); err != nil {
		return nil, err
	}
	if reconciler, ok := s.groupRepo.(interface {
		ReconcileUpstreamBillingGuardAccounts(context.Context, int64) error
	}); ok {
		if err := reconciler.ReconcileUpstreamBillingGuardAccounts(ctx, group.ID); err != nil {
			return nil, fmt.Errorf("reconcile upstream billing guard accounts for group %d: %w", group.ID, err)
		}
	}

	if s.authCacheInvalidator != nil {
		s.authCacheInvalidator.InvalidateAuthCacheByGroupID(ctx, id)
	}
	if previousPlatform != group.Platform && s.channelCacheInvalidator != nil {
		s.channelCacheInvalidator.InvalidateCache()
	}

	// 如果指定了复制账号的源分组，同步绑定（替换当前分组的账号）
	if len(input.CopyAccountsFromGroupIDs) > 0 {
		// 去重源分组 IDs
		seen := make(map[int64]struct{})
		uniqueSourceGroupIDs := make([]int64, 0, len(input.CopyAccountsFromGroupIDs))
		for _, srcGroupID := range input.CopyAccountsFromGroupIDs {
			// 校验：源分组不能是自身
			if srcGroupID == id {
				return nil, fmt.Errorf("cannot copy accounts from self")
			}
			// 去重
			if _, exists := seen[srcGroupID]; !exists {
				seen[srcGroupID] = struct{}{}
				uniqueSourceGroupIDs = append(uniqueSourceGroupIDs, srcGroupID)
			}
		}

		// 校验源分组的平台是否与当前分组一致
		for _, srcGroupID := range uniqueSourceGroupIDs {
			srcGroup, err := s.groupRepo.GetByIDLite(ctx, srcGroupID)
			if err != nil {
				return nil, fmt.Errorf("source group %d not found: %w", srcGroupID, err)
			}
			if srcGroup.Platform != group.Platform {
				return nil, fmt.Errorf("source group %d platform mismatch: expected %s, got %s", srcGroupID, group.Platform, srcGroup.Platform)
			}
		}

		// 获取所有源分组的账号（去重）
		accountIDsToCopy, err := s.groupRepo.GetAccountIDsByGroupIDs(ctx, uniqueSourceGroupIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to get accounts from source groups: %w", err)
		}

		// 先清空当前分组的所有账号绑定
		if _, err := s.groupRepo.DeleteAccountGroupsByGroupID(ctx, id); err != nil {
			return nil, fmt.Errorf("failed to clear existing account bindings: %w", err)
		}

		// require_oauth_only: 过滤掉 apikey 类型账号
		if group.RequireOAuthOnly && (group.Platform == PlatformOpenAI || group.Platform == PlatformAntigravity || group.Platform == PlatformAnthropic || group.Platform == PlatformGemini) && len(accountIDsToCopy) > 0 {
			accounts, err := s.accountRepo.GetByIDs(ctx, accountIDsToCopy)
			if err != nil {
				return nil, fmt.Errorf("failed to fetch accounts for oauth filter: %w", err)
			}
			oauthIDs := make(map[int64]struct{}, len(accounts))
			for _, acc := range accounts {
				if acc.Type != AccountTypeAPIKey {
					oauthIDs[acc.ID] = struct{}{}
				}
			}
			var filtered []int64
			for _, aid := range accountIDsToCopy {
				if _, ok := oauthIDs[aid]; ok {
					filtered = append(filtered, aid)
				}
			}
			accountIDsToCopy = filtered
		}

		// 再绑定源分组的账号
		if len(accountIDsToCopy) > 0 {
			if err := s.groupRepo.BindAccountsToGroup(ctx, id, accountIDsToCopy); err != nil {
				return nil, fmt.Errorf("failed to bind accounts to group: %w", err)
			}
		}
	}

	return group, nil
}

func (s *adminServiceImpl) DeleteGroup(ctx context.Context, id int64) error {
	var groupKeys []string
	if s.authCacheInvalidator != nil {
		keys, err := s.apiKeyRepo.ListKeysByGroupID(ctx, id)
		if err == nil {
			groupKeys = keys
		}
	}

	affectedUserIDs, err := s.groupRepo.DeleteCascade(ctx, id)
	if err != nil {
		return err
	}
	// 注意：user_group_rate_multipliers 表通过外键 ON DELETE CASCADE 自动清理

	// 事务成功后，异步失效受影响用户的订阅缓存
	if len(affectedUserIDs) > 0 && s.billingCacheService != nil {
		groupID := id
		go func() {
			cacheCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			for _, userID := range affectedUserIDs {
				if err := s.billingCacheService.InvalidateSubscription(cacheCtx, userID, groupID); err != nil {
					logger.LegacyPrintf("service.admin", "invalidate subscription cache failed: user_id=%d group_id=%d err=%v", userID, groupID, err)
				}
			}
		}()
	}
	if s.authCacheInvalidator != nil {
		for _, key := range groupKeys {
			s.authCacheInvalidator.InvalidateAuthCacheByKey(ctx, key)
		}
	}

	return nil
}

func (s *adminServiceImpl) GetGroupAPIKeys(ctx context.Context, groupID int64, page, pageSize int) ([]APIKey, int64, error) {
	params := pagination.PaginationParams{Page: page, PageSize: pageSize}
	keys, result, err := s.apiKeyRepo.ListByGroupID(ctx, groupID, params)
	if err != nil {
		return nil, 0, err
	}
	return keys, result.Total, nil
}

func (s *adminServiceImpl) GetGroupRateMultipliers(ctx context.Context, groupID int64) ([]UserGroupRateEntry, error) {
	if s.userGroupRateRepo == nil {
		return nil, nil
	}
	return s.userGroupRateRepo.GetByGroupID(ctx, groupID)
}

func (s *adminServiceImpl) ClearGroupRateMultipliers(ctx context.Context, groupID int64) error {
	if s.userGroupRateRepo == nil {
		return nil
	}
	return s.userGroupRateRepo.DeleteByGroupID(ctx, groupID)
}

func (s *adminServiceImpl) BatchSetGroupRateMultipliers(ctx context.Context, groupID int64, entries []GroupRateMultiplierInput) error {
	if s.userGroupRateRepo == nil {
		return nil
	}
	for _, e := range entries {
		if e.RateMultiplier <= 0 {
			return fmt.Errorf("rate_multiplier must be > 0 (user_id=%d)", e.UserID)
		}
	}
	return s.userGroupRateRepo.SyncGroupRateMultipliers(ctx, groupID, entries)
}

func (s *adminServiceImpl) ClearGroupRPMOverrides(ctx context.Context, groupID int64) error {
	if s.userGroupRateRepo == nil {
		return nil
	}
	if err := s.userGroupRateRepo.ClearGroupRPMOverrides(ctx, groupID); err != nil {
		return err
	}
	// RPM override 已嵌入 auth cache snapshot (v7)，变更后必须失效相关缓存。
	if s.authCacheInvalidator != nil {
		s.authCacheInvalidator.InvalidateAuthCacheByGroupID(ctx, groupID)
	}
	return nil
}

func (s *adminServiceImpl) BatchSetGroupRPMOverrides(ctx context.Context, groupID int64, entries []GroupRPMOverrideInput) error {
	if s.userGroupRateRepo == nil {
		return nil
	}
	for _, e := range entries {
		if e.RPMOverride != nil && *e.RPMOverride < 0 {
			return infraerrors.BadRequest("INVALID_RPM_OVERRIDE", fmt.Sprintf("rpm_override must be >= 0 (user_id=%d)", e.UserID))
		}
	}
	if err := s.userGroupRateRepo.SyncGroupRPMOverrides(ctx, groupID, entries); err != nil {
		return err
	}
	// RPM override 已嵌入 auth cache snapshot (v7)，变更后必须失效相关缓存。
	if s.authCacheInvalidator != nil {
		s.authCacheInvalidator.InvalidateAuthCacheByGroupID(ctx, groupID)
	}
	return nil
}

func (s *adminServiceImpl) UpdateGroupSortOrders(ctx context.Context, updates []GroupSortOrderUpdate) error {
	return s.groupRepo.UpdateSortOrders(ctx, updates)
}

// AdminUpdateAPIKeyGroupID 管理员修改 API Key 分组绑定
// groupID: nil=不修改, 指向0=解绑, 指向正整数=绑定到目标分组
func (s *adminServiceImpl) AdminUpdateAPIKeyGroupID(ctx context.Context, keyID int64, groupID *int64) (*AdminUpdateAPIKeyGroupIDResult, error) {
	apiKey, err := s.apiKeyRepo.GetByID(ctx, keyID)
	if err != nil {
		return nil, err
	}

	if groupID == nil {
		// nil 表示不修改，直接返回
		return &AdminUpdateAPIKeyGroupIDResult{APIKey: apiKey}, nil
	}

	if *groupID < 0 {
		return nil, infraerrors.BadRequest("INVALID_GROUP_ID", "group_id must be non-negative")
	}

	result := &AdminUpdateAPIKeyGroupIDResult{}

	if *groupID == 0 {
		// 0 表示解绑分组（不修改 user_allowed_groups，避免影响用户其他 Key）
		apiKey.GroupID = nil
		apiKey.Group = nil
	} else {
		// 验证目标分组存在且状态为 active
		group, err := s.groupRepo.GetByID(ctx, *groupID)
		if err != nil {
			return nil, err
		}
		if group.Status != StatusActive {
			return nil, infraerrors.BadRequest("GROUP_NOT_ACTIVE", "target group is not active")
		}
		// 订阅类型分组：用户须持有该分组的有效订阅才可绑定
		if group.IsSubscriptionType() {
			if s.userSubRepo == nil {
				return nil, infraerrors.InternalServer("SUBSCRIPTION_REPOSITORY_UNAVAILABLE", "subscription repository is not configured")
			}
			if _, err := s.userSubRepo.GetActiveByUserIDAndGroupID(ctx, apiKey.UserID, *groupID); err != nil {
				if errors.Is(err, ErrSubscriptionNotFound) {
					return nil, infraerrors.BadRequest("SUBSCRIPTION_REQUIRED", "user does not have an active subscription for this group")
				}
				return nil, err
			}
		}

		gid := *groupID
		apiKey.GroupID = &gid
		apiKey.Group = group

		// 专属标准分组：使用事务保证「添加分组权限」与「更新 API Key」的原子性
		if group.IsExclusive && !group.IsSubscriptionType() {
			opCtx := ctx
			var tx *dbent.Tx
			if s.entClient == nil {
				logger.LegacyPrintf("service.admin", "Warning: entClient is nil, skipping transaction protection for exclusive group binding")
			} else {
				var txErr error
				tx, txErr = s.entClient.Tx(ctx)
				if txErr != nil {
					return nil, fmt.Errorf("begin transaction: %w", txErr)
				}
				defer func() { _ = tx.Rollback() }()
				opCtx = dbent.NewTxContext(ctx, tx)
			}

			if addErr := s.userRepo.AddGroupToAllowedGroups(opCtx, apiKey.UserID, gid); addErr != nil {
				return nil, fmt.Errorf("add group to user allowed groups: %w", addErr)
			}
			if err := s.apiKeyRepo.Update(opCtx, apiKey, APIKeyUpdateFields{GroupID: true}); err != nil {
				return nil, fmt.Errorf("update api key: %w", err)
			}
			if tx != nil {
				if err := tx.Commit(); err != nil {
					return nil, fmt.Errorf("commit transaction: %w", err)
				}
			}

			result.AutoGrantedGroupAccess = true
			result.GrantedGroupID = &gid
			result.GrantedGroupName = group.Name

			// 失效认证缓存（在事务提交后执行）
			if s.authCacheInvalidator != nil {
				s.authCacheInvalidator.InvalidateAuthCacheByKey(ctx, apiKey.Key)
			}

			result.APIKey = apiKey
			return result, nil
		}
	}

	// 非专属分组 / 解绑：无需事务，单步更新即可
	if err := s.apiKeyRepo.Update(ctx, apiKey, APIKeyUpdateFields{GroupID: true}); err != nil {
		return nil, fmt.Errorf("update api key: %w", err)
	}

	// 失效认证缓存
	if s.authCacheInvalidator != nil {
		s.authCacheInvalidator.InvalidateAuthCacheByKey(ctx, apiKey.Key)
	}

	result.APIKey = apiKey
	return result, nil
}

// AdminResetAPIKeyRateLimitUsage resets all API key rate-limit usage windows.
func (s *adminServiceImpl) AdminResetAPIKeyRateLimitUsage(ctx context.Context, keyID int64) (*APIKey, error) {
	apiKey, err := s.apiKeyRepo.GetByID(ctx, keyID)
	if err != nil {
		return nil, err
	}
	apiKey.Usage5h = 0
	apiKey.Usage1d = 0
	apiKey.Usage7d = 0
	apiKey.Window5hStart = nil
	apiKey.Window1dStart = nil
	apiKey.Window7dStart = nil
	if err := s.apiKeyRepo.Update(ctx, apiKey, APIKeyUpdateFields{RateLimitUsage: true}); err != nil {
		return nil, fmt.Errorf("reset api key rate limit usage: %w", err)
	}
	if s.authCacheInvalidator != nil {
		s.authCacheInvalidator.InvalidateAuthCacheByKey(ctx, apiKey.Key)
	}
	if s.billingCacheService != nil {
		_ = s.billingCacheService.InvalidateAPIKeyRateLimit(ctx, apiKey.ID)
	}
	return apiKey, nil
}

// ReplaceUserGroup 替换用户的专属分组
func (s *adminServiceImpl) ReplaceUserGroup(ctx context.Context, userID, oldGroupID, newGroupID int64) (*ReplaceUserGroupResult, error) {
	if oldGroupID == newGroupID {
		return nil, infraerrors.BadRequest("SAME_GROUP", "old and new group must be different")
	}

	// 验证新分组存在且为活跃的专属标准分组
	newGroup, err := s.groupRepo.GetByID(ctx, newGroupID)
	if err != nil {
		return nil, err
	}
	if newGroup.Status != StatusActive {
		return nil, infraerrors.BadRequest("GROUP_NOT_ACTIVE", "target group is not active")
	}
	if !newGroup.IsExclusive {
		return nil, infraerrors.BadRequest("GROUP_NOT_EXCLUSIVE", "target group is not exclusive")
	}
	if newGroup.IsSubscriptionType() {
		return nil, infraerrors.BadRequest("GROUP_IS_SUBSCRIPTION", "subscription groups are not supported for replacement")
	}

	// 事务保证原子性
	if s.entClient == nil {
		return nil, fmt.Errorf("entClient is nil, cannot perform group replacement")
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	opCtx := dbent.NewTxContext(ctx, tx)

	// 1. 授予新分组权限
	if err := s.userRepo.AddGroupToAllowedGroups(opCtx, userID, newGroupID); err != nil {
		return nil, fmt.Errorf("add new group to allowed groups: %w", err)
	}

	// 2. 迁移绑定旧分组的 Key 到新分组
	migrated, err := s.apiKeyRepo.UpdateGroupIDByUserAndGroup(opCtx, userID, oldGroupID, newGroupID)
	if err != nil {
		return nil, fmt.Errorf("migrate api keys: %w", err)
	}

	// 3. 移除旧分组权限
	if err := s.userRepo.RemoveGroupFromUserAllowedGroups(opCtx, userID, oldGroupID); err != nil {
		return nil, fmt.Errorf("remove old group from allowed groups: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}

	// 失效该用户所有 Key 的认证缓存
	if s.authCacheInvalidator != nil {
		keys, keyErr := s.apiKeyRepo.ListKeysByUserID(ctx, userID)
		if keyErr == nil {
			for _, k := range keys {
				s.authCacheInvalidator.InvalidateAuthCacheByKey(ctx, k)
			}
		}
	}

	return &ReplaceUserGroupResult{MigratedKeys: migrated}, nil
}

// Account management implementations
func (s *adminServiceImpl) ListAccounts(ctx context.Context, page, pageSize int, platform, accountType, status, search string, groupID int64, privacyMode, poolMode string, sortBy, sortOrder string) ([]Account, int64, error) {
	params := pagination.PaginationParams{Page: page, PageSize: pageSize, SortBy: sortBy, SortOrder: sortOrder}
	accounts, result, err := s.accountRepo.ListWithFilters(ctx, params, platform, accountType, status, search, groupID, privacyMode, poolMode)
	if err != nil {
		return nil, 0, err
	}
	for i := range accounts {
		s.attachAccountRuntimeState(ctx, &accounts[i])
	}
	return accounts, result.Total, nil
}

func (s *adminServiceImpl) GetAccount(ctx context.Context, id int64) (*Account, error) {
	account, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	s.attachAccountRuntimeState(ctx, account)
	return account, nil
}

func (s *adminServiceImpl) GetAccountsByIDs(ctx context.Context, ids []int64) ([]*Account, error) {
	if len(ids) == 0 {
		return []*Account{}, nil
	}

	accounts, err := s.accountRepo.GetByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to get accounts by IDs: %w", err)
	}

	for _, account := range accounts {
		s.attachAccountRuntimeState(ctx, account)
	}
	return accounts, nil
}

type openAIPoolSoftCooldownStateReader interface {
	OpenAIPoolSoftCooldownState(accountID int64) OpenAIPoolSoftCooldownState
}

type openAIPoolSoftCooldownAccountStateReader interface {
	OpenAIPoolSoftCooldownStateForAccount(ctx context.Context, account *Account) OpenAIPoolSoftCooldownState
}

type openAIPoolRecoveryProbeAdminKicker interface {
	MaybeKickOpenAIPoolRecoveryProbeFromAdminList(ctx context.Context, account *Account)
}

type anthropicPoolSoftCooldownStateReader interface {
	AnthropicPoolSoftCooldownState(accountID int64) AnthropicPoolSoftCooldownState
}

type anthropicPoolSoftCooldownAccountStateReader interface {
	AnthropicPoolSoftCooldownStateForAccount(ctx context.Context, account *Account) AnthropicPoolSoftCooldownState
}

type anthropicPoolRecoveryProbeAdminKicker interface {
	MaybeKickAnthropicPoolRecoveryProbeFromAdminList(ctx context.Context, account *Account)
}

type nonOpenAIPoolRuntimeStateReader interface {
	NonOpenAIPoolRuntimeStateForAccount(account *Account) NonOpenAIPoolRuntimeState
}

type nonOpenAIPoolRecoveryProbeAdminKicker interface {
	MaybeKickNonOpenAIPoolRecoveryProbeFromAdminList(ctx context.Context, account *Account)
}

func (s *adminServiceImpl) attachAccountRuntimeState(ctx context.Context, account *Account) {
	if s == nil || account == nil || s.runtimeBlocker == nil {
		return
	}
	if reader, ok := s.runtimeBlocker.(openAIPoolSoftCooldownStateReader); ok {
		state := reader.OpenAIPoolSoftCooldownState(account.ID)
		if accountReader, ok := s.runtimeBlocker.(openAIPoolSoftCooldownAccountStateReader); ok {
			state = accountReader.OpenAIPoolSoftCooldownStateForAccount(ctx, account)
		}
		if state.Cooling {
			if state.Due && !state.ProbeInFlight {
				if kicker, ok := s.runtimeBlocker.(openAIPoolRecoveryProbeAdminKicker); ok {
					kicker.MaybeKickOpenAIPoolRecoveryProbeFromAdminList(ctx, account)
					state = reader.OpenAIPoolSoftCooldownState(account.ID)
					if accountReader, ok := s.runtimeBlocker.(openAIPoolSoftCooldownAccountStateReader); ok {
						state = accountReader.OpenAIPoolSoftCooldownStateForAccount(ctx, account)
					}
				}
			}
			until := state.Until
			account.OpenAIPoolSoftCooldownUntil = &until
			account.OpenAIPoolSoftCooldownDue = state.Due
			account.OpenAIPoolSoftCooldownStatusCode = state.StatusCode
			account.OpenAIPoolSoftCooldownReason = state.Reason
			account.OpenAIPoolSoftCooldownProbeModel = state.ProbeModel
			account.OpenAIPoolSoftCooldownProbeKind = state.ProbeKind
			account.OpenAIPoolSoftCooldownSource = state.CooldownSource
			account.OpenAIPoolLastProbeStatusCode = state.LastProbeStatus
			account.OpenAIPoolLastProbeReason = state.LastProbeReason
			account.OpenAIPoolRecoveryProbeInFlight = state.ProbeInFlight
		}
	}
	if reader, ok := s.runtimeBlocker.(anthropicPoolSoftCooldownStateReader); ok {
		state := reader.AnthropicPoolSoftCooldownState(account.ID)
		if accountReader, ok := s.runtimeBlocker.(anthropicPoolSoftCooldownAccountStateReader); ok {
			state = accountReader.AnthropicPoolSoftCooldownStateForAccount(ctx, account)
		}
		if state.Cooling {
			if state.Due && !state.ProbeInFlight {
				if kicker, ok := s.runtimeBlocker.(anthropicPoolRecoveryProbeAdminKicker); ok {
					kicker.MaybeKickAnthropicPoolRecoveryProbeFromAdminList(ctx, account)
					state = reader.AnthropicPoolSoftCooldownState(account.ID)
					if accountReader, ok := s.runtimeBlocker.(anthropicPoolSoftCooldownAccountStateReader); ok {
						state = accountReader.AnthropicPoolSoftCooldownStateForAccount(ctx, account)
					}
				}
			}
			until := state.Until
			account.AnthropicPoolSoftCooldownUntil = &until
			account.AnthropicPoolSoftCooldownDue = state.Due
			account.AnthropicPoolSoftCooldownStatusCode = state.StatusCode
			account.AnthropicPoolSoftCooldownReason = state.Reason
			account.AnthropicPoolSoftCooldownProbeModel = state.ProbeModel
			account.AnthropicPoolSoftCooldownProbeKind = state.ProbeKind
			account.AnthropicPoolSoftCooldownSource = state.CooldownSource
			account.AnthropicPoolLastProbeStatusCode = state.LastProbeStatus
			account.AnthropicPoolLastProbeReason = state.LastProbeReason
			account.AnthropicPoolRecoveryProbeInFlight = state.ProbeInFlight
		}
	}
	if reader, ok := s.runtimeBlocker.(nonOpenAIPoolRuntimeStateReader); ok {
		state := reader.NonOpenAIPoolRuntimeStateForAccount(account)
		if state.Cooling {
			if state.Due && !state.ProbeInFlight {
				if kicker, ok := s.runtimeBlocker.(nonOpenAIPoolRecoveryProbeAdminKicker); ok {
					kicker.MaybeKickNonOpenAIPoolRecoveryProbeFromAdminList(ctx, account)
					state = reader.NonOpenAIPoolRuntimeStateForAccount(account)
				}
			}
			until := state.Until
			account.NonOpenAIPoolSoftCooldownUntil = &until
			account.NonOpenAIPoolSoftCooldownDue = state.Due
			account.NonOpenAIPoolSoftCooldownStatusCode = state.StatusCode
			account.NonOpenAIPoolSoftCooldownReason = state.Reason
			account.NonOpenAIPoolSoftCooldownProbeModel = state.ProbeModel
			account.NonOpenAIPoolSoftCooldownProbeKind = state.ProbeKind
			account.NonOpenAIPoolSoftCooldownSource = state.CooldownSource
			account.NonOpenAIPoolLastProbeStatusCode = state.LastProbeStatus
			account.NonOpenAIPoolLastProbeReason = state.LastProbeReason
			account.NonOpenAIPoolRecoveryProbeInFlight = state.ProbeInFlight
		}
	}
}

func ValidateOpenAILongContextBillingExtra(platform string, extra map[string]any) error {
	if platform != PlatformOpenAI {
		return nil
	}
	raw, exists := extra[openAILongContextBillingEnabledKey]
	if !exists {
		return nil
	}
	if _, ok := raw.(bool); !ok {
		return infraerrors.BadRequest(
			"OPENAI_LONG_CONTEXT_BILLING_INVALID",
			"openai_long_context_billing_enabled must be a boolean",
		)
	}
	return nil
}

func normalizeAdaptiveUpstreamMultiplierFactorExtra(extra map[string]any) (map[string]any, error) {
	if extra == nil {
		return nil, nil
	}
	normalized := maps.Clone(extra)
	raw, exists := normalized[AdaptiveUpstreamMultiplierFactorExtraKey]
	if !exists || raw == nil {
		delete(normalized, AdaptiveUpstreamMultiplierFactorExtraKey)
		return normalized, nil
	}
	factor, ok := resolveAccountExtraNumber(normalized, AdaptiveUpstreamMultiplierFactorExtraKey)
	if !ok || factor < adaptiveUpstreamMultiplierFactorMin || factor > adaptiveUpstreamMultiplierFactorMax || math.IsNaN(factor) || math.IsInf(factor, 0) {
		return nil, infraerrors.BadRequest(
			"INVALID_ADAPTIVE_UPSTREAM_MULTIPLIER_FACTOR",
			"adaptive_upstream_multiplier_factor must be a finite number between 0.001 and 100",
		)
	}
	if factor == 1 {
		// Keep an explicit 1 for JSONB key-level updates. The repository merge
		// path cannot delete a key, but 1 is the canonical no-op value.
		normalized[AdaptiveUpstreamMultiplierFactorExtraKey] = float64(1)
	} else {
		normalized[AdaptiveUpstreamMultiplierFactorExtraKey] = factor
	}
	return normalized, nil
}

// normalizeAdaptiveUpstreamMultiplierFactorUpdateExtra applies partial-update
// semantics to the upstream multiplier conversion factor. An omitted key keeps the existing
// administrator setting; an explicit null clears it back to the default.
func normalizeAdaptiveUpstreamMultiplierFactorUpdateExtra(account *Account, extra map[string]any, provided bool, raw any) (map[string]any, error) {
	normalized, err := normalizeAdaptiveUpstreamMultiplierFactorExtra(extra)
	if err != nil || account == nil || extra == nil {
		return normalized, err
	}
	if !provided {
		if current, exists := account.Extra[AdaptiveUpstreamMultiplierFactorExtraKey]; exists {
			normalized[AdaptiveUpstreamMultiplierFactorExtraKey] = current
		}
	} else if raw == nil {
		delete(normalized, AdaptiveUpstreamMultiplierFactorExtraKey)
	}
	return normalized, nil
}

// normalizeManualUpstreamMultiplierExtra keeps the manual override scoped to
// accounts whose last probe explicitly reported unsupported. A value of 1 (or
// null) means "clear override"; unlike the automatic factor, a stored manual
// value is already in final scheduling units and is never multiplied again.
func normalizeManualUpstreamMultiplierExtra(account *Account, extra map[string]any, provided bool, raw any) (map[string]any, error) {
	if extra == nil {
		return extra, nil
	}
	normalized := maps.Clone(extra)
	if !accountUpstreamBillingProbeUnsupported(account) {
		// Do not allow a stale or manually injected override to affect a supported
		// account. It is safe to remove it when that account returns to automatic
		// probing.
		delete(normalized, ManualUpstreamMultiplierExtraKey)
		return normalized, nil
	}
	if !provided || raw == nil {
		if !provided {
			if current, exists := account.Extra[ManualUpstreamMultiplierExtraKey]; exists {
				normalized[ManualUpstreamMultiplierExtraKey] = current
			}
		} else {
			delete(normalized, ManualUpstreamMultiplierExtraKey)
		}
		return normalized, nil
	}
	value, ok := resolveAccountExtraNumber(map[string]any{ManualUpstreamMultiplierExtraKey: raw}, ManualUpstreamMultiplierExtraKey)
	if !ok || value < 0 || value > adaptiveUpstreamMultiplierFactorMax || math.IsNaN(value) || math.IsInf(value, 0) {
		return nil, ErrInvalidManualUpstreamMultiplier
	}
	if value == 1 {
		delete(normalized, ManualUpstreamMultiplierExtraKey)
	} else {
		normalized[ManualUpstreamMultiplierExtraKey] = value
	}
	return normalized, nil
}

// adaptiveFactorOnlyExtraChange reports whether an account edit changed no
// persisted Extra value other than the upstream multiplier conversion factor. Probe flags and
// the probe snapshot are runtime-owned and are intentionally ignored because
// they are stripped from the normal account-update payload below. Keeping this
// distinction prevents changing a scheduling preference from clearing an
// unrelated soft cooldown/runtime block.
func adaptiveFactorOnlyExtraChange(current, next map[string]any) bool {
	left := maps.Clone(current)
	right := maps.Clone(next)
	for _, key := range []string{
		AdaptiveUpstreamMultiplierFactorExtraKey,
		ManualUpstreamMultiplierExtraKey,
		UpstreamBillingProbeEnabledExtraKey,
		UpstreamBillingRateSyncEnabledExtraKey,
		UpstreamBillingProbeExtraKey,
	} {
		delete(left, key)
		delete(right, key)
	}
	// OpenAI's long-context normalizer materializes its legacy default as
	// false on full account updates. Treat that synthetic key as unchanged
	// when an older account did not persist it; otherwise changing only the
	// scheduler factor would unnecessarily clear runtime soft-cooldown state.
	if _, existed := left[openAILongContextBillingEnabledKey]; !existed {
		if value, present := right[openAILongContextBillingEnabledKey]; present {
			if enabled, ok := value.(bool); ok && !enabled {
				delete(right, openAILongContextBillingEnabledKey)
			}
		}
	}
	return reflect.DeepEqual(left, right)
}

func normalizeOpenAILongContextBillingExtra(platform string, extra map[string]any) (map[string]any, error) {
	if platform != PlatformOpenAI {
		return extra, nil
	}
	if err := ValidateOpenAILongContextBillingExtra(platform, extra); err != nil {
		return nil, err
	}
	normalized := maps.Clone(extra)
	if normalized == nil {
		normalized = make(map[string]any, 1)
	}
	if _, exists := normalized[openAILongContextBillingEnabledKey]; !exists {
		normalized[openAILongContextBillingEnabledKey] = false
	}
	return normalized, nil
}

func normalizeOpenAILongContextBillingUpdateExtra(account *Account, input *UpdateAccountInput) (map[string]any, error) {
	normalized, err := normalizeOpenAILongContextBillingExtra(account.Platform, input.Extra)
	if err != nil || account.Platform != PlatformOpenAI {
		return normalized, err
	}
	_, provided := input.Extra[openAILongContextBillingEnabledKey]
	current, hasCurrent := account.Extra[openAILongContextBillingEnabledKey].(bool)
	if !provided && hasCurrent {
		normalized[openAILongContextBillingEnabledKey] = current
	}
	// Automatic billing-probe enablement is an administrator setting. Preserve
	// it on partial account updates; clients must send an explicit boolean to
	// change it. The probe snapshot itself is runtime-owned and must never be
	// accepted from a stale account form, otherwise a concurrent successful
	// probe can be overwritten by an unrelated edit.
	if value, enabledProvided := input.Extra[UpstreamBillingProbeEnabledExtraKey]; enabledProvided {
		if _, ok := value.(bool); !ok {
			return nil, ErrInvalidUpstreamBillingProbeEnabled
		}
	} else if currentEnabled, ok := account.Extra[UpstreamBillingProbeEnabledExtraKey].(bool); ok {
		normalized[UpstreamBillingProbeEnabledExtraKey] = currentEnabled
	}
	if currentSnapshot, ok := account.Extra[UpstreamBillingProbeExtraKey]; ok {
		normalized[UpstreamBillingProbeExtraKey] = currentSnapshot
	} else {
		delete(normalized, UpstreamBillingProbeExtraKey)
	}
	return normalized, nil
}

// ValidateGrokMediaEligibilityExtra validates the tri-state media routing
// override. JSON null clears the override and returns to automatic detection.
func ValidateGrokMediaEligibilityExtra(platform string, extra map[string]any) error {
	if platform != PlatformGrok || extra == nil {
		return nil
	}
	raw, exists := extra[GrokMediaEligibleExtraKey]
	if !exists || raw == nil {
		return nil
	}
	if _, ok := raw.(bool); !ok {
		return infraerrors.BadRequest("GROK_MEDIA_ELIGIBILITY_INVALID", "grok_media_eligible must be a boolean or null")
	}
	return nil
}

func normalizeGrokMediaEligibilityExtra(platform string, extra map[string]any) (map[string]any, error) {
	if platform != PlatformGrok {
		return extra, nil
	}
	if err := ValidateGrokMediaEligibilityExtra(platform, extra); err != nil {
		return nil, err
	}
	normalized := maps.Clone(extra)
	if normalized != nil && normalized[GrokMediaEligibleExtraKey] == nil {
		delete(normalized, GrokMediaEligibleExtraKey)
	}
	return normalized, nil
}

func normalizeGrokMediaEligibilityUpdateExtra(account *Account, input *UpdateAccountInput, normalized map[string]any) (map[string]any, error) {
	if account == nil || account.Platform != PlatformGrok {
		return normalized, nil
	}
	if err := ValidateGrokMediaEligibilityExtra(account.Platform, input.Extra); err != nil {
		return nil, err
	}
	// The account editor sends this field as a small patch. Merge it with the
	// database copy so a media-policy edit cannot erase runtime observations or
	// unrelated administrator-owned extra fields.
	if len(input.Extra) == 1 {
		if raw, ok := input.Extra[GrokMediaEligibleExtraKey]; ok {
			merged := maps.Clone(account.Extra)
			if merged == nil {
				merged = make(map[string]any, 1)
			}
			if raw == nil {
				delete(merged, GrokMediaEligibleExtraKey)
			} else {
				merged[GrokMediaEligibleExtraKey] = raw
			}
			return merged, nil
		}
	}
	normalized = maps.Clone(normalized)
	if normalized == nil {
		normalized = make(map[string]any)
	}
	// Probes own these fields. The current database values are restored by the
	// update path below; a client payload must never become the returned state.
	delete(normalized, GrokBillingSnapshotExtraKey)
	delete(normalized, GrokQuotaSnapshotExtraKey)
	delete(normalized, GrokModelCatalogExtraKey)
	raw, provided := input.Extra[GrokMediaEligibleExtraKey]
	if provided {
		if raw == nil {
			delete(normalized, GrokMediaEligibleExtraKey)
		}
		return normalized, nil
	}
	if current, ok := account.Extra[GrokMediaEligibleExtraKey].(bool); ok {
		normalized[GrokMediaEligibleExtraKey] = current
	}
	return normalized, nil
}

func reconcileUpstreamBillingProbeEnabled(extra map[string]any, explicit *bool) (*bool, error) {
	raw, exists := extra[UpstreamBillingProbeEnabledExtraKey]
	if !exists {
		return explicit, nil
	}
	enabled, ok := raw.(bool)
	if !ok {
		return nil, ErrInvalidUpstreamBillingProbeEnabled
	}
	if explicit != nil && *explicit != enabled {
		return nil, infraerrors.BadRequest(
			"CONFLICTING_UPSTREAM_BILLING_PROBE_ENABLED",
			"conflicting upstream_billing_probe_enabled values",
		)
	}
	return &enabled, nil
}

func normalizeOpenAIAPIKeyFirstTokenTimeoutStagesExtra(platform, accountType string, extra map[string]any) (map[string]any, error) {
	if extra == nil {
		return nil, nil
	}
	normalized := maps.Clone(extra)
	// The gateway-default marker belonged to the previous UI model. Account
	// policies are now always materialized, so discard stale markers whenever
	// an account Extra payload is normalized.
	delete(normalized, openAIAPIKeyFirstTokenTimeoutPlaceholderUseGatewayDefaultExtraKey)
	delete(normalized, openAIOAuthFirstTokenTimeoutPlaceholderUseGatewayDefaultExtraKey)
	_, stageKeyPresent := normalized[openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey]
	if platform == PlatformOpenAI && accountType == AccountTypeOAuth {
		delete(normalized, openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey)
		if _, oauthStages := normalized[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey]; oauthStages {
			stages, err := NormalizeOpenAIOAuthFirstTokenTimeoutPlaceholderStages(normalized)
			if err != nil {
				return nil, infraerrors.BadRequest("INVALID_OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_STAGES", err.Error())
			}
			encoded := make([]any, len(stages))
			for i, stage := range stages {
				encoded[i] = map[string]any{"stage": stage.Stage, "placeholder_ms": stage.PlaceholderMS, "guard_max_ms": stage.GuardMaxMS}
			}
			normalized[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey] = encoded
			normalized[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey] = stages[0].PlaceholderMS
			normalized[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey] = stages[0].GuardMaxMS
		}
		return normalized, nil
	}
	if platform != PlatformOpenAI || accountType != AccountTypeAPIKey {
		delete(normalized, openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey)
		return normalized, nil
	}
	if !stageKeyPresent {
		return normalized, nil
	}
	stages, err := NormalizeOpenAIFirstTokenTimeoutPlaceholderStages(normalized)
	if err != nil {
		return nil, infraerrors.BadRequest("INVALID_OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_STAGES", err.Error())
	}
	encoded := make([]any, len(stages))
	for i, stage := range stages {
		encoded[i] = map[string]any{"stage": stage.Stage, "placeholder_ms": stage.PlaceholderMS, "guard_max_ms": stage.GuardMaxMS}
	}
	normalized[openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey] = encoded
	// Stage one is the legacy fallback for old nodes and for guard-disabled
	// accounts. New nodes select later stages from the existing guard sample.
	normalized[openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey] = stages[0].PlaceholderMS
	normalized[openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey] = stages[0].GuardMaxMS
	return normalized, nil
}

func hasAnyOpenAIFirstTokenTimeoutUpdate(extra map[string]any) bool {
	for _, key := range []string{
		openAIOAuthChatGPTFirstTokenTimeoutPlaceholderEnabledExtraKey,
		openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey,
		openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabledExtraKey,
		openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey,
		openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey,
		openAIAPIKeyFirstTokenTimeoutPlaceholderEnabledExtraKey,
		openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey,
		openAIAPIKeyFirstTokenTimeoutPlaceholderGuardEnabledExtraKey,
		openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey,
		openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey,
	} {
		if _, exists := extra[key]; exists {
			return true
		}
	}
	return false
}

func hasOpenAIAPIKeyFirstTokenTimeoutUpdate(extra map[string]any) bool {
	for _, key := range []string{
		openAIAPIKeyFirstTokenTimeoutPlaceholderEnabledExtraKey,
		openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey,
		openAIAPIKeyFirstTokenTimeoutPlaceholderGuardEnabledExtraKey,
		openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey,
		openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey,
	} {
		if _, exists := extra[key]; exists {
			return true
		}
	}
	return false
}

func hasOpenAIOAuthFirstTokenTimeoutUpdate(extra map[string]any) bool {
	for _, key := range []string{
		openAIOAuthChatGPTFirstTokenTimeoutPlaceholderEnabledExtraKey,
		openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey,
		openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabledExtraKey,
		openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey,
		openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey,
	} {
		if _, exists := extra[key]; exists {
			return true
		}
	}
	return false
}

func validateOpenAIAPIKeyFirstTokenTimeoutTarget(account *Account, effectiveType string) error {
	if account == nil || !hasAnyOpenAIFirstTokenTimeoutUpdate(account.Extra) {
		return nil
	}
	if account.Platform != PlatformOpenAI || (effectiveType != AccountTypeAPIKey && effectiveType != AccountTypeOAuth) || account.IsImagePoolMode() || account.IsCredentialShadow() {
		return infraerrors.BadRequest(
			"INVALID_OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_STAGES",
			"first-token timeout placeholder settings are only supported for independent OpenAI OAuth/API-key text accounts",
		)
	}
	return nil
}

func validateVideoOverride(account *Account, extra map[string]any) error {
	if account != nil && account.Type == AccountTypeAPIKey {
		nested, _ := extra[PlatformOpenAI].(map[string]any)
		if nested[CodexVideoReadBridgeExtraKey] == true || nested[CodexVideoReadBridgeLegacyExtraKey] == true || extra[CodexVideoReadBridgeLegacyExtraKey] == true {
			return infraerrors.BadRequest("INVALID_VIDEO_READ_CONFIG", "Use the API key video relay switch")
		}
		if raw := extra[CodexVideoReadBridgeExtraKey]; raw != nil {
			if enabled, ok := raw.(bool); !ok || (enabled && (!account.HasVideoRelayKey() || !account.SupportsVideoRelay())) {
				return infraerrors.BadRequest("INVALID_VIDEO_READ_CONFIG", "Video relay requires an independent OpenAI API key with Responses and a relay URL")
			}
		}
		return nil
	}
	if nested, ok := extra[PlatformOpenAI].(map[string]any); ok {
		for _, k := range []string{CodexVideoReadBridgeExtraKey, CodexVideoReadBridgeLegacyExtraKey} {
			if v, exists := nested[k]; exists && v != nil {
				enabled, valid := v.(bool)
				if !valid || (enabled && !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead)) {
					return infraerrors.BadRequest("INVALID_VIDEO_READ_CONFIG", "video_read requires a direct OpenAI OAuth account")
				}
			}
		}
	}
	for _, key := range []string{CodexVideoReadBridgeExtraKey, CodexVideoReadBridgeLegacyExtraKey} {
		raw, exists := extra[key]
		if !exists || raw == nil {
			continue
		}
		enabled, ok := raw.(bool)
		if !ok || (enabled && !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead)) {
			return infraerrors.BadRequest("INVALID_VIDEO_READ_CONFIG", "video_read requires a direct OpenAI OAuth account")
		}
	}
	return nil
}

func (s *adminServiceImpl) CreateAccount(ctx context.Context, input *CreateAccountInput) (*Account, error) {
	stripOpenCodeGoUsageManagedKeys(input.Extra)
	if err := validateSeedanceCredentialPatch(input.Credentials); err != nil {
		return nil, infraerrors.BadRequest("INVALID_SEEDANCE_CONFIG", err.Error())
	}
	requestedProbeEnabled, err := reconcileUpstreamBillingProbeEnabled(input.Extra, input.ProbeEnabled)
	if err != nil {
		return nil, err
	}
	// Validate against the raw payload before platform-specific normalization,
	// which intentionally strips unsupported OpenAI-only keys.
	createCandidate := &Account{
		Platform:    input.Platform,
		Type:        input.Type,
		Credentials: input.Credentials,
		Extra:       input.Extra,
	}
	if err := validateAdditionalProviderAccount(createCandidate); err != nil {
		return nil, err
	}
	if err := normalizeVertexGeminiCredentials(createCandidate); err != nil {
		return nil, infraerrors.BadRequest("INVALID_VERTEX_AUTH", err.Error())
	}
	if err := normalizeGeminiCacheCredentials(createCandidate); err != nil {
		return nil, infraerrors.BadRequest("INVALID_GEMINI_CACHE_CAPABILITY", err.Error())
	}
	if input.Platform == PlatformTypeSafe {
		if input.Type != AccountTypeAPIKey {
			return nil, infraerrors.BadRequest("INVALID_TYPESAFE_ACCOUNT", "TypeSafe accounts require type apikey")
		}
		if strings.TrimSpace((&Account{Credentials: input.Credentials}).GetTypeSafeAPIKey()) == "" {
			return nil, infraerrors.BadRequest("INVALID_TYPESAFE_ACCOUNT", "TypeSafe accounts require an API key")
		}
	}
	if err := validateOpenAIAPIKeyFirstTokenTimeoutTarget(createCandidate, input.Type); err != nil {
		return nil, err
	}
	if IsAdditionalAPIKeyProvider(input.Platform) {
		for key := range input.Extra {
			if key == modelRateLimitsKey || strings.HasPrefix(key, input.Platform+"_") {
				delete(input.Extra, key)
			}
		}
	}
	accountExtra, err := normalizeOpenAILongContextBillingExtra(input.Platform, input.Extra)
	if err != nil {
		return nil, err
	}
	accountExtra, err = normalizeOpenAIIgnoreDefaultServiceTierDowngradeExtra(input.Platform, input.Type, accountExtra, createCandidate.GetOpenAIBaseURL())
	if err != nil {
		return nil, err
	}
	accountExtra, err = normalizeGrokMediaEligibilityExtra(input.Platform, accountExtra)
	if err != nil {
		return nil, err
	}
	accountExtra, err = normalizeOpenAIAPIKeyFirstTokenTimeoutStagesExtra(input.Platform, input.Type, accountExtra)
	if err != nil {
		return nil, err
	}
	accountExtra, err = normalizeAdaptiveUpstreamMultiplierFactorExtra(accountExtra)
	if err != nil {
		return nil, err
	}
	accountExtra = prepareCodexFingerprintExtraForCreate(input.Platform, input.Type, accountExtra)
	if input.Platform == PlatformOpenCodeGo {
		if err := NormalizeOpenCodeProtocolRulesCredentials(input.Credentials); err != nil {
			return nil, infraerrors.BadRequest("INVALID_OPENCODE_PROTOCOL_RULES", err.Error())
		}
	}
	accountExtra, input.Credentials = normalizeCNProviderStoredConfig(input.Platform, accountExtra, input.Credentials)
	// Quota and billing observations are runtime-owned. Never accept a
	// client-provided snapshot on create; only the tri-state override is
	// administrator input.
	if accountExtra != nil {
		accountExtra = maps.Clone(accountExtra)
		delete(accountExtra, GrokBillingSnapshotExtraKey)
		delete(accountExtra, GrokQuotaSnapshotExtraKey)
		delete(accountExtra, GrokModelCatalogExtraKey)
		delete(accountExtra, AnthropicModelContextWindowsExtraKey)
		delete(accountExtra, UpstreamBillingProbeEnabledExtraKey)
		delete(accountExtra, UpstreamBillingRateSyncEnabledExtraKey)
		delete(accountExtra, UpstreamBillingProbeExtraKey)
		delete(accountExtra, ManualUpstreamMultiplierExtraKey)
	}
	// 绑定分组
	groupIDs := input.GroupIDs
	// 如果没有指定分组,自动绑定对应平台的默认分组
	if len(groupIDs) == 0 && !input.SkipDefaultGroupBind {
		defaultGroupName := input.Platform + "-default"
		groups, err := s.groupRepo.ListActiveByPlatform(ctx, input.Platform)
		if err == nil {
			for _, g := range groups {
				if g.Name == defaultGroupName {
					groupIDs = []int64{g.ID}
					break
				}
			}
		}
	}

	// 检查混合渠道风险（除非用户已确认）
	if len(groupIDs) > 0 && !input.SkipMixedChannelCheck {
		if err := s.checkMixedChannelRisk(ctx, 0, input.Platform, groupIDs); err != nil {
			return nil, err
		}
	}
	if err := NormalizeHeaderOverrideCredentials(input.Credentials); err != nil {
		return nil, err
	}

	account := &Account{
		Name:        input.Name,
		Notes:       normalizeAccountNotes(input.Notes),
		Platform:    input.Platform,
		Type:        input.Type,
		Credentials: input.Credentials,
		Extra:       accountExtra,
		ProxyID:     input.ProxyID,
		Concurrency: input.Concurrency,
		Priority:    input.Priority,
		Status:      StatusActive,
		Schedulable: true,
	}
	if requestedProbeEnabled != nil && *requestedProbeEnabled {
		if !isUpstreamBillingProbeAccount(account) {
			return nil, ErrUpstreamBillingProbeAccountInvalid
		}
		if account.Extra == nil {
			account.Extra = make(map[string]any)
		}
		account.Extra[UpstreamBillingProbeEnabledExtraKey] = true
	}
	// 预计算固定时间重置的下次重置时间
	if account.Extra != nil {
		if err := ValidateQuotaResetConfig(account.Extra); err != nil {
			return nil, err
		}
		ComputeQuotaResetAt(account.Extra)
	}
	if input.ExpiresAt != nil && *input.ExpiresAt > 0 {
		expiresAt := time.Unix(*input.ExpiresAt, 0)
		account.ExpiresAt = &expiresAt
	}
	if input.AutoPauseOnExpired != nil {
		account.AutoPauseOnExpired = *input.AutoPauseOnExpired
	} else {
		account.AutoPauseOnExpired = true
	}
	if input.RateMultiplier != nil {
		if *input.RateMultiplier < 0 {
			return nil, errors.New("rate_multiplier must be >= 0")
		}
		account.RateMultiplier = input.RateMultiplier
	}
	if input.LoadFactor != nil && *input.LoadFactor > 0 {
		if *input.LoadFactor > 10000 {
			return nil, errors.New("load_factor must be <= 10000")
		}
		account.LoadFactor = input.LoadFactor
	}
	if err := validateVideoOverride(account, account.Extra); err != nil {
		return nil, err
	}
	if err := s.accountRepo.Create(ctx, account); err != nil {
		return nil, err
	}

	// 绑定分组
	if len(groupIDs) > 0 {
		if err := s.accountRepo.BindGroups(ctx, account.ID, groupIDs); err != nil {
			return nil, err
		}
	}

	// OAuth 账号：创建后异步设置隐私。
	// 使用 Ensure（幂等）而非 Force：新建账号 Extra 为空时效果相同，但更安全。
	if account.Type == AccountTypeOAuth {
		switch account.Platform {
		case PlatformOpenAI:
			go func() {
				defer func() {
					if r := recover(); r != nil {
						slog.Error("create_account_openai_privacy_panic", "account_id", account.ID, "recover", r)
					}
				}()
				s.EnsureOpenAIPrivacy(context.Background(), account)
			}()
		case PlatformAntigravity:
			go func() {
				defer func() {
					if r := recover(); r != nil {
						slog.Error("create_account_antigravity_privacy_panic", "account_id", account.ID, "recover", r)
					}
				}()
				s.EnsureAntigravityPrivacy(context.Background(), account)
			}()
		}
	}

	return account, nil
}

func (s *adminServiceImpl) UpdateAccount(ctx context.Context, id int64, input *UpdateAccountInput) (*Account, error) {
	stripOpenCodeGoUsageManagedKeys(input.Extra)
	if err := validateSeedanceCredentialPatch(input.Credentials); err != nil {
		return nil, infraerrors.BadRequest("INVALID_SEEDANCE_CONFIG", err.Error())
	}
	account, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load account %d for update: %w", id, err)
	}
	previousOpenAIBaseURL := account.GetOpenAIBaseURL()
	effectiveAccountType := account.Type
	if input.Type != "" {
		effectiveAccountType = input.Type
	}
	if account.Platform == PlatformTypeSafe && effectiveAccountType != AccountTypeAPIKey {
		return nil, infraerrors.BadRequest("INVALID_TYPESAFE_ACCOUNT", "TypeSafe accounts require type apikey")
	}
	requestedProbeEnabledUpdate := input.ProbeEnabled
	requestedRateSyncEnabledUpdate := input.RateSyncEnabled
	currentProbeEnabled := account.IsUpstreamBillingProbeEnabled()
	currentRateSyncEnabled := upstreamBillingRateSyncEnabled(account)
	manualOverrideRequested := false
	if input.Extra != nil {
		if raw, provided := input.Extra[ManualUpstreamMultiplierExtraKey]; provided && raw != nil {
			if value, ok := resolveAccountExtraNumber(map[string]any{ManualUpstreamMultiplierExtraKey: raw}, ManualUpstreamMultiplierExtraKey); ok {
				manualOverrideRequested = accountUpstreamBillingProbeUnsupported(account) && value >= 0 && value <= adaptiveUpstreamMultiplierFactorMax && value != 1 && !math.IsNaN(value) && !math.IsInf(value, 0)
			}
		}
	}
	guardCapableAccount := IsUpstreamBillingProbeIdentity(account.Platform, effectiveAccountType)
	hasConfiguredGuardGroup := func(groupIDs []int64) (bool, error) {
		selected := make(map[int64]struct{}, len(groupIDs))
		for _, groupID := range groupIDs {
			if groupID > 0 {
				selected[groupID] = struct{}{}
			}
		}
		if s.groupRepo != nil {
			for groupID := range selected {
				group, loadErr := s.groupRepo.GetByIDLite(ctx, groupID)
				if loadErr != nil {
					return false, loadErr
				}
				if group != nil && group.Platform == account.Platform && IsUpstreamBillingProbeIdentity(group.Platform, AccountTypeAPIKey) && (group.UpstreamBillingGuardMaxMultiplier != nil || group.UpstreamBillingGuardMinMultiplier != nil) {
					return true, nil
				}
			}
			return false, nil
		}
		for _, binding := range account.AccountGroups {
			if _, ok := selected[binding.GroupID]; ok {
				if _, _, configured := binding.EffectiveUpstreamBillingGuardBounds(); configured {
					return true, nil
				}
			}
		}
		return false, nil
	}
	if input.UpstreamBillingGuardEnabled != nil && *input.UpstreamBillingGuardEnabled {
		if !guardCapableAccount {
			return nil, ErrUpstreamBillingProbeAccountInvalid
		}
		_, manualOverrideActive := accountManualUpstreamMultiplier(account)
		if !manualOverrideRequested && !manualOverrideActive {
			enabled := true
			requestedProbeEnabledUpdate = &enabled
		}
	}
	if !guardCapableAccount {
		account.UpstreamBillingGuardEnabled = false
	}
	desiredGuardEnabled := account.UpstreamBillingGuardEnabled
	if input.UpstreamBillingGuardEnabled != nil {
		desiredGuardEnabled = guardCapableAccount && *input.UpstreamBillingGuardEnabled
	}
	var normalizedExtra map[string]any
	var rawFactor any
	factorProvided := false
	var rawManualMultiplier any
	manualMultiplierProvided := false
	adaptiveFactorOnlyExtraUpdate := false
	if input.Extra != nil {
		if hasAnyOpenAIFirstTokenTimeoutUpdate(input.Extra) {
			candidate := *account
			candidate.Extra = input.Extra
			if err := validateOpenAIAPIKeyFirstTokenTimeoutTarget(&candidate, effectiveAccountType); err != nil {
				return nil, err
			}
		}
		normalizedExtra, err = normalizeOpenAILongContextBillingUpdateExtra(account, input)
		if err != nil {
			return nil, err
		}
		serviceTierCandidate := *account
		serviceTierCandidate.Type = effectiveAccountType
		if len(input.Credentials) > 0 {
			serviceTierCandidate.Credentials = MergePreservingSensitiveCreds(account.Credentials, input.Credentials)
		}
		normalizedExtra, err = normalizeOpenAIIgnoreDefaultServiceTierDowngradeUpdateExtra(
			account,
			effectiveAccountType,
			normalizedExtra,
			serviceTierCandidate.GetOpenAIBaseURL(),
		)
		if err != nil {
			return nil, err
		}
		normalizedExtra, err = normalizeGrokMediaEligibilityUpdateExtra(account, input, normalizedExtra)
		if err != nil {
			return nil, err
		}
		normalizedExtra, err = normalizeOpenAIAPIKeyFirstTokenTimeoutStagesExtra(account.Platform, effectiveAccountType, normalizedExtra)
		if err != nil {
			return nil, err
		}
		rawFactor, factorProvided = input.Extra[AdaptiveUpstreamMultiplierFactorExtraKey]
		normalizedExtra, err = normalizeAdaptiveUpstreamMultiplierFactorUpdateExtra(account, normalizedExtra, factorProvided, rawFactor)
		if err != nil {
			return nil, err
		}
		rawManualMultiplier, manualMultiplierProvided = input.Extra[ManualUpstreamMultiplierExtraKey]
		normalizedExtra, err = normalizeManualUpstreamMultiplierExtra(account, normalizedExtra, manualMultiplierProvided, rawManualMultiplier)
		if err != nil {
			return nil, err
		}
		if raw, exists := normalizedExtra[UpstreamBillingProbeEnabledExtraKey]; exists {
			enabled, ok := raw.(bool)
			if !ok {
				return nil, ErrInvalidUpstreamBillingProbeEnabled
			}
			if requestedProbeEnabledUpdate != nil && *requestedProbeEnabledUpdate != enabled {
				return nil, infraerrors.BadRequest("CONFLICTING_UPSTREAM_BILLING_PROBE_ENABLED", "conflicting upstream_billing_probe_enabled values")
			}
			requestedProbeEnabledUpdate = &enabled
		}
		if raw, exists := normalizedExtra[UpstreamBillingRateSyncEnabledExtraKey]; exists {
			enabled, ok := raw.(bool)
			if !ok {
				return nil, infraerrors.BadRequest("INVALID_UPSTREAM_BILLING_RATE_SYNC_ENABLED", "upstream_billing_rate_sync_enabled must be a boolean")
			}
			if requestedRateSyncEnabledUpdate != nil && *requestedRateSyncEnabledUpdate != enabled {
				return nil, infraerrors.BadRequest("CONFLICTING_UPSTREAM_BILLING_RATE_SYNC_ENABLED", "conflicting upstream_billing_rate_sync_enabled values")
			}
			requestedRateSyncEnabledUpdate = &enabled
		}
		delete(normalizedExtra, UpstreamBillingProbeEnabledExtraKey)
		delete(normalizedExtra, UpstreamBillingRateSyncEnabledExtraKey)
		delete(normalizedExtra, UpstreamBillingProbeExtraKey)
		if factorProvided || manualMultiplierProvided {
			requestedFactor := float64(1)
			if factorProvided && rawFactor != nil {
				requestedFactor, _ = resolveAccountExtraNumber(normalizedExtra, AdaptiveUpstreamMultiplierFactorExtraKey)
			}
			probeSettingsUnchanged := (requestedProbeEnabledUpdate == nil || *requestedProbeEnabledUpdate == currentProbeEnabled) &&
				(requestedRateSyncEnabledUpdate == nil || *requestedRateSyncEnabledUpdate == currentRateSyncEnabled)
			adaptiveFactorOnlyExtraUpdate = probeSettingsUnchanged &&
				((factorProvided && math.Abs(requestedFactor-accountAdaptiveUpstreamMultiplierFactor(account)) > 1e-12) || manualMultiplierProvided) &&
				adaptiveFactorOnlyExtraChange(account.Extra, normalizedExtra)
		}
	}
	wasOveragesEnabled := account.IsOveragesEnabled()
	clearRuntimeBlock := false
	if account.IsCredentialShadow() {
		if input.Type != "" && input.Type != account.Type {
			return nil, infraerrors.New(http.StatusBadRequest, "SPARK_SHADOW_IMMUTABLE_TYPE", "spark shadow account type cannot be changed")
		}
		if input.ProxyID != nil {
			return nil, infraerrors.New(http.StatusBadRequest, "SPARK_SHADOW_PROXY_INHERITED", "spark shadow proxy is inherited from its parent")
		}
	}

	if input.Name != "" {
		account.Name = input.Name
	}
	if input.Type != "" {
		if input.Type != account.Type {
			clearRuntimeBlock = true
		}
		account.Type = input.Type
	}
	if input.UpstreamBillingGuardEnabled != nil {
		account.UpstreamBillingGuardEnabled = guardCapableAccount && *input.UpstreamBillingGuardEnabled
	}
	if input.Notes != nil {
		account.Notes = normalizeAccountNotes(input.Notes)
	}
	if account.IsCredentialShadow() && input.Credentials != nil {
		account.Credentials = sanitizeSparkShadowCredentials(input.Credentials)
	} else if len(input.Credentials) > 0 {
		clearRuntimeBlock = true
		// 敏感子键采用"incoming 没提供就保留"的合并语义：前端响应已脱敏，
		// 全对象 PUT 编辑时不会再带回 token，避免覆盖时清空已有凭证。
		account.Credentials = MergePreservingSensitiveCreds(account.Credentials, input.Credentials)
		if err := normalizeVertexGeminiCredentials(account); err != nil {
			return nil, infraerrors.BadRequest("INVALID_VERTEX_AUTH", err.Error())
		}
		if err := normalizeGeminiCacheCredentials(account); err != nil {
			return nil, infraerrors.BadRequest("INVALID_GEMINI_CACHE_CAPABILITY", err.Error())
		}
		if err := NormalizeHeaderOverrideCredentials(account.Credentials); err != nil {
			return nil, err
		}
	}
	providerCandidate := account
	if account.Platform == PlatformOllamaCloud && input.Extra != nil {
		candidate := *account
		candidate.Extra = normalizedExtra
		providerCandidate = &candidate
	}
	if err := validateAdditionalProviderAccount(providerCandidate); err != nil {
		return nil, err
	}
	// Re-check after applying the candidate credentials. A single update may
	// turn a normal API-key account into an image-pool account; that final
	// identity must not accept a policy that the runtime intentionally ignores.
	if input.Extra != nil && hasAnyOpenAIFirstTokenTimeoutUpdate(input.Extra) {
		candidate := *account
		candidate.Extra = input.Extra
		if err := validateOpenAIAPIKeyFirstTokenTimeoutTarget(&candidate, account.Type); err != nil {
			return nil, err
		}
	}
	// Extra 使用 map：需要区分“未提供(nil)”与“显式清空({})”。
	// 关闭配额限制时前端会删除 quota_* 键并提交 extra:{}，此时也必须落库。
	if input.Extra != nil {
		if !adaptiveFactorOnlyExtraUpdate {
			clearRuntimeBlock = true
		}
		delete(normalizedExtra, AnthropicModelContextWindowsExtraKey)
		// 保留配额用量字段，防止编辑账号时意外重置
		for _, key := range []string{
			"quota_used", "quota_daily_used", "quota_daily_start", "quota_weekly_used", "quota_weekly_start",
			GrokBillingSnapshotExtraKey, GrokQuotaSnapshotExtraKey, GrokModelCatalogExtraKey,
		} {
			if v, ok := account.Extra[key]; ok {
				normalizedExtra[key] = v
			}
		}
		account.Extra = prepareCodexFingerprintExtraForUpdate(account, normalizedExtra)
		if account.Platform == PlatformAntigravity && wasOveragesEnabled && !account.IsOveragesEnabled() {
			delete(account.Extra, "antigravity_credits_overages") // 清理旧版 overages 运行态
			// 清除 AICredits 限流 key
			if rawLimits, ok := account.Extra[modelRateLimitsKey].(map[string]any); ok {
				delete(rawLimits, creditsExhaustedKey)
			}
		}
		if account.Platform == PlatformAntigravity && !wasOveragesEnabled && account.IsOveragesEnabled() {
			delete(account.Extra, modelRateLimitsKey)
			delete(account.Extra, "antigravity_credits_overages") // 清理旧版 overages 运行态
		}
		// 校验并预计算固定时间重置的下次重置时间
		if err := ValidateQuotaResetConfig(account.Extra); err != nil {
			return nil, err
		}
		ComputeQuotaResetAt(account.Extra)
	}
	if input.Extra == nil {
		account.Extra = prepareCodexFingerprintExtraForUpdate(account, account.Extra)
	}
	tierDowngradeExplicitlyProvided := input.Extra != nil
	if tierDowngradeExplicitlyProvided {
		_, tierDowngradeExplicitlyProvided = input.Extra[OpenAIIgnoreDefaultServiceTierDowngradeExtraKey]
	}
	if account.Extra != nil && account.Extra[OpenAIIgnoreDefaultServiceTierDowngradeExtraKey] == true {
		if account.Type != AccountTypeAPIKey ||
			!isCustomOpenAIServiceTierEndpoint(account.GetOpenAIBaseURL()) {
			delete(account.Extra, OpenAIIgnoreDefaultServiceTierDowngradeExtraKey)
		} else if !tierDowngradeExplicitlyProvided && strings.TrimSpace(previousOpenAIBaseURL) != strings.TrimSpace(account.GetOpenAIBaseURL()) {
			delete(account.Extra, OpenAIIgnoreDefaultServiceTierDowngradeExtraKey)
		} else if err := ValidateOpenAIIgnoreDefaultServiceTierDowngradeExtra(account.Platform, account.Type, account.Extra, account.GetOpenAIBaseURL()); err != nil {
			return nil, err
		}
	}
	// Canonicalize domestic protocol fields after both credential and Extra
	// merges. This also covers credential-only edits, which otherwise could
	// leave legacy api_protocol/api_base_urls fields behind indefinitely.
	if account.IsCNProvider() && (input.Extra != nil || len(input.Credentials) > 0) {
		if _, extraProtocolSubmitted := input.Extra[cnAPIProtocolExtraKey]; !extraProtocolSubmitted {
			if requestedProtocol, submitted := input.Credentials["api_protocol"]; submitted {
				if account.Extra == nil {
					account.Extra = make(map[string]any)
				}
				account.Extra[cnAPIProtocolExtraKey] = requestedProtocol
			}
		}
		if _, extraBaseURLsSubmitted := input.Extra[cnAPIBaseURLsExtraKey]; !extraBaseURLsSubmitted {
			if requestedBaseURLs, submitted := input.Credentials["api_base_urls"]; submitted {
				if account.Extra == nil {
					account.Extra = make(map[string]any)
				}
				account.Extra[cnAPIBaseURLsExtraKey] = requestedBaseURLs
			}
		}
		account.Extra, account.Credentials = normalizeCNProviderStoredConfig(account.Platform, account.Extra, account.Credentials)
		if account.IsOpenCodeGo() {
			if err := NormalizeOpenCodeProtocolRulesCredentials(account.Credentials); err != nil {
				return nil, infraerrors.BadRequest("INVALID_OPENCODE_PROTOCOL_RULES", err.Error())
			}
		}
	}
	if requestedRateSyncEnabledUpdate != nil && *requestedRateSyncEnabledUpdate {
		if requestedProbeEnabledUpdate != nil && !*requestedProbeEnabledUpdate {
			return nil, infraerrors.BadRequest(
				"UPSTREAM_BILLING_RATE_SYNC_REQUIRES_PROBE",
				"upstream billing rate sync requires upstream billing probe",
			)
		}
		enabled := true
		requestedProbeEnabledUpdate = &enabled
	}
	if requestedProbeEnabledUpdate != nil && !*requestedProbeEnabledUpdate {
		disabled := false
		requestedRateSyncEnabledUpdate = &disabled
	}
	effectiveProbeEnabled := currentProbeEnabled
	if requestedProbeEnabledUpdate != nil {
		effectiveProbeEnabled = *requestedProbeEnabledUpdate
	}
	effectiveRateSyncEnabled := currentRateSyncEnabled
	if requestedRateSyncEnabledUpdate != nil {
		effectiveRateSyncEnabled = *requestedRateSyncEnabledUpdate
	}
	if !effectiveProbeEnabled {
		effectiveRateSyncEnabled = false
	}
	if !guardCapableAccount {
		// An identity change away from an eligible API-key account disables its
		// probe-owned settings. Only reject an explicit attempt to keep either
		// setting enabled on the ineligible final identity.
		if (requestedProbeEnabledUpdate != nil && *requestedProbeEnabledUpdate) ||
			(requestedRateSyncEnabledUpdate != nil && *requestedRateSyncEnabledUpdate) {
			return nil, ErrUpstreamBillingProbeAccountInvalid
		}
		disabled := false
		requestedProbeEnabledUpdate = &disabled
		requestedRateSyncEnabledUpdate = &disabled
		effectiveProbeEnabled = false
		effectiveRateSyncEnabled = false
	}
	if desiredGuardEnabled && !effectiveProbeEnabled {
		if _, manual := accountManualUpstreamMultiplier(account); !manual && !manualOverrideRequested {
			return nil, ErrUpstreamBillingProbeRequiredByGuard
		}
	}
	if account.Extra == nil && (requestedProbeEnabledUpdate != nil || requestedRateSyncEnabledUpdate != nil) {
		account.Extra = make(map[string]any)
	}
	if requestedProbeEnabledUpdate != nil {
		account.Extra[UpstreamBillingProbeEnabledExtraKey] = *requestedProbeEnabledUpdate
	}
	if requestedRateSyncEnabledUpdate != nil {
		account.Extra[UpstreamBillingRateSyncEnabledExtraKey] = *requestedRateSyncEnabledUpdate
	}
	if input.ProxyID != nil {
		clearRuntimeBlock = true
		// 0 表示清除代理（前端发送 0 而不是 null 来表达清除意图）
		if *input.ProxyID == 0 {
			account.ProxyID = nil
		} else {
			account.ProxyID = input.ProxyID
		}
		account.Proxy = nil // 清除关联对象，防止 GORM Save 时根据 Proxy.ID 覆盖 ProxyID
	}
	// 只在指针非 nil 时更新 Concurrency（支持设置为 0）
	if input.Concurrency != nil {
		account.Concurrency = *input.Concurrency
	}
	// 只在指针非 nil 时更新 Priority（支持设置为 0）
	if input.Priority != nil {
		account.Priority = *input.Priority
	}
	if input.RateMultiplier != nil {
		if *input.RateMultiplier < 0 {
			return nil, errors.New("rate_multiplier must be >= 0")
		}
		if effectiveRateSyncEnabled {
			return nil, ErrUpstreamBillingRateSyncConflict
		}
		account.RateMultiplier = input.RateMultiplier
	}
	if input.LoadFactor != nil {
		if *input.LoadFactor <= 0 {
			account.LoadFactor = nil // 0 或负数表示清除
		} else if *input.LoadFactor > 10000 {
			return nil, errors.New("load_factor must be <= 10000")
		} else {
			account.LoadFactor = input.LoadFactor
		}
	}
	if input.Status != "" {
		if input.Status != account.Status {
			clearRuntimeBlock = true
		}
		account.Status = input.Status
	}
	if input.ExpiresAt != nil {
		if *input.ExpiresAt <= 0 {
			account.ExpiresAt = nil
		} else {
			expiresAt := time.Unix(*input.ExpiresAt, 0)
			account.ExpiresAt = &expiresAt
		}
	}
	if input.AutoPauseOnExpired != nil {
		account.AutoPauseOnExpired = *input.AutoPauseOnExpired
	}

	// 先验证分组是否存在（在任何写操作之前）
	if input.GroupIDs != nil {
		if err := s.validateGroupIDsExist(ctx, *input.GroupIDs); err != nil {
			return nil, err
		}

		// 检查混合渠道风险（除非用户已确认）
		if !input.SkipMixedChannelCheck {
			if err := s.checkMixedChannelRisk(ctx, account.ID, account.Platform, *input.GroupIDs); err != nil {
				return nil, err
			}
		}
	}
	if input.UpstreamBillingGuardGroupLimits != nil || input.UpstreamBillingGuardGroupMinLimits != nil {
		if (input.UpstreamBillingGuardGroupLimits != nil && len(*input.UpstreamBillingGuardGroupLimits) > 0 || input.UpstreamBillingGuardGroupMinLimits != nil && len(*input.UpstreamBillingGuardGroupMinLimits) > 0) && !guardCapableAccount {
			return nil, ErrUpstreamBillingProbeAccountInvalid
		}
		selectedGroupIDs := account.GroupIDs
		if input.GroupIDs != nil {
			selectedGroupIDs = *input.GroupIDs
		} else if len(selectedGroupIDs) == 0 {
			selectedGroupIDs = make([]int64, 0, len(account.AccountGroups))
			for _, binding := range account.AccountGroups {
				selectedGroupIDs = append(selectedGroupIDs, binding.GroupID)
			}
		}
		selected := make(map[int64]struct{}, len(selectedGroupIDs))
		for _, groupID := range selectedGroupIDs {
			if groupID > 0 {
				selected[groupID] = struct{}{}
			}
		}
		groupBounds := func(groupID int64) (*float64, *float64, bool, error) {
			var groupLimit, groupMin *float64
			validPlatformGroup := false
			if s.groupRepo != nil {
				group, loadErr := s.groupRepo.GetByIDLite(ctx, groupID)
				if loadErr != nil {
					return nil, nil, false, loadErr
				}
				if group != nil && group.Platform == account.Platform && IsUpstreamBillingProbeIdentity(group.Platform, AccountTypeAPIKey) {
					validPlatformGroup = true
					groupLimit = group.UpstreamBillingGuardMaxMultiplier
					groupMin = group.UpstreamBillingGuardMinMultiplier
				}
			} else {
				for i := range account.AccountGroups {
					binding := &account.AccountGroups[i]
					if binding.GroupID != groupID {
						continue
					}
					if binding.Group != nil {
						// A hydrated group is authoritative, including a non-OpenAI
						// group or an explicit nil policy. Do not fall through to the
						// legacy effective field in either case.
						if binding.Group.Platform == account.Platform && IsUpstreamBillingProbeIdentity(binding.Group.Platform, AccountTypeAPIKey) {
							validPlatformGroup = true
							groupLimit = binding.Group.UpstreamBillingGuardMaxMultiplier
							groupMin = binding.Group.UpstreamBillingGuardMinMultiplier
						}
					} else if binding.GroupPolicyLoaded {
						validPlatformGroup = true
						groupLimit = binding.GroupUpstreamBillingGuardMaxMultiplier
						groupMin = binding.GroupUpstreamBillingGuardMinMultiplier
					} else if binding.UpstreamBillingGuardMaxMultiplier != nil || binding.UpstreamBillingGuardMinMultiplier != nil {
						// Compatibility for unit stubs and pre-upgrade snapshots.
						validPlatformGroup = true
						groupLimit = binding.UpstreamBillingGuardMaxMultiplier
						groupMin = binding.UpstreamBillingGuardMinMultiplier
					}
					break
				}
			}
			return groupMin, groupLimit, validPlatformGroup, nil
		}
		validateOverride := func(groupID int64, override float64, lower bool) error {
			if groupID <= 0 || override < 0 || math.IsNaN(override) || math.IsInf(override, 0) {
				return ErrInvalidUpstreamBillingGuardGroupLimits
			}
			if _, bound := selected[groupID]; !bound {
				return ErrInvalidUpstreamBillingGuardGroupLimits
			}
			groupMin, groupLimit, validPlatformGroup, loadErr := groupBounds(groupID)
			if loadErr != nil {
				return loadErr
			}
			if !validPlatformGroup || (lower && groupMin == nil) || (!lower && groupLimit == nil) || (!lower && override > *groupLimit) || (lower && override < *groupMin) {
				return ErrInvalidUpstreamBillingGuardGroupLimits
			}
			return nil
		}
		if input.UpstreamBillingGuardGroupLimits != nil {
			for groupID, override := range *input.UpstreamBillingGuardGroupLimits {
				if err := validateOverride(groupID, override, false); err != nil {
					return nil, err
				}
			}
		}
		if input.UpstreamBillingGuardGroupMinLimits != nil {
			for groupID, override := range *input.UpstreamBillingGuardGroupMinLimits {
				if err := validateOverride(groupID, override, true); err != nil {
					return nil, err
				}
			}
		}

		// Each override can tighten its own side while still crossing the other
		// effective bound. Validate the proposed pair before the atomic write so
		// malformed intervals cannot silently disable group protection.
		touched := make(map[int64]struct{})
		if input.UpstreamBillingGuardGroupLimits != nil {
			for groupID := range *input.UpstreamBillingGuardGroupLimits {
				touched[groupID] = struct{}{}
			}
		}
		if input.UpstreamBillingGuardGroupMinLimits != nil {
			for groupID := range *input.UpstreamBillingGuardGroupMinLimits {
				touched[groupID] = struct{}{}
			}
		}
		for groupID := range touched {
			groupMin, groupMax, validPlatformGroup, loadErr := groupBounds(groupID)
			if loadErr != nil {
				return nil, loadErr
			}
			if !validPlatformGroup {
				return nil, ErrInvalidUpstreamBillingGuardGroupLimits
			}
			var currentMinOverride, currentMaxOverride *float64
			for i := range account.AccountGroups {
				if account.AccountGroups[i].GroupID == groupID {
					currentMinOverride = account.AccountGroups[i].UpstreamBillingGuardOverrideMinMultiplier
					currentMaxOverride = account.AccountGroups[i].UpstreamBillingGuardOverrideMaxMultiplier
					break
				}
			}
			minOverride, maxOverride := currentMinOverride, currentMaxOverride
			if input.UpstreamBillingGuardGroupMinLimits != nil {
				minOverride = nil
				if value, ok := (*input.UpstreamBillingGuardGroupMinLimits)[groupID]; ok {
					valueCopy := value
					minOverride = &valueCopy
				}
			}
			if input.UpstreamBillingGuardGroupLimits != nil {
				maxOverride = nil
				if value, ok := (*input.UpstreamBillingGuardGroupLimits)[groupID]; ok {
					valueCopy := value
					maxOverride = &valueCopy
				}
			}
			effectiveMin, effectiveMax := groupMin, groupMax
			if minOverride != nil && effectiveMin != nil && *minOverride >= *effectiveMin {
				effectiveMin = minOverride
			}
			if maxOverride != nil && effectiveMax != nil && *maxOverride <= *effectiveMax {
				effectiveMax = maxOverride
			}
			if guardBoundsInvalid(effectiveMin, effectiveMax) {
				return nil, ErrInvalidUpstreamBillingGuardGroupLimits
			}
		}
	}
	if input.UpstreamBillingGuardEnabled != nil && *input.UpstreamBillingGuardEnabled {
		hasConfiguredLimit := false
		if input.GroupIDs == nil {
			hasConfiguredLimit = account.HasUpstreamBillingGuardGroupLimit()
		} else {
			hasConfiguredLimit, err = hasConfiguredGuardGroup(*input.GroupIDs)
			if err != nil {
				return nil, err
			}
		}
		if !hasConfiguredLimit {
			return nil, ErrUpstreamBillingGuardRequiresGroupLimit
		}
	}
	// Removing the last protected group must not leave a misleading enabled
	// master switch. Group thresholds remain authoritative and are unchanged.
	if input.GroupIDs != nil && account.UpstreamBillingGuardEnabled {
		hasConfiguredLimit, checkErr := hasConfiguredGuardGroup(*input.GroupIDs)
		if checkErr != nil {
			return nil, checkErr
		}
		if !hasConfiguredLimit {
			account.UpstreamBillingGuardEnabled = false
		}
	}
	propagateProxyAtomically := input.ProxyID != nil && !account.IsCredentialShadow()
	needsAtomicGroupConfig := input.GroupIDs != nil || input.UpstreamBillingGuardGroupLimits != nil || input.UpstreamBillingGuardGroupMinLimits != nil || propagateProxyAtomically
	if err := validateVideoOverride(account, account.Extra); err != nil {
		return nil, err
	}
	usedAtomicGroupConfig := false
	if needsAtomicGroupConfig {
		if updater, ok := s.accountRepo.(AccountGroupBillingBoundsRepository); ok {
			if err := updater.UpdateAccountWithGroupConfigAndBillingSettingsWithBounds(ctx, account, input.GroupIDs, input.UpstreamBillingGuardGroupLimits, input.UpstreamBillingGuardGroupMinLimits, propagateProxyAtomically, requestedProbeEnabledUpdate, requestedRateSyncEnabledUpdate, input.RateMultiplier); err != nil {
				return nil, fmt.Errorf("update account %d group billing configuration: %w", account.ID, err)
			}
			usedAtomicGroupConfig = true
		}
	}
	// The legacy atomic interfaces cannot persist minimum overrides. When a
	// minimum map is present, fall through to the explicit compatibility path
	// below unless the bounds-aware repository handled the whole update.
	if needsAtomicGroupConfig && !usedAtomicGroupConfig && input.UpstreamBillingGuardGroupMinLimits == nil {
		if updater, ok := s.accountRepo.(AccountGroupBillingSettingsRepository); ok {
			if err := updater.UpdateAccountWithGroupConfigAndBillingSettings(
				ctx,
				account,
				input.GroupIDs,
				input.UpstreamBillingGuardGroupLimits,
				propagateProxyAtomically,
				requestedProbeEnabledUpdate,
				requestedRateSyncEnabledUpdate,
				input.RateMultiplier,
			); err != nil {
				return nil, fmt.Errorf("update account %d group billing configuration: %w", account.ID, err)
			}
			usedAtomicGroupConfig = true
		} else if updater, ok := s.accountRepo.(interface {
			UpdateAccountWithGroupConfig(context.Context, *Account, *[]int64, *map[int64]float64, bool) error
		}); ok {
			if err := updater.UpdateAccountWithGroupConfig(
				ctx, account, input.GroupIDs, input.UpstreamBillingGuardGroupLimits, propagateProxyAtomically,
			); err != nil {
				return nil, fmt.Errorf("update account %d group configuration: %w", account.ID, err)
			}
			usedAtomicGroupConfig = true
		}
	}
	if !usedAtomicGroupConfig {
		if updater, ok := s.accountRepo.(AccountBillingSettingsRepository); ok {
			if err := updater.UpdateWithAccountBillingSettings(
				ctx, account, requestedProbeEnabledUpdate, requestedRateSyncEnabledUpdate, input.RateMultiplier,
			); err != nil {
				return nil, fmt.Errorf("update account %d billing settings: %w", account.ID, err)
			}
		} else if err := s.accountRepo.Update(ctx, account); err != nil {
			return nil, fmt.Errorf("update account %d: %w", account.ID, err)
		}
	}
	if propagateProxyAtomically && !usedAtomicGroupConfig {
		if err := propagateAccountProxyToShadows(ctx, s.accountRepo, account.ID, account.ProxyID); err != nil {
			return nil, fmt.Errorf("propagate proxy for account %d: %w", account.ID, err)
		}
	}

	// Repositories without the optional atomic updater retain the legacy path.
	if !usedAtomicGroupConfig && input.GroupIDs != nil {
		if err := s.accountRepo.BindGroups(ctx, account.ID, *input.GroupIDs); err != nil {
			return nil, fmt.Errorf("bind groups for account %d: %w", account.ID, err)
		}
	}
	if !usedAtomicGroupConfig && input.UpstreamBillingGuardGroupLimits != nil {
		guardUpdater, ok := s.accountRepo.(interface {
			UpdateUpstreamBillingGuardGroupLimits(context.Context, int64, map[int64]float64) error
		})
		if !ok {
			return nil, errors.New("account repository does not support billing guard group overrides")
		}
		if err := guardUpdater.UpdateUpstreamBillingGuardGroupLimits(ctx, account.ID, *input.UpstreamBillingGuardGroupLimits); err != nil {
			return nil, fmt.Errorf("update account %d billing guard group overrides: %w", account.ID, err)
		}
	}
	if !usedAtomicGroupConfig && input.UpstreamBillingGuardGroupMinLimits != nil {
		guardUpdater, ok := s.accountRepo.(interface {
			UpdateUpstreamBillingGuardGroupMinLimits(context.Context, int64, map[int64]float64) error
		})
		if !ok {
			return nil, errors.New("account repository does not support billing guard group minimum overrides")
		}
		if err := guardUpdater.UpdateUpstreamBillingGuardGroupMinLimits(ctx, account.ID, *input.UpstreamBillingGuardGroupMinLimits); err != nil {
			return nil, fmt.Errorf("update account %d billing guard group minimum overrides: %w", account.ID, err)
		}
	}
	if clearRuntimeBlock {
		if err := s.clearAccountRuntimeSchedulingBlock(ctx, account.ID); err != nil {
			return nil, fmt.Errorf("clear account %d runtime state: %w", account.ID, err)
		}
	}

	// 重新查询以确保返回完整数据（包括正确的 Proxy 关联对象）
	updated, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("reload account %d after update: %w", id, err)
	}
	return updated, nil
}

// UpdateAccountExtra 仅对 Extra JSONB 做 key 级合并，避免覆盖其它运行态键
// （如 model_rate_limits / passive_usage_* 等）。
func (s *adminServiceImpl) UpdateAccountExtra(ctx context.Context, id int64, updates map[string]any) error {
	stripOpenCodeGoUsageManagedKeys(updates)
	if models, exists := updates["allowed_models"]; exists {
		account, err := s.accountRepo.GetByID(ctx, id)
		if err != nil {
			return err
		}
		if account.Platform == PlatformOllamaCloud {
			candidate := *account
			candidate.Extra = map[string]any{"allowed_models": models}
			if err := validateOllamaCloudModels(&candidate); err != nil {
				return err
			}
		}
	}
	if ShouldEnsureCodexFingerprintSeedForExtraUpdates(updates) {
		account, err := s.accountRepo.GetByID(ctx, id)
		if err != nil {
			return err
		}
		updates = prepareCodexFingerprintExtraForUpdate(account, updates)
	}
	_, factorChanged := updates[AdaptiveUpstreamMultiplierFactorExtraKey]
	delete(updates, UpstreamBillingProbeEnabledExtraKey)
	delete(updates, UpstreamBillingRateSyncEnabledExtraKey)
	delete(updates, UpstreamBillingProbeExtraKey)
	var err error
	if raw, exists := updates[AdaptiveUpstreamMultiplierFactorExtraKey]; exists && raw == nil {
		updates[AdaptiveUpstreamMultiplierFactorExtraKey] = float64(1)
	}
	updates, err = normalizeAdaptiveUpstreamMultiplierFactorExtra(updates)
	if err != nil {
		return err
	}
	if hasCNProviderStoredConfigUpdate(updates, nil, nil) {
		account, err := s.accountRepo.GetByID(ctx, id)
		if err != nil {
			return err
		}
		if account.IsCNProvider() {
			clearBaseURLs := isEmptyCNBaseURLs(updates[cnAPIBaseURLsExtraKey])
			updates, _ = normalizeCNProviderStoredConfigForAccount(account, updates, nil)
			if clearBaseURLs {
				updates[cnAPIBaseURLsExtraKey] = nil
			}
		}
	}
	if _, exists := updates[openAILongContextBillingEnabledKey]; exists {
		account, err := s.accountRepo.GetByID(ctx, id)
		if err != nil {
			return err
		}
		if err := ValidateOpenAILongContextBillingExtra(account.Platform, updates); err != nil {
			return err
		}
	}
	if _, exists := updates[OpenAIIgnoreDefaultServiceTierDowngradeExtraKey]; exists {
		account, err := s.accountRepo.GetByID(ctx, id)
		if err != nil {
			return err
		}
		if err := ValidateOpenAIIgnoreDefaultServiceTierDowngradeExtra(account.Platform, account.Type, updates, account.GetOpenAIBaseURL()); err != nil {
			return err
		}
	}
	if hasAnyOpenAIFirstTokenTimeoutUpdate(updates) {
		account, err := s.accountRepo.GetByID(ctx, id)
		if err != nil {
			return err
		}
		candidate := *account
		candidate.Extra = updates
		if err := validateOpenAIAPIKeyFirstTokenTimeoutTarget(&candidate, account.Type); err != nil {
			return err
		}
		stageKey := openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey
		if account.IsOpenAIOAuth() {
			stageKey = openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey
		}
		if _, hasStages := updates[stageKey]; hasStages {
			merged := maps.Clone(account.Extra)
			if merged == nil {
				merged = make(map[string]any)
			}
			for key, value := range updates {
				merged[key] = value
			}
			normalized, err := normalizeOpenAIAPIKeyFirstTokenTimeoutStagesExtra(account.Platform, account.Type, merged)
			if err != nil {
				return err
			}
			keys := []string{openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey, openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey, openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey}
			if account.IsOpenAIOAuth() {
				keys = []string{openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey, openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey, openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey}
			}
			for _, key := range keys {
				updates[key] = normalized[key]
			}
		}
	}
	if len(updates) == 0 {
		return nil
	}
	if err := s.accountRepo.UpdateExtra(ctx, id, updates); err != nil {
		return err
	}
	if factorChanged {
		return s.reconcileUpstreamRateAfterFactorChange(ctx, []int64{id})
	}
	return nil
}

// reconcileUpstreamRateAfterFactorChange immediately refreshes an auto-synced
// account from its raw probe payload after the conversion factor changes.
func (s *adminServiceImpl) reconcileUpstreamRateAfterFactorChange(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	reconciler, ok := s.accountRepo.(AccountUpstreamRateReconciler)
	if !ok {
		return nil
	}
	return reconciler.ReconcileUpstreamBillingRates(ctx, ids)
}

func bulkUpdateDisablesUpstreamBillingProbe(extra map[string]any, removeKeys []string) (bool, error) {
	if value, exists := extra[UpstreamBillingProbeEnabledExtraKey]; exists {
		enabled, ok := value.(bool)
		if !ok {
			return false, ErrInvalidUpstreamBillingProbeEnabled
		}
		if !enabled {
			return true, nil
		}
	}
	for _, key := range removeKeys {
		if strings.TrimSpace(key) == UpstreamBillingProbeEnabledExtraKey {
			return true, nil
		}
	}
	return false, nil
}

// BulkUpdateAccounts updates multiple accounts in one request.
// It merges credentials/extra keys instead of overwriting the whole object.
func (s *adminServiceImpl) BulkUpdateAccounts(ctx context.Context, input *BulkUpdateAccountsInput) (*BulkUpdateAccountsResult, error) {
	stripOpenCodeGoUsageManagedKeys(input.Extra)
	if err := validateSeedanceCredentialPatch(input.Credentials); err != nil {
		return nil, infraerrors.BadRequest("INVALID_SEEDANCE_CONFIG", err.Error())
	}
	var err error
	if err := NormalizeOpenCodeProtocolRulesCredentials(input.Credentials); err != nil {
		return nil, infraerrors.BadRequest("INVALID_OPENCODE_PROTOCOL_RULES", err.Error())
	}
	if raw, exists := input.Extra[AdaptiveUpstreamMultiplierFactorExtraKey]; exists && raw == nil {
		input.Extra[AdaptiveUpstreamMultiplierFactorExtraKey] = float64(1)
	}
	input.Extra, err = normalizeAdaptiveUpstreamMultiplierFactorExtra(input.Extra)
	if err != nil {
		return nil, err
	}
	_, hasStages := input.Extra[openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey]
	_, hasOAuthStages := input.Extra[openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey]
	hasAPIKeyFirstTokenTimeoutUpdate := hasOpenAIAPIKeyFirstTokenTimeoutUpdate(input.Extra)
	hasOAuthFirstTokenTimeoutUpdate := hasOpenAIOAuthFirstTokenTimeoutUpdate(input.Extra)
	// Removal-only bulk edits are generic cleanup operations and must remain
	// valid for accounts that never supported this OpenAI-only policy.
	hasAPIKeyFirstTokenTimeoutValueUpdate := hasAPIKeyFirstTokenTimeoutUpdate
	if hasStages {
		normalized, err := normalizeOpenAIAPIKeyFirstTokenTimeoutStagesExtra(PlatformOpenAI, AccountTypeAPIKey, input.Extra)
		if err != nil {
			return nil, err
		}
		input.Extra = normalized
	}
	if hasOAuthStages {
		normalized, err := normalizeOpenAIAPIKeyFirstTokenTimeoutStagesExtra(PlatformOpenAI, AccountTypeOAuth, input.Extra)
		if err != nil {
			return nil, err
		}
		input.Extra = normalized
	}
	requestedProbeEnabled, err := reconcileUpstreamBillingProbeEnabled(input.Extra, input.ProbeEnabled)
	if err != nil {
		return nil, err
	}
	legacyProbeDisable := false
	filteredRemoveKeys := make([]string, 0, len(input.ExtraRemoveKeys))
	for _, key := range input.ExtraRemoveKeys {
		if IsOpenCodeGoUsageManagedKey(strings.TrimSpace(key)) {
			continue
		}
		switch strings.TrimSpace(key) {
		case UpstreamBillingProbeEnabledExtraKey:
			legacyProbeDisable = true
		case UpstreamBillingRateSyncEnabledExtraKey, UpstreamBillingProbeExtraKey:
			// Probe settings and snapshots are service-owned. Keep them out of the
			// generic JSONB removal path so their invariants remain atomic.
		default:
			filteredRemoveKeys = append(filteredRemoveKeys, key)
		}
	}
	for _, key := range []string{
		openAIAPIKeyFirstTokenTimeoutPlaceholderEnabledExtraKey,
		openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey,
		openAIAPIKeyFirstTokenTimeoutPlaceholderGuardEnabledExtraKey,
		openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey,
	} {
		if _, exists := input.Extra[key]; exists {
			hasAPIKeyFirstTokenTimeoutUpdate = true
			break
		}
	}
	if !hasAPIKeyFirstTokenTimeoutUpdate && !hasOAuthFirstTokenTimeoutUpdate {
		for _, key := range filteredRemoveKeys {
			switch strings.TrimSpace(key) {
			case openAIAPIKeyFirstTokenTimeoutPlaceholderEnabledExtraKey,
				openAIAPIKeyFirstTokenTimeoutPlaceholderMsExtraKey,
				openAIAPIKeyFirstTokenTimeoutPlaceholderGuardEnabledExtraKey,
				openAIAPIKeyFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey,
				openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey:
				hasAPIKeyFirstTokenTimeoutUpdate = true
			case openAIOAuthChatGPTFirstTokenTimeoutPlaceholderEnabledExtraKey,
				openAIOAuthChatGPTFirstTokenTimeoutPlaceholderMsExtraKey,
				openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardEnabledExtraKey,
				openAIOAuthChatGPTFirstTokenTimeoutPlaceholderGuardMaxMsExtraKey,
				openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey:
				hasOAuthFirstTokenTimeoutUpdate = true
			}
		}
	}
	if !hasOAuthStages && hasOAuthFirstTokenTimeoutUpdate {
		hasStageRemoval := false
		for _, key := range filteredRemoveKeys {
			if strings.TrimSpace(key) == openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey {
				hasStageRemoval = true
				break
			}
		}
		if !hasStageRemoval {
			filteredRemoveKeys = append(filteredRemoveKeys, openAIOAuthChatGPTFirstTokenTimeoutPlaceholderStagesExtraKey)
		}
	}
	// New clients submit the complete staged policy. Legacy clients only know
	// the scalar controls, so a scalar-only edit must still remove any stored
	// later stages instead of leaving stale thresholds active.
	if !hasStages && hasAPIKeyFirstTokenTimeoutUpdate {
		hasStageRemoval := false
		for _, key := range filteredRemoveKeys {
			if strings.TrimSpace(key) == openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey {
				hasStageRemoval = true
				break
			}
		}
		if !hasStageRemoval {
			filteredRemoveKeys = append(filteredRemoveKeys, openAIAPIKeyFirstTokenTimeoutPlaceholderStagesExtraKey)
		}
	}
	if legacyProbeDisable {
		if requestedProbeEnabled != nil && *requestedProbeEnabled {
			return nil, infraerrors.BadRequest(
				"CONFLICTING_UPSTREAM_BILLING_PROBE_ENABLED",
				"conflicting upstream_billing_probe_enabled values",
			)
		}
		disabled := false
		requestedProbeEnabled = &disabled
	}
	input.ProbeEnabled = requestedProbeEnabled
	input.ExtraRemoveKeys = filteredRemoveKeys
	input.Extra = maps.Clone(input.Extra)
	delete(input.Extra, UpstreamBillingProbeEnabledExtraKey)
	delete(input.Extra, UpstreamBillingRateSyncEnabledExtraKey)
	delete(input.Extra, UpstreamBillingProbeExtraKey)
	if len(input.AccountIDs) == 0 && input.Filters != nil {
		accountIDs, err := s.resolveBulkUpdateTargetIDs(ctx, input.Filters)
		if err != nil {
			return nil, err
		}
		input.AccountIDs = accountIDs
	}

	result := &BulkUpdateAccountsResult{
		SuccessIDs: make([]int64, 0, len(input.AccountIDs)),
		FailedIDs:  make([]int64, 0, len(input.AccountIDs)),
		Results:    make([]BulkUpdateAccountResult, 0, len(input.AccountIDs)),
	}

	if len(input.AccountIDs) == 0 {
		return result, nil
	}
	if input.GroupIDs != nil {
		if err := s.validateGroupIDsExist(ctx, *input.GroupIDs); err != nil {
			return nil, err
		}
	}

	needMixedChannelCheck := input.GroupIDs != nil && !input.SkipMixedChannelCheck
	_, hasLongContextBillingUpdate := input.Extra[openAILongContextBillingEnabledKey]
	tierOverride, hasTierDowngradeUpdate := input.Extra[OpenAIIgnoreDefaultServiceTierDowngradeExtraKey]
	if hasTierDowngradeUpdate {
		if _, ok := tierOverride.(bool); !ok {
			return nil, invalidOpenAIRelayTierOverride()
		}
	}
	modelFilter, hasModelFilterUpdate := input.Extra["openai_passthrough_model_filter"]
	if hasModelFilterUpdate {
		if _, ok := modelFilter.(bool); !ok {
			return nil, infraerrors.BadRequest("INVALID_OPENAI_PASSTHROUGH_MODEL_FILTER", "model filter must be a boolean")
		}
	}
	probeDisableRequested := input.ProbeEnabled != nil && !*input.ProbeEnabled
	hasCNConfigUpdate := hasCNProviderStoredConfigUpdate(input.Extra, input.Credentials, input.ExtraRemoveKeys)

	// 预加载账号平台信息（混合渠道检查需要）。
	platformByID := map[int64]string{}
	var cachedTargets []*Account
	hasVideoUpdate := input.Extra[PlatformOpenAI] != nil || input.Extra[CodexVideoReadBridgeExtraKey] != nil || input.Extra[CodexVideoReadBridgeLegacyExtraKey] != nil
	if hasVideoUpdate || needMixedChannelCheck || hasLongContextBillingUpdate || hasTierDowngradeUpdate || hasModelFilterUpdate || hasAPIKeyFirstTokenTimeoutValueUpdate || hasOAuthFirstTokenTimeoutUpdate || input.ProbeEnabled != nil || input.RateMultiplier != nil || hasCNConfigUpdate {
		accounts, err := s.accountRepo.GetByIDs(ctx, input.AccountIDs)
		if err != nil {
			return nil, err
		}
		cachedTargets = accounts
		for _, account := range accounts {
			if account != nil {
				platformByID[account.ID] = account.Platform
				candidate := *account
				if hasVideoUpdate || hasTierDowngradeUpdate {
					candidate.Credentials = cloneAccountCredentials(account.Credentials)
					for _, key := range input.CredentialsRemoveKeys {
						delete(candidate.Credentials, strings.TrimSpace(key))
					}
					maps.Copy(candidate.Credentials, input.Credentials)
				}
				if hasVideoUpdate {
					if err := validateVideoOverride(&candidate, input.Extra); err != nil {
						return nil, err
					}
				}
				if hasTierDowngradeUpdate {
					if candidate.IsShadow() {
						return nil, infraerrors.BadRequest("OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_ACCOUNT_INVALID", "service-tier downgrade override requires an independent API-key account")
					}
					if err := ValidateOpenAIIgnoreDefaultServiceTierDowngradeExtra(
						account.Platform,
						account.Type,
						input.Extra,
						candidate.GetOpenAIBaseURL(),
					); err != nil {
						return nil, err
					}
				}
				if hasModelFilterUpdate && (!(account.IsOpenAIOAuthLike() || account.IsOpenAIApiKey()) || account.IsShadow() || account.IsImagePoolMode()) {
					return nil, infraerrors.BadRequest("INVALID_OPENAI_PASSTHROUGH_MODEL_FILTER", "model filtering requires an independent OpenAI text account")
				}
				if hasAPIKeyFirstTokenTimeoutValueUpdate && (account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey || account.IsImagePoolMode() || account.IsCredentialShadow()) {
					return nil, infraerrors.BadRequest(
						"INVALID_OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_STAGES",
						"first-token timeout placeholder settings are only supported for independent OpenAI API-key text accounts",
					)
				}
				if hasOAuthFirstTokenTimeoutUpdate && (account.Platform != PlatformOpenAI || account.Type != AccountTypeOAuth || account.IsImagePoolMode() || account.IsCredentialShadow()) {
					return nil, infraerrors.BadRequest(
						"INVALID_OPENAI_FIRST_TOKEN_TIMEOUT_PLACEHOLDER_STAGES",
						"first-token timeout placeholder settings are only supported for independent OpenAI OAuth text accounts",
					)
				}
				if hasLongContextBillingUpdate && account.Platform == PlatformOpenAI {
					if err := ValidateOpenAILongContextBillingExtra(account.Platform, input.Extra); err != nil {
						return nil, err
					}
				}
				if input.ProbeEnabled != nil && *input.ProbeEnabled && !isUpstreamBillingProbeAccount(account) {
					return nil, ErrUpstreamBillingProbeAccountInvalid
				}
				if probeDisableRequested && account.UpstreamBillingGuardEnabled {
					return nil, ErrUpstreamBillingProbeRequiredByGuard
				}
			}
		}
	}

	// 预检查混合渠道风险：在任何写操作之前，若发现风险立即返回错误。
	if needMixedChannelCheck {
		for _, accountID := range input.AccountIDs {
			platform := platformByID[accountID]
			if platform == "" {
				continue
			}
			if err := s.checkMixedChannelRisk(ctx, accountID, platform, *input.GroupIDs); err != nil {
				return nil, err
			}
		}
	}

	if input.RateMultiplier != nil {
		if *input.RateMultiplier < 0 {
			return nil, errors.New("rate_multiplier must be >= 0")
		}
		syncEnabledCount := 0
		for _, account := range cachedTargets {
			if upstreamBillingRateSyncEnabled(account) {
				syncEnabledCount++
			}
		}
		if syncEnabledCount > 0 {
			return nil, ErrUpstreamBillingRateSyncBulkConflict.WithMetadata(map[string]string{
				"count": strconv.Itoa(syncEnabledCount),
			})
		}
	}
	if err := NormalizeHeaderOverrideCredentials(input.Credentials); err != nil {
		return nil, err
	}

	// Prepare bulk updates for columns and JSONB fields.
	repoUpdates := AccountBulkUpdate{
		Credentials:           input.Credentials,
		CredentialsRemoveKeys: input.CredentialsRemoveKeys,
		Extra:                 input.Extra,
		ExtraRemoveKeys:       input.ExtraRemoveKeys,
	}
	if hasTierDowngradeUpdate && tierOverride == false {
		delete(repoUpdates.Extra, OpenAIIgnoreDefaultServiceTierDowngradeExtraKey)
		repoUpdates.ExtraRemoveKeys = append(repoUpdates.ExtraRemoveKeys, OpenAIIgnoreDefaultServiceTierDowngradeExtraKey)
	}
	if input.ProbeEnabled != nil {
		if repoUpdates.Extra == nil {
			repoUpdates.Extra = make(map[string]any)
		}
		repoUpdates.Extra[UpstreamBillingProbeEnabledExtraKey] = *input.ProbeEnabled
		if !*input.ProbeEnabled {
			repoUpdates.Extra[UpstreamBillingRateSyncEnabledExtraKey] = false
		}
	}
	if input.Name != "" {
		repoUpdates.Name = &input.Name
	}
	if input.ProxyID != nil {
		repoUpdates.ProxyID = input.ProxyID
	}
	if input.Concurrency != nil {
		repoUpdates.Concurrency = input.Concurrency
	}
	if input.Priority != nil {
		repoUpdates.Priority = input.Priority
	}
	if input.RateMultiplier != nil {
		repoUpdates.RateMultiplier = input.RateMultiplier
	}
	if input.LoadFactor != nil {
		if *input.LoadFactor <= 0 {
			repoUpdates.LoadFactor = nil // 0 或负数表示清除
		} else if *input.LoadFactor > 10000 {
			return nil, errors.New("load_factor must be <= 10000")
		} else {
			repoUpdates.LoadFactor = input.LoadFactor
		}
	}
	if input.Status != "" {
		repoUpdates.Status = &input.Status
	}
	if input.Schedulable != nil {
		repoUpdates.Schedulable = input.Schedulable
	}

	normalIDs := append([]int64(nil), input.AccountIDs...)
	shadowIDs := []int64(nil)
	if shouldSplitShadowBulkUpdate(input) {
		accounts, err := s.accountRepo.GetByIDs(ctx, input.AccountIDs)
		if err != nil {
			return nil, err
		}
		known := make(map[int64]*Account, len(accounts))
		allowedModels, updatesAllowedModels := input.Extra["allowed_models"]
		removesAllowedModels := slices.ContainsFunc(input.ExtraRemoveKeys, func(key string) bool {
			return strings.TrimSpace(key) == "allowed_models"
		})
		for _, account := range accounts {
			if account != nil {
				changesCredentials := len(input.Credentials) > 0 || len(input.CredentialsRemoveKeys) > 0
				changesOllamaModels := account.Platform == PlatformOllamaCloud && (updatesAllowedModels || removesAllowedModels)
				if IsAdditionalAPIKeyProvider(account.Platform) && (changesCredentials || changesOllamaModels) {
					candidate := *account
					candidate.Credentials = cloneAccountCredentials(account.Credentials)
					for _, key := range input.CredentialsRemoveKeys {
						delete(candidate.Credentials, strings.TrimSpace(key))
					}
					maps.Copy(candidate.Credentials, input.Credentials)
					if changesOllamaModels {
						// A removed or JSON-null list inherits the platform defaults.
						candidate.Extra = map[string]any{"allowed_models": allowedModels}
					}
					if err := validateAdditionalProviderAccount(&candidate); err != nil {
						return nil, err
					}
				}
				known[account.ID] = account
			}
		}
		normalIDs = normalIDs[:0]
		for _, accountID := range input.AccountIDs {
			account := known[accountID]
			if account != nil && account.IsCredentialShadow() {
				shadowIDs = append(shadowIDs, accountID)
				continue
			}
			normalIDs = append(normalIDs, accountID)
		}
	}

	// Run bulk update for column/jsonb fields first. Domestic protocol fields
	// are normalized per platform so mixed selections cannot persist CN-only
	// settings on OpenAI or Anthropic accounts.
	if len(normalIDs) > 0 && hasCNConfigUpdate {
		accountByID := make(map[int64]*Account, len(cachedTargets))
		for _, account := range cachedTargets {
			if account != nil {
				accountByID[account.ID] = account
			}
		}
		type normalizedBulkUpdateGroup struct {
			ids     []int64
			updates AccountBulkUpdate
		}
		groups := make(map[string]*normalizedBulkUpdateGroup)
		groupOrder := make([]string, 0, 4)
		for _, accountID := range normalIDs {
			account := accountByID[accountID]
			updates := normalizeBulkUpdateForAccount(account, repoUpdates)
			groupKey := "non-cn"
			if account != nil && account.IsCNProvider() {
				_, hasLegacyProtocol := updates.Credentials["api_protocol"]
				_, hasLegacyBaseURLs := updates.Credentials["api_base_urls"]
				groupKey = account.Platform + "\x00" + valueAsString(updates.Extra[cnAPIProtocolExtraKey]) +
					"\x00" + strconv.FormatBool(hasLegacyProtocol) + "\x00" + strconv.FormatBool(hasLegacyBaseURLs)
				// Different modes/endpoints must not inherit the first account's
				// normalized update just because the protocol is the same.
				payload, err := json.Marshal(updates)
				if err != nil {
					return nil, err
				}
				groupKey += "\x00" + string(payload)
			}
			group := groups[groupKey]
			if group == nil {
				group = &normalizedBulkUpdateGroup{updates: updates}
				groups[groupKey] = group
				groupOrder = append(groupOrder, groupKey)
			}
			group.ids = append(group.ids, accountID)
		}
		for _, groupKey := range groupOrder {
			group := groups[groupKey]
			if group.updates.IsZero() {
				continue
			}
			if _, err := s.accountRepo.BulkUpdate(ctx, group.ids, group.updates); err != nil {
				return nil, err
			}
		}
	} else if len(normalIDs) > 0 {
		if _, err := s.accountRepo.BulkUpdate(ctx, normalIDs, repoUpdates); err != nil {
			return nil, err
		}
	}
	if len(shadowIDs) > 0 {
		shadowUpdates := sanitizeShadowBulkUpdate(repoUpdates)
		if !shadowUpdates.IsZero() {
			if _, err := s.accountRepo.BulkUpdate(ctx, shadowIDs, shadowUpdates); err != nil {
				return nil, err
			}
		}
	}
	if _, factorChanged := input.Extra[AdaptiveUpstreamMultiplierFactorExtraKey]; factorChanged && len(normalIDs) > 0 {
		if err := s.reconcileUpstreamRateAfterFactorChange(ctx, normalIDs); err != nil {
			return nil, err
		}
	}
	if input.ProxyID != nil {
		proxyID := input.ProxyID
		if *input.ProxyID == 0 {
			proxyID = nil
		}
		for _, accountID := range normalIDs {
			if err := propagateAccountProxyToShadows(ctx, s.accountRepo, accountID, proxyID); err != nil {
				return nil, err
			}
		}
	}
	// Handle group bindings per account (requires individual operations).
	clearRuntimeBlock := len(input.Credentials) > 0 || (input.Schedulable != nil && !*input.Schedulable)
	for _, accountID := range input.AccountIDs {
		entry := BulkUpdateAccountResult{AccountID: accountID}
		var entryErr error

		if input.GroupIDs != nil {
			if err := s.accountRepo.BindGroups(ctx, accountID, *input.GroupIDs); err != nil {
				entryErr = errors.Join(entryErr, fmt.Errorf("bind groups: %w", err))
			}
		}
		if clearRuntimeBlock {
			if err := s.clearAccountRuntimeSchedulingBlock(ctx, accountID); err != nil {
				entryErr = errors.Join(entryErr, fmt.Errorf("clear runtime state: %w", err))
			}
		}

		entry.Success = entryErr == nil
		if entryErr != nil {
			entry.Error = entryErr.Error()
			result.Failed++
			result.FailedIDs = append(result.FailedIDs, accountID)
		} else {
			result.Success++
			result.SuccessIDs = append(result.SuccessIDs, accountID)
		}
		result.Results = append(result.Results, entry)
	}

	return result, nil
}

func shouldSplitShadowBulkUpdate(input *BulkUpdateAccountsInput) bool {
	if input == nil {
		return false
	}
	return input.ProxyID != nil ||
		len(input.Credentials) > 0 ||
		len(input.CredentialsRemoveKeys) > 0 ||
		len(input.Extra) > 0 ||
		len(input.ExtraRemoveKeys) > 0
}

func sanitizeShadowBulkUpdate(updates AccountBulkUpdate) AccountBulkUpdate {
	out := updates
	out.ProxyID = nil
	out.Extra = nil
	out.ExtraRemoveKeys = nil
	out.Credentials = nil
	out.CredentialsRemoveKeys = nil
	if updates.Credentials != nil {
		if _, ok := updates.Credentials["model_mapping"]; ok {
			out.Credentials = sanitizeSparkShadowCredentials(updates.Credentials)
		}
	}
	return out
}

func (s *adminServiceImpl) resolveBulkUpdateTargetIDs(ctx context.Context, filters *BulkUpdateAccountFilters) ([]int64, error) {
	if filters == nil {
		return nil, nil
	}

	groupID := int64(0)
	switch strings.TrimSpace(filters.Group) {
	case "":
	case "ungrouped":
		groupID = AccountListGroupUngrouped
	default:
		parsedGroupID, err := strconv.ParseInt(strings.TrimSpace(filters.Group), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid group filter: %w", err)
		}
		groupID = parsedGroupID
	}

	const pageSize = 500
	page := 1
	accountIDs := make([]int64, 0, pageSize)

	for {
		accounts, total, err := s.ListAccounts(
			ctx,
			page,
			pageSize,
			filters.Platform,
			filters.Type,
			filters.Status,
			filters.Search,
			groupID,
			filters.PrivacyMode,
			filters.PoolMode,
			"",
			"",
		)
		if err != nil {
			return nil, err
		}
		for _, account := range accounts {
			accountIDs = append(accountIDs, account.ID)
		}
		if int64(len(accountIDs)) >= total || len(accounts) == 0 {
			return accountIDs, nil
		}
		page++
	}
}

func (s *adminServiceImpl) DeleteAccount(ctx context.Context, id int64) error {
	shadows, err := listSparkShadowsByParent(ctx, s.accountRepo, id)
	if err != nil {
		return fmt.Errorf("list spark shadows for cascade delete: %w", err)
	}
	for _, shadow := range shadows {
		if shadow == nil {
			continue
		}
		if err := s.accountRepo.Delete(ctx, shadow.ID); err != nil {
			return fmt.Errorf("cascade delete spark shadow %d: %w", shadow.ID, err)
		}
	}
	if err := s.accountRepo.Delete(ctx, id); err != nil {
		return err
	}
	return nil
}

func (s *adminServiceImpl) RefreshAccountCredentials(ctx context.Context, id int64) (*Account, error) {
	account, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	// TODO: Implement refresh logic
	return account, nil
}

func (s *adminServiceImpl) ClearAccountError(ctx context.Context, id int64) (*Account, error) {
	if err := s.accountRepo.ClearError(ctx, id); err != nil {
		return nil, err
	}
	if err := s.accountRepo.ClearRateLimit(ctx, id); err != nil {
		return nil, err
	}
	if err := s.accountRepo.ClearAntigravityQuotaScopes(ctx, id); err != nil {
		return nil, err
	}
	if err := s.accountRepo.ClearModelRateLimits(ctx, id); err != nil {
		return nil, err
	}
	if err := s.accountRepo.ClearTempUnschedulable(ctx, id); err != nil {
		return nil, err
	}
	if err := s.clearAccountRuntimeSchedulingBlock(ctx, id); err != nil {
		return nil, err
	}
	return s.accountRepo.GetByID(ctx, id)
}

func (s *adminServiceImpl) RevertAccountProxyFallback(ctx context.Context, id int64) error {
	if err := s.accountRepo.RevertProxyFallback(ctx, id); err != nil {
		return err
	}
	account, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	return propagateAccountProxyToShadows(ctx, s.accountRepo, id, account.ProxyID)
}

// CreateShadow creates a spark-dimension shadow account for an OpenAI OAuth parent.
func (s *adminServiceImpl) CreateShadow(ctx context.Context, parentID int64, opts ShadowOptions) (*Account, error) {
	parent, err := s.accountRepo.GetByID(ctx, parentID)
	if err != nil {
		return nil, err
	}
	if !parent.IsOpenAIOAuth() {
		return nil, infraerrors.New(http.StatusBadRequest, "SPARK_SHADOW_INVALID_PARENT", "spark shadow requires an OpenAI OAuth parent account")
	}
	if parent.IsCredentialShadow() {
		return nil, infraerrors.New(http.StatusBadRequest, "SPARK_SHADOW_PARENT_IS_SHADOW", "spark shadow parent must be a real account")
	}
	shadows, err := listSparkShadowsByParent(ctx, s.accountRepo, parentID)
	if err != nil {
		return nil, err
	}
	if len(shadows) > 0 {
		return nil, infraerrors.New(http.StatusConflict, "SPARK_SHADOW_ALREADY_EXISTS", "parent account already has a spark shadow account")
	}

	groupIDs := append([]int64(nil), opts.GroupIDs...)
	if len(groupIDs) > 0 {
		if err := s.validateGroupIDsExist(ctx, groupIDs); err != nil {
			return nil, err
		}
	} else if len(parent.GroupIDs) > 0 {
		groupIDs = append(groupIDs, parent.GroupIDs...)
	} else if s.groupRepo != nil {
		if groups, err := s.groupRepo.ListActiveByPlatform(ctx, PlatformOpenAI); err == nil {
			for _, g := range groups {
				if g.Name == PlatformOpenAI+"-default" {
					groupIDs = []int64{g.ID}
					break
				}
			}
		}
	}

	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = parent.Name + " (Spark)"
	}
	if runes := []rune(name); len(runes) > 100 {
		name = string(runes[:100])
	}
	concurrency := opts.Concurrency
	if concurrency <= 0 {
		concurrency = parent.Concurrency
	}
	priority := opts.Priority
	if priority <= 0 {
		priority = parent.Priority
	}

	shadow := &Account{
		Name:        name,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Credentials: sanitizeSparkShadowCredentials(nil),
		Extra: map[string]any{
			openAILongContextBillingEnabledKey: parent.IsOpenAILongContextBillingEnabled(),
		},
		ProxyID:         parent.ProxyID,
		Concurrency:     concurrency,
		Priority:        priority,
		Status:          StatusActive,
		Schedulable:     true,
		ParentAccountID: &parentID,
		QuotaDimension:  QuotaDimensionSpark,
	}
	if err := s.accountRepo.Create(ctx, shadow); err != nil {
		if existing, qerr := listSparkShadowsByParent(ctx, s.accountRepo, parentID); qerr == nil && len(existing) > 0 {
			return nil, infraerrors.New(http.StatusConflict, "SPARK_SHADOW_ALREADY_EXISTS", "parent account already has a spark shadow account")
		}
		return nil, err
	}
	if len(groupIDs) > 0 {
		if err := s.accountRepo.BindGroups(ctx, shadow.ID, groupIDs); err != nil {
			_ = s.accountRepo.Delete(context.WithoutCancel(ctx), shadow.ID)
			return nil, err
		}
		shadow.GroupIDs = groupIDs
	}
	return shadow, nil
}

type accountShadowLister interface {
	ListShadowsByParent(ctx context.Context, parentID int64) ([]*Account, error)
}

func listSparkShadowsByParent(ctx context.Context, repo AccountRepository, parentID int64) ([]*Account, error) {
	lister, ok := repo.(accountShadowLister)
	if !ok {
		return nil, nil
	}
	return lister.ListShadowsByParent(ctx, parentID)
}

func propagateAccountProxyToShadows(ctx context.Context, repo AccountRepository, parentID int64, proxyID *int64) error {
	shadows, err := listSparkShadowsByParent(ctx, repo, parentID)
	if err != nil {
		return err
	}
	for _, shadow := range shadows {
		if shadow == nil {
			continue
		}
		shadow.ProxyID = proxyID
		if err := repo.Update(ctx, shadow); err != nil {
			return err
		}
	}
	return nil
}

func sanitizeSparkShadowCredentials(in map[string]any) map[string]any {
	mapping := defaultSparkShadowModelMapping()
	if raw := sanitizeSparkShadowModelMapping(in["model_mapping"]); len(raw) > 0 {
		mapping = raw
	}
	return map[string]any{"model_mapping": mapping}
}

func sanitizeSparkShadowModelMapping(raw any) map[string]any {
	switch mapping := raw.(type) {
	case map[string]any:
		out := make(map[string]any, len(mapping))
		for key, value := range mapping {
			str, ok := value.(string)
			if !ok || strings.TrimSpace(key) == "" || strings.TrimSpace(str) == "" {
				continue
			}
			out[key] = str
		}
		return out
	case map[string]string:
		out := make(map[string]any, len(mapping))
		for key, value := range mapping {
			if strings.TrimSpace(key) == "" || strings.TrimSpace(value) == "" {
				continue
			}
			out[key] = value
		}
		return out
	default:
		return nil
	}
}

func (s *adminServiceImpl) SetAccountError(ctx context.Context, id int64, errorMsg string) error {
	return s.accountRepo.SetError(ctx, id, errorMsg)
}

func (s *adminServiceImpl) SetAccountSchedulable(ctx context.Context, id int64, schedulable bool) (*Account, error) {
	if err := s.accountRepo.SetSchedulable(ctx, id, schedulable); err != nil {
		return nil, err
	}
	if !schedulable {
		if err := s.clearAccountRuntimeSchedulingBlock(ctx, id); err != nil {
			return nil, err
		}
	}
	updated, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return updated, nil
}

func (s *adminServiceImpl) clearAccountRuntimeSchedulingBlock(ctx context.Context, accountID int64) error {
	if s == nil || s.runtimeBlocker == nil || accountID <= 0 {
		return nil
	}
	if clearer, ok := s.runtimeBlocker.(interface {
		ClearAccountSchedulingBlockAcrossReplicas(context.Context, int64) error
	}); ok {
		return clearer.ClearAccountSchedulingBlockAcrossReplicas(ctx, accountID)
	}
	s.runtimeBlocker.ClearAccountSchedulingBlock(accountID)
	return nil
}

// Proxy management implementations
func (s *adminServiceImpl) ListProxies(ctx context.Context, page, pageSize int, protocol, status, search string, sortBy, sortOrder string) ([]Proxy, int64, error) {
	params := pagination.PaginationParams{Page: page, PageSize: pageSize, SortBy: sortBy, SortOrder: sortOrder}
	proxies, result, err := s.proxyRepo.ListWithFilters(ctx, params, protocol, status, search)
	if err != nil {
		return nil, 0, err
	}
	return proxies, result.Total, nil
}

func (s *adminServiceImpl) ListProxiesWithAccountCount(ctx context.Context, page, pageSize int, protocol, status, search string, sortBy, sortOrder string) ([]ProxyWithAccountCount, int64, error) {
	params := pagination.PaginationParams{Page: page, PageSize: pageSize, SortBy: sortBy, SortOrder: sortOrder}
	proxies, result, err := s.proxyRepo.ListWithFiltersAndAccountCount(ctx, params, protocol, status, search)
	if err != nil {
		return nil, 0, err
	}
	s.attachProxyLatency(ctx, proxies)
	return proxies, result.Total, nil
}

func (s *adminServiceImpl) GetAllProxies(ctx context.Context) ([]Proxy, error) {
	return s.proxyRepo.ListActive(ctx)
}

func (s *adminServiceImpl) GetAllProxiesWithAccountCount(ctx context.Context) ([]ProxyWithAccountCount, error) {
	proxies, err := s.proxyRepo.ListActiveWithAccountCount(ctx)
	if err != nil {
		return nil, err
	}
	s.attachProxyLatency(ctx, proxies)
	return proxies, nil
}

func (s *adminServiceImpl) GetProxy(ctx context.Context, id int64) (*Proxy, error) {
	return s.proxyRepo.GetByID(ctx, id)
}

func (s *adminServiceImpl) GetProxiesByIDs(ctx context.Context, ids []int64) ([]Proxy, error) {
	return s.proxyRepo.ListByIDs(ctx, ids)
}

func (s *adminServiceImpl) CreateProxy(ctx context.Context, input *CreateProxyInput) (*Proxy, error) {
	mode := strings.TrimSpace(input.FallbackMode)
	if mode == "" {
		mode = FallbackModeNone
	}
	if mode == FallbackModeProxy && input.BackupProxyID == nil {
		return nil, infraerrors.BadRequest("PROXY_BACKUP_REQUIRED", "backup proxy is required when fallback mode is proxy")
	}
	if input.ExpiryWarnDays < 0 {
		return nil, infraerrors.BadRequest("PROXY_WARN_DAYS_INVALID", "expiry warn days must be non-negative")
	}

	proxy := &Proxy{
		Name:           input.Name,
		Protocol:       input.Protocol,
		Host:           input.Host,
		Port:           input.Port,
		Username:       input.Username,
		Password:       input.Password,
		Status:         StatusActive,
		ExpiresAt:      input.ExpiresAt,
		FallbackMode:   mode,
		BackupProxyID:  input.BackupProxyID,
		ExpiryWarnDays: input.ExpiryWarnDays,
	}
	if err := s.proxyRepo.Create(ctx, proxy); err != nil {
		return nil, err
	}
	// Probe latency asynchronously so creation isn't blocked by network timeout.
	go s.probeProxyLatency(context.Background(), proxy)
	return proxy, nil
}

func (s *adminServiceImpl) UpdateProxy(ctx context.Context, id int64, input *UpdateProxyInput) (*Proxy, error) {
	proxy, err := s.proxyRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if input.BackupProxyID != nil && *input.BackupProxyID == id {
		return nil, infraerrors.BadRequest("PROXY_BACKUP_SELF", "backup proxy cannot be itself")
	}
	mode := strings.TrimSpace(input.FallbackMode)
	if mode == "" {
		mode = FallbackModeNone
	}
	if mode == FallbackModeProxy && input.BackupProxyID == nil {
		return nil, infraerrors.BadRequest("PROXY_BACKUP_REQUIRED", "backup proxy is required when fallback mode is proxy")
	}
	if input.ExpiryWarnDays < 0 {
		return nil, infraerrors.BadRequest("PROXY_WARN_DAYS_INVALID", "expiry warn days must be non-negative")
	}

	if input.Name != "" {
		proxy.Name = input.Name
	}
	if input.Protocol != "" {
		proxy.Protocol = input.Protocol
	}
	if input.Host != "" {
		proxy.Host = input.Host
	}
	if input.Port != 0 {
		proxy.Port = input.Port
	}
	if input.Username != nil {
		proxy.Username = strings.TrimSpace(*input.Username)
	}
	if input.Password != nil {
		proxy.Password = strings.TrimSpace(*input.Password)
	}
	if input.Status != "" {
		proxy.Status = input.Status
	}
	proxy.ExpiresAt = input.ExpiresAt
	proxy.FallbackMode = mode
	proxy.BackupProxyID = input.BackupProxyID
	proxy.ExpiryWarnDays = input.ExpiryWarnDays

	if err := s.proxyRepo.Update(ctx, proxy); err != nil {
		return nil, err
	}
	return proxy, nil
}

func (s *adminServiceImpl) DeleteProxy(ctx context.Context, id int64) error {
	count, err := s.proxyRepo.CountAccountsByProxyID(ctx, id)
	if err != nil {
		return err
	}
	if count > 0 {
		return ErrProxyInUse
	}
	return s.proxyRepo.Delete(ctx, id)
}

func (s *adminServiceImpl) BatchDeleteProxies(ctx context.Context, ids []int64) (*ProxyBatchDeleteResult, error) {
	result := &ProxyBatchDeleteResult{}
	if len(ids) == 0 {
		return result, nil
	}

	for _, id := range ids {
		count, err := s.proxyRepo.CountAccountsByProxyID(ctx, id)
		if err != nil {
			result.Skipped = append(result.Skipped, ProxyBatchDeleteSkipped{
				ID:     id,
				Reason: err.Error(),
			})
			continue
		}
		if count > 0 {
			result.Skipped = append(result.Skipped, ProxyBatchDeleteSkipped{
				ID:     id,
				Reason: ErrProxyInUse.Error(),
			})
			continue
		}
		if err := s.proxyRepo.Delete(ctx, id); err != nil {
			result.Skipped = append(result.Skipped, ProxyBatchDeleteSkipped{
				ID:     id,
				Reason: err.Error(),
			})
			continue
		}
		result.DeletedIDs = append(result.DeletedIDs, id)
	}

	return result, nil
}

func (s *adminServiceImpl) GetProxyAccounts(ctx context.Context, proxyID int64) ([]ProxyAccountSummary, error) {
	return s.proxyRepo.ListAccountSummariesByProxyID(ctx, proxyID)
}

func (s *adminServiceImpl) CheckProxyExists(ctx context.Context, host string, port int, username, password string) (bool, error) {
	return s.proxyRepo.ExistsByHostPortAuth(ctx, host, port, username, password)
}

// Redeem code management implementations
func (s *adminServiceImpl) ListRedeemCodes(ctx context.Context, page, pageSize int, codeType, status, search string, sortBy, sortOrder string) ([]RedeemCode, int64, error) {
	params := pagination.PaginationParams{Page: page, PageSize: pageSize, SortBy: sortBy, SortOrder: sortOrder}
	codes, result, err := s.redeemCodeRepo.ListWithFilters(ctx, params, codeType, status, search)
	if err != nil {
		return nil, 0, err
	}
	return codes, result.Total, nil
}

func (s *adminServiceImpl) GetRedeemCode(ctx context.Context, id int64) (*RedeemCode, error) {
	return s.redeemCodeRepo.GetByID(ctx, id)
}

func (s *adminServiceImpl) GenerateRedeemCodes(ctx context.Context, input *GenerateRedeemCodesInput) ([]RedeemCode, error) {
	if input.ExpiresAt != nil && !input.ExpiresAt.After(time.Now()) {
		return nil, ErrRedeemCodeExpired
	}

	// 如果是订阅类型，验证必须有 GroupID
	if input.Type == RedeemTypeSubscription {
		if input.GroupID == nil {
			return nil, errors.New("group_id is required for subscription type")
		}
		// 验证分组存在且为订阅类型
		group, err := s.groupRepo.GetByID(ctx, *input.GroupID)
		if err != nil {
			return nil, fmt.Errorf("group not found: %w", err)
		}
		if !group.IsSubscriptionType() {
			return nil, errors.New("group must be subscription type")
		}
	}

	codes := make([]RedeemCode, 0, input.Count)
	for i := 0; i < input.Count; i++ {
		codeValue, err := GenerateRedeemCode()
		if err != nil {
			return nil, err
		}
		code := RedeemCode{
			Code:      codeValue,
			Type:      input.Type,
			Value:     input.Value,
			Status:    StatusUnused,
			ExpiresAt: input.ExpiresAt,
		}
		// 订阅类型专用字段
		if input.Type == RedeemTypeSubscription {
			code.GroupID = input.GroupID
			code.ValidityDays = input.ValidityDays
			if code.ValidityDays <= 0 {
				code.ValidityDays = 30 // 默认30天
			}
		}
		if err := s.redeemCodeRepo.Create(ctx, &code); err != nil {
			return nil, err
		}
		codes = append(codes, code)
	}
	return codes, nil
}

func (s *adminServiceImpl) DeleteRedeemCode(ctx context.Context, id int64) error {
	return s.redeemCodeRepo.Delete(ctx, id)
}

func (s *adminServiceImpl) BatchDeleteRedeemCodes(ctx context.Context, ids []int64) (int64, error) {
	var deleted int64
	for _, id := range ids {
		if err := s.redeemCodeRepo.Delete(ctx, id); err == nil {
			deleted++
		}
	}
	return deleted, nil
}

func (s *adminServiceImpl) ExpireRedeemCode(ctx context.Context, id int64) (*RedeemCode, error) {
	code, err := s.redeemCodeRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	code.Status = StatusExpired
	if err := s.redeemCodeRepo.Update(ctx, code); err != nil {
		return nil, err
	}
	return code, nil
}

func (s *adminServiceImpl) TestProxy(ctx context.Context, id int64) (*ProxyTestResult, error) {
	proxy, err := s.proxyRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	proxyURL := proxy.URL()
	exitInfo, latencyMs, err := s.proxyProber.ProbeProxy(ctx, proxyURL)
	checkedAt := time.Now()
	if err != nil {
		s.saveProxyLatency(ctx, proxy, &ProxyLatencyInfo{
			Success:   false,
			Message:   err.Error(),
			UpdatedAt: checkedAt,
		})
		return &ProxyTestResult{
			CheckedAt: &checkedAt,
			Success:   false,
			Message:   err.Error(),
		}, nil
	}

	latency := latencyMs
	s.saveProxyLatency(ctx, proxy, &ProxyLatencyInfo{
		Success:     true,
		LatencyMs:   &latency,
		Message:     "Proxy is accessible",
		IPAddress:   exitInfo.IP,
		Country:     exitInfo.Country,
		CountryCode: exitInfo.CountryCode,
		Region:      exitInfo.Region,
		City:        exitInfo.City,
		UpdatedAt:   checkedAt,
	})
	return &ProxyTestResult{
		CheckedAt:   &checkedAt,
		Success:     true,
		Message:     "Proxy is accessible",
		LatencyMs:   latencyMs,
		IPAddress:   exitInfo.IP,
		City:        exitInfo.City,
		Region:      exitInfo.Region,
		Country:     exitInfo.Country,
		CountryCode: exitInfo.CountryCode,
	}, nil
}

func (s *adminServiceImpl) CheckProxyQuality(ctx context.Context, id int64) (*ProxyQualityCheckResult, error) {
	proxy, err := s.proxyRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	result := &ProxyQualityCheckResult{
		ProxyID:   id,
		Score:     100,
		Grade:     "A",
		CheckedAt: time.Now().Unix(),
		Items:     make([]ProxyQualityCheckItem, 0, len(proxyQualityTargets)+1),
	}

	proxyURL := proxy.URL()
	if s.proxyProber == nil {
		result.Items = append(result.Items, ProxyQualityCheckItem{
			Target:  "base_connectivity",
			Status:  "fail",
			Message: "代理探测服务未配置",
		})
		result.FailedCount++
		finalizeProxyQualityResult(result)
		s.saveProxyQualitySnapshot(ctx, proxy, result, nil)
		return result, nil
	}

	exitInfo, latencyMs, err := s.proxyProber.ProbeProxy(ctx, proxyURL)
	if err != nil {
		result.Items = append(result.Items, ProxyQualityCheckItem{
			Target:    "base_connectivity",
			Status:    "fail",
			LatencyMs: latencyMs,
			Message:   err.Error(),
		})
		result.FailedCount++
		finalizeProxyQualityResult(result)
		s.saveProxyQualitySnapshot(ctx, proxy, result, nil)
		return result, nil
	}

	result.ExitIP = exitInfo.IP
	result.Country = exitInfo.Country
	result.CountryCode = exitInfo.CountryCode
	result.BaseLatencyMs = latencyMs
	result.Items = append(result.Items, ProxyQualityCheckItem{
		Target:    "base_connectivity",
		Status:    "pass",
		LatencyMs: latencyMs,
		Message:   "代理出口连通正常",
	})
	result.PassedCount++

	client, err := httpclient.GetClient(httpclient.Options{
		ProxyURL:              proxyURL,
		Timeout:               proxyQualityRequestTimeout,
		ResponseHeaderTimeout: proxyQualityResponseHeaderTimeout,
	})
	if err != nil {
		result.Items = append(result.Items, ProxyQualityCheckItem{
			Target:  "http_client",
			Status:  "fail",
			Message: fmt.Sprintf("创建检测客户端失败: %v", err),
		})
		result.FailedCount++
		finalizeProxyQualityResult(result)
		s.saveProxyQualitySnapshot(ctx, proxy, result, exitInfo)
		return result, nil
	}

	for _, target := range proxyQualityTargets {
		item := runProxyQualityTarget(ctx, client, target)
		result.Items = append(result.Items, item)
		switch item.Status {
		case "pass":
			result.PassedCount++
		case "warn":
			result.WarnCount++
		case "challenge":
			result.ChallengeCount++
		default:
			result.FailedCount++
		}
	}

	finalizeProxyQualityResult(result)
	s.saveProxyQualitySnapshot(ctx, proxy, result, exitInfo)
	return result, nil
}

func runProxyQualityTarget(ctx context.Context, client *http.Client, target proxyQualityTarget) ProxyQualityCheckItem {
	item := ProxyQualityCheckItem{
		Target: target.Target,
	}

	req, err := http.NewRequestWithContext(ctx, target.Method, target.URL, nil)
	if err != nil {
		item.Status = "fail"
		item.Message = fmt.Sprintf("构建请求失败: %v", err)
		return item
	}
	req.Header.Set("Accept", "application/json,text/html,*/*")
	req.Header.Set("User-Agent", proxyQualityClientUserAgent)

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		item.Status = "fail"
		item.LatencyMs = time.Since(start).Milliseconds()
		item.Message = fmt.Sprintf("请求失败: %v", err)
		return item
	}
	defer func() { _ = resp.Body.Close() }()
	item.LatencyMs = time.Since(start).Milliseconds()
	item.HTTPStatus = resp.StatusCode

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, proxyQualityMaxBodyBytes+1))
	if readErr != nil {
		item.Status = "fail"
		item.Message = fmt.Sprintf("读取响应失败: %v", readErr)
		return item
	}
	if int64(len(body)) > proxyQualityMaxBodyBytes {
		body = body[:proxyQualityMaxBodyBytes]
	}

	// Cloudflare challenge 检测
	if httputil.IsCloudflareChallengeResponse(resp.StatusCode, resp.Header, body) {
		item.Status = "challenge"
		item.CFRay = httputil.ExtractCloudflareRayID(resp.Header, body)
		item.Message = "命中 Cloudflare challenge"
		return item
	}

	if _, ok := target.AllowedStatuses[resp.StatusCode]; ok {
		if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
			item.Status = "pass"
			item.Message = fmt.Sprintf("HTTP %d", resp.StatusCode)
		} else {
			item.Status = "warn"
			item.Message = fmt.Sprintf("HTTP %d（目标可达，但鉴权或方法受限）", resp.StatusCode)
		}
		return item
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		item.Status = "warn"
		item.Message = "目标返回 429，可能存在频控"
		return item
	}

	item.Status = "fail"
	item.Message = fmt.Sprintf("非预期状态码: %d", resp.StatusCode)
	return item
}

func finalizeProxyQualityResult(result *ProxyQualityCheckResult) {
	if result == nil {
		return
	}
	score := 100 - result.WarnCount*10 - result.FailedCount*22 - result.ChallengeCount*30
	if score < 0 {
		score = 0
	}
	result.Score = score
	result.Grade = proxyQualityGrade(score)
	result.Summary = fmt.Sprintf(
		"通过 %d 项，告警 %d 项，失败 %d 项，挑战 %d 项",
		result.PassedCount,
		result.WarnCount,
		result.FailedCount,
		result.ChallengeCount,
	)
}

func proxyQualityGrade(score int) string {
	switch {
	case score >= 90:
		return "A"
	case score >= 75:
		return "B"
	case score >= 60:
		return "C"
	case score >= 40:
		return "D"
	default:
		return "F"
	}
}

func proxyQualityOverallStatus(result *ProxyQualityCheckResult) string {
	if result == nil {
		return ""
	}
	if result.ChallengeCount > 0 {
		return "challenge"
	}
	if result.FailedCount > 0 {
		return "failed"
	}
	if result.WarnCount > 0 {
		return "warn"
	}
	if result.PassedCount > 0 {
		return "healthy"
	}
	return "failed"
}

func proxyQualityFirstCFRay(result *ProxyQualityCheckResult) string {
	if result == nil {
		return ""
	}
	for _, item := range result.Items {
		if item.CFRay != "" {
			return item.CFRay
		}
	}
	return ""
}

func proxyQualityBaseConnectivityPass(result *ProxyQualityCheckResult) bool {
	if result == nil {
		return false
	}
	for _, item := range result.Items {
		if item.Target == "base_connectivity" {
			return item.Status == "pass"
		}
	}
	return false
}

func (s *adminServiceImpl) saveProxyQualitySnapshot(ctx context.Context, proxy *Proxy, result *ProxyQualityCheckResult, exitInfo *ProxyExitInfo) {
	if result == nil {
		return
	}
	score := result.Score
	checkedAt := result.CheckedAt
	latencyCheckedAt := time.Now()
	result.LatencyCheckedAt = &latencyCheckedAt
	result.QualityCheckedAtUnixMilli = latencyCheckedAt.UnixMilli()
	info := &ProxyLatencyInfo{
		Success:                   proxyQualityBaseConnectivityPass(result),
		Message:                   result.Summary,
		QualityStatus:             proxyQualityOverallStatus(result),
		QualityScore:              &score,
		QualityGrade:              result.Grade,
		QualitySummary:            result.Summary,
		QualityCheckedAt:          &checkedAt,
		QualityCheckedAtUnixMilli: result.QualityCheckedAtUnixMilli,
		QualityCFRay:              proxyQualityFirstCFRay(result),
		UpdatedAt:                 latencyCheckedAt,
	}
	if result.BaseLatencyMs > 0 {
		latency := result.BaseLatencyMs
		info.LatencyMs = &latency
	}
	if exitInfo != nil {
		info.IPAddress = exitInfo.IP
		info.Country = exitInfo.Country
		info.CountryCode = exitInfo.CountryCode
		info.Region = exitInfo.Region
		info.City = exitInfo.City
	}
	s.saveProxyLatency(ctx, proxy, info)
}

func (s *adminServiceImpl) probeProxyLatency(ctx context.Context, proxy *Proxy) {
	if s.proxyProber == nil || proxy == nil {
		return
	}
	exitInfo, latencyMs, err := s.proxyProber.ProbeProxy(ctx, proxy.URL())
	if err != nil {
		s.saveProxyLatency(ctx, proxy, &ProxyLatencyInfo{
			Success:   false,
			Message:   err.Error(),
			UpdatedAt: time.Now(),
		})
		return
	}

	latency := latencyMs
	s.saveProxyLatency(ctx, proxy, &ProxyLatencyInfo{
		Success:     true,
		LatencyMs:   &latency,
		Message:     "Proxy is accessible",
		IPAddress:   exitInfo.IP,
		Country:     exitInfo.Country,
		CountryCode: exitInfo.CountryCode,
		Region:      exitInfo.Region,
		City:        exitInfo.City,
		UpdatedAt:   time.Now(),
	})
}

// checkMixedChannelRisk 检查分组中是否存在混合渠道（Antigravity + Anthropic）
// 如果存在混合，返回错误提示用户确认
func (s *adminServiceImpl) checkMixedChannelRisk(ctx context.Context, currentAccountID int64, currentAccountPlatform string, groupIDs []int64) error {
	// 判断当前账号的渠道类型（基于 platform 字段，而不是 type 字段）
	currentPlatform := getAccountPlatform(currentAccountPlatform)
	if currentPlatform == "" {
		// 不是 Antigravity 或 Anthropic，无需检查
		return nil
	}

	// 检查每个分组中的其他账号
	for _, groupID := range groupIDs {
		accounts, err := s.accountRepo.ListByGroup(ctx, groupID)
		if err != nil {
			return fmt.Errorf("get accounts in group %d: %w", groupID, err)
		}

		// 检查是否存在不同渠道的账号
		for _, account := range accounts {
			if currentAccountID > 0 && account.ID == currentAccountID {
				continue // 跳过当前账号
			}

			otherPlatform := getAccountPlatform(account.Platform)
			if otherPlatform == "" {
				continue // 不是 Antigravity 或 Anthropic，跳过
			}

			// 检测混合渠道
			if currentPlatform != otherPlatform {
				group, _ := s.groupRepo.GetByID(ctx, groupID)
				groupName := fmt.Sprintf("Group %d", groupID)
				if group != nil {
					groupName = group.Name
				}

				return &MixedChannelError{
					GroupID:         groupID,
					GroupName:       groupName,
					CurrentPlatform: currentPlatform,
					OtherPlatform:   otherPlatform,
				}
			}
		}
	}

	return nil
}

func (s *adminServiceImpl) validateGroupIDsExist(ctx context.Context, groupIDs []int64) error {
	if len(groupIDs) == 0 {
		return nil
	}
	if s.groupRepo == nil {
		return errors.New("group repository not configured")
	}

	if batchReader, ok := s.groupRepo.(groupExistenceBatchReader); ok {
		existsByID, err := batchReader.ExistsByIDs(ctx, groupIDs)
		if err != nil {
			return fmt.Errorf("check groups exists: %w", err)
		}
		for _, groupID := range groupIDs {
			if groupID <= 0 || !existsByID[groupID] {
				return fmt.Errorf("get group: %w", ErrGroupNotFound)
			}
		}
		return nil
	}

	for _, groupID := range groupIDs {
		if _, err := s.groupRepo.GetByID(ctx, groupID); err != nil {
			return fmt.Errorf("get group: %w", err)
		}
	}
	return nil
}

// CheckMixedChannelRisk checks whether target groups contain mixed channels for the current account platform.
func (s *adminServiceImpl) CheckMixedChannelRisk(ctx context.Context, currentAccountID int64, currentAccountPlatform string, groupIDs []int64) error {
	return s.checkMixedChannelRisk(ctx, currentAccountID, currentAccountPlatform, groupIDs)
}

func (s *adminServiceImpl) attachProxyLatency(ctx context.Context, proxies []ProxyWithAccountCount) {
	if s.proxyLatencyCache == nil || len(proxies) == 0 {
		return
	}

	ids := make([]int64, 0, len(proxies))
	for i := range proxies {
		ids = append(ids, proxies[i].ID)
	}

	latencies, err := s.proxyLatencyCache.GetProxyLatencies(ctx, ids)
	if err != nil {
		logger.LegacyPrintf("service.admin", "Warning: load proxy latency cache failed: %v", err)
		return
	}

	for i := range proxies {
		info := latencies[proxies[i].ID]
		updatedAt := proxies[i].UpdatedAt
		if info == nil || (info.ProxyRevision != 0 && info.ProxyRevision != updatedAt.UnixMicro()) {
			continue
		}
		checkedAt := info.LatencyCheckedAt
		if checkedAt.IsZero() {
			checkedAt = info.UpdatedAt
		}
		if info.ProxyRevision == 0 && checkedAt.Before(updatedAt) {
			continue
		}
		if info.Success {
			proxies[i].LatencyStatus = "success"
			proxies[i].LatencyMs = info.LatencyMs
		} else {
			proxies[i].LatencyStatus = "failed"
		}
		proxies[i].LatencyMessage = info.Message
		if !checkedAt.IsZero() {
			checked := checkedAt
			proxies[i].LatencyChecked = &checked
		}
		proxies[i].IPAddress = info.IPAddress
		proxies[i].Country = info.Country
		proxies[i].CountryCode = info.CountryCode
		proxies[i].Region = info.Region
		proxies[i].City = info.City
		if info.ProxyRevision == 0 && info.QualityCheckedAt != nil && *info.QualityCheckedAt < updatedAt.Unix() {
			continue
		}
		proxies[i].QualityStatus = info.QualityStatus
		proxies[i].QualityScore = info.QualityScore
		proxies[i].QualityGrade = info.QualityGrade
		proxies[i].QualitySummary = info.QualitySummary
		proxies[i].QualityChecked = info.QualityCheckedAt
	}
}

func (s *adminServiceImpl) saveProxyLatency(ctx context.Context, proxy *Proxy, info *ProxyLatencyInfo) {
	if s.proxyLatencyCache == nil || info == nil {
		return
	}

	if !proxy.UpdatedAt.IsZero() {
		info.ProxyRevision = proxy.UpdatedAt.UnixMicro()
	}

	if err := s.proxyLatencyCache.SetProxyLatency(ctx, proxy.ID, info); err != nil {
		logger.LegacyPrintf("service.admin", "Warning: store proxy latency cache failed: %v", err)
	}
}

// getAccountPlatform 根据账号 platform 判断混合渠道检查用的平台标识
func getAccountPlatform(accountPlatform string) string {
	switch strings.ToLower(strings.TrimSpace(accountPlatform)) {
	case PlatformAntigravity:
		return "Antigravity"
	case PlatformAnthropic, "claude":
		return "Anthropic"
	default:
		return ""
	}
}

// MixedChannelError 混合渠道错误
type MixedChannelError struct {
	GroupID         int64
	GroupName       string
	CurrentPlatform string
	OtherPlatform   string
}

func (e *MixedChannelError) Error() string {
	return fmt.Sprintf("mixed_channel_warning: Group '%s' contains both %s and %s accounts. Using mixed channels in the same context may cause thinking block signature validation issues, which will fallback to non-thinking mode for historical messages.",
		e.GroupName, e.CurrentPlatform, e.OtherPlatform)
}

func (s *adminServiceImpl) ResetAccountQuota(ctx context.Context, id int64) error {
	return s.accountRepo.ResetQuotaUsed(ctx, id)
}

// EnsureOpenAIPrivacy 检查 OpenAI OAuth 账号是否已设置 privacy_mode，
// 未设置则调用 disableOpenAITraining 并持久化到 Extra，返回设置的 mode 值。
func (s *adminServiceImpl) EnsureOpenAIPrivacy(ctx context.Context, account *Account) string {
	if account.Platform != PlatformOpenAI || account.Type != AccountTypeOAuth {
		return ""
	}
	if s.privacyClientFactory == nil {
		return ""
	}
	if shouldSkipOpenAIPrivacyEnsure(account.Extra) {
		return ""
	}

	token, _ := account.Credentials["access_token"].(string)
	if token == "" {
		return ""
	}

	proxyURL, err := resolveOpenAIStoredAccountProxy(ctx, s.proxyRepo, account.ProxyID)
	if err != nil {
		return ""
	}

	mode := disableOpenAITraining(ctx, s.privacyClientFactory, token, proxyURL)
	if mode == "" {
		return ""
	}

	_ = s.accountRepo.UpdateExtra(ctx, account.ID, map[string]any{"privacy_mode": mode})
	return mode
}

// ForceOpenAIPrivacy 强制重新设置 OpenAI OAuth 账号隐私，无论当前状态。
func (s *adminServiceImpl) ForceOpenAIPrivacy(ctx context.Context, account *Account) string {
	if account.Platform != PlatformOpenAI || account.Type != AccountTypeOAuth {
		return ""
	}
	if s.privacyClientFactory == nil {
		return ""
	}

	token, _ := account.Credentials["access_token"].(string)
	if token == "" {
		return ""
	}

	proxyURL, err := resolveOpenAIStoredAccountProxy(ctx, s.proxyRepo, account.ProxyID)
	if err != nil {
		return ""
	}

	mode := disableOpenAITraining(ctx, s.privacyClientFactory, token, proxyURL)
	if mode == "" {
		return ""
	}

	if err := s.accountRepo.UpdateExtra(ctx, account.ID, map[string]any{"privacy_mode": mode}); err != nil {
		logger.LegacyPrintf("service.admin", "force_update_openai_privacy_mode_failed: account_id=%d err=%v", account.ID, err)
		return mode
	}
	if account.Extra == nil {
		account.Extra = make(map[string]any)
	}
	account.Extra["privacy_mode"] = mode
	return mode
}

// EnsureAntigravityPrivacy 检查 Antigravity OAuth 账号隐私状态。
// 仅当 privacy_mode 已成功设置（"privacy_set"）时跳过；
// 未设置或之前失败（"privacy_set_failed"）均会重试。
func (s *adminServiceImpl) EnsureAntigravityPrivacy(ctx context.Context, account *Account) string {
	if account.Platform != PlatformAntigravity || account.Type != AccountTypeOAuth {
		return ""
	}
	if account.Extra != nil {
		if existing, ok := account.Extra["privacy_mode"].(string); ok && existing == AntigravityPrivacySet {
			return existing
		}
	}

	token, _ := account.Credentials["access_token"].(string)
	if token == "" {
		return ""
	}

	projectID, _ := account.Credentials["project_id"].(string)

	var proxyURL string
	if account.ProxyID != nil {
		if p, err := s.proxyRepo.GetByID(ctx, *account.ProxyID); err == nil && p != nil {
			proxyURL = p.URL()
		}
	}

	mode := setAntigravityPrivacy(ctx, token, projectID, proxyURL)
	if mode == "" {
		return ""
	}

	if err := s.accountRepo.UpdateExtra(ctx, account.ID, map[string]any{"privacy_mode": mode}); err != nil {
		logger.LegacyPrintf("service.admin", "update_antigravity_privacy_mode_failed: account_id=%d err=%v", account.ID, err)
		return mode
	}
	applyAntigravityPrivacyMode(account, mode)
	return mode
}

// ForceAntigravityPrivacy 强制重新设置 Antigravity OAuth 账号隐私，无论当前状态。
func (s *adminServiceImpl) ForceAntigravityPrivacy(ctx context.Context, account *Account) string {
	if account.Platform != PlatformAntigravity || account.Type != AccountTypeOAuth {
		return ""
	}

	token, _ := account.Credentials["access_token"].(string)
	if token == "" {
		return ""
	}

	projectID, _ := account.Credentials["project_id"].(string)

	var proxyURL string
	if account.ProxyID != nil {
		if p, err := s.proxyRepo.GetByID(ctx, *account.ProxyID); err == nil && p != nil {
			proxyURL = p.URL()
		}
	}

	mode := setAntigravityPrivacy(ctx, token, projectID, proxyURL)
	if mode == "" {
		return ""
	}

	if err := s.accountRepo.UpdateExtra(ctx, account.ID, map[string]any{"privacy_mode": mode}); err != nil {
		logger.LegacyPrintf("service.admin", "force_update_antigravity_privacy_mode_failed: account_id=%d err=%v", account.ID, err)
		return mode
	}
	applyAntigravityPrivacyMode(account, mode)
	return mode
}
