package service

import (
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/domain"
)

// Status constants
const (
	StatusActive   = domain.StatusActive
	StatusDisabled = domain.StatusDisabled
	StatusError    = domain.StatusError
	StatusUnused   = domain.StatusUnused
	StatusUsed     = domain.StatusUsed
	StatusExpired  = domain.StatusExpired
)

// Role constants
const (
	RoleAdmin = domain.RoleAdmin
	RoleUser  = domain.RoleUser
)

// Affiliate rebate settings
const (
	AffiliateRebateRateDefault          = 20.0
	AffiliateRebateRateMin              = 0.0
	AffiliateRebateRateMax              = 100.0
	AffiliateEnabledDefault             = false // 邀请返利总开关默认关闭
	AffiliateRebateFreezeHoursDefault   = 0     // 0 = 不冻结（向后兼容）
	AffiliateRebateFreezeHoursMax       = 720   // 最大 30 天
	AffiliateRebateDurationDaysDefault  = 0     // 0 = 永久有效
	AffiliateRebateDurationDaysMax      = 3650  // ~10 年
	AffiliateRebatePerInviteeCapDefault = 0.0   // 0 = 无上限
	AdminRechargeRebateEnabledDefault   = false // 管理员充值默认不参与邀请返利
)

// Platform constants
const (
	PlatformAnthropic   = domain.PlatformAnthropic
	PlatformOpenAI      = domain.PlatformOpenAI
	PlatformGemini      = domain.PlatformGemini
	PlatformAntigravity = domain.PlatformAntigravity
	PlatformGrok        = domain.PlatformGrok
	PlatformKimi        = domain.PlatformKimi
	PlatformZhipu       = domain.PlatformZhipu
	PlatformDeepSeek    = domain.PlatformDeepSeek
	PlatformMiniMax     = domain.PlatformMiniMax
	PlatformOpenCodeGo  = domain.PlatformOpenCodeGo
	PlatformTypeSafe    = domain.PlatformTypeSafe
	PlatformCommandCode = domain.PlatformCommandCode
	PlatformCline       = domain.PlatformCline
	PlatformOllamaCloud = domain.PlatformOllamaCloud
	// PlatformDeepseek is an internal compatibility spelling used by selected
	// upstream adapters. Public/local code keeps PlatformDeepSeek canonical.
	PlatformDeepseek  = PlatformDeepSeek
	PlatformComposite = domain.PlatformComposite
)

const (
	CNBillingModePayG       = domain.CNBillingModePayG
	CNBillingModeCodingPlan = domain.CNBillingModeCodingPlan
	AccountModePayG         = domain.AccountModePayG
	AccountModeCoding       = domain.AccountModeCoding
	AccountModeZen          = domain.AccountModeZen
	AccountModeGo           = domain.AccountModeGo
)

const (
	APIProtocolChatCompletions = domain.APIProtocolChatCompletions
	APIProtocolAnthropic       = domain.APIProtocolAnthropic
	APIProtocolResponses       = domain.APIProtocolResponses
	APIProtocolAdaptive        = domain.APIProtocolAdaptive
)

const (
	DefaultKimiPayGBaseURL             = "https://api.moonshot.cn/v1"
	DefaultKimiCodingBaseURL           = "https://api.kimi.com/coding/v1"
	DefaultZhipuPayGBaseURL            = "https://open.bigmodel.cn/api/paas/v4"
	DefaultZhipuCodingBaseURL          = "https://open.bigmodel.cn/api/coding/paas/v4"
	DefaultDeepSeekChatBaseURL         = "https://api.deepseek.com/v1"
	DefaultDeepSeekResponsesBaseURL    = "https://api.deepseek.com"
	DefaultKimiPayGResponsesBaseURL    = "https://api.moonshot.cn/v1"
	DefaultKimiCodingResponsesBaseURL  = "https://api.kimi.com/coding/v1"
	DefaultKimiPayGAnthropicBaseURL    = "https://api.moonshot.cn/anthropic"
	DefaultKimiCodingAnthropicBaseURL  = "https://api.kimi.com/coding"
	DefaultZhipuAnthropicBaseURL       = "https://open.bigmodel.cn/api/anthropic"
	DefaultDeepSeekAnthropicBaseURL    = "https://api.deepseek.com/anthropic"
	DefaultMiniMaxCNBaseURL            = "https://api.minimaxi.com/v1"
	DefaultMiniMaxCNAnthropicBaseURL   = "https://api.minimaxi.com/anthropic"
	DefaultMiniMaxIntlBaseURL          = "https://api.minimax.io/v1"
	DefaultMiniMaxIntlAnthropicBaseURL = "https://api.minimax.io/anthropic"
	DefaultOpenCodeZenBaseURL          = "https://opencode.ai/zen/v1"
	DefaultOpenCodeGoBaseURL           = "https://opencode.ai/zen/go/v1"
)

func IsCNProvider(platform string) bool {
	switch platform {
	case PlatformKimi, PlatformZhipu, PlatformDeepSeek, PlatformMiniMax, PlatformOpenCodeGo:
		return true
	default:
		return false
	}
}

// AllowedQuotaPlatforms 是允许设置 user × platform quota 的平台列表（单一权威来源）。
// ent/schema/user_platform_quota.go 的 Validate 函数独立维护（构建期约束），
// 若新增平台需同步修改该 schema。
var AllowedQuotaPlatforms = []string{
	PlatformAnthropic,
	PlatformOpenAI,
	PlatformGemini,
	PlatformAntigravity,
	PlatformGrok,
	PlatformKimi,
	PlatformZhipu,
	PlatformDeepSeek,
	PlatformMiniMax,
	PlatformOpenCodeGo,
	PlatformTypeSafe,
	PlatformCommandCode,
	PlatformCline,
	PlatformOllamaCloud,
}

// DefaultCNModelIDs returns a small stable catalog for domestic providers when
// an account has no explicit model_mapping. Live upstream model discovery and
// explicit mappings remain authoritative; these IDs only prevent the UI and
// /v1/models fallback from exposing unrelated Claude models.
func DefaultCNModelIDs(platform string) []string {
	var models []string
	switch platform {
	case PlatformKimi:
		models = []string{"kimi-k2.5", "kimi-k2", "moonshot-v1-128k"}
	case PlatformZhipu:
		models = []string{"glm-4.7", "glm-4.6", "glm-4.5-air"}
	case PlatformDeepSeek:
		models = []string{"deepseek-chat", "deepseek-reasoner"}
	case PlatformMiniMax:
		models = []string{"MiniMax-M4", "MiniMax-M4-Highspeed", "MiniMax-M3", "MiniMax-M2.5", "MiniMax-M2.7", "MiniMax-M2.7-highspeed", "MiniMax-M2.1"}
	case PlatformOpenCodeGo:
		models = []string{
			"grok-4.6", "gpt-5.6-luna", "glm-5.3-flash", "glm-5.3", "glm-5.2", "glm-5.1",
			"kimi-k3", "kimi-k2.7-code", "kimi-k2.6", "longcat-2.0",
			"deepseek-v4-pro", "deepseek-v4-flash", "deepseek-v4-flash-vision-exp",
			"mimo-v2.5", "mimo-v2.5-pro", "minimax-m3", "minimax-m2.7", "minimax-m2.5",
			"muse-spark-1.3-contributor", "muse-spark-1.2-contributor",
			"qwen3.8-max", "qwen3.8-flash", "qwen3.7-max", "qwen3.7-plus", "qwen3.6-plus",
			"hy4-preview", "hy3", "omen-alpha",
		}
	default:
		return nil
	}
	return append([]string(nil), models...)
}

// IsAllowedQuotaPlatform 报告 s 是否为合法的 quota platform 标识。
func IsAllowedQuotaPlatform(s string) bool {
	for _, p := range AllowedQuotaPlatforms {
		if p == s {
			return true
		}
	}
	return false
}

// Account type constants
const (
	AccountTypeOAuth          = domain.AccountTypeOAuth          // OAuth类型账号（full scope: profile + inference）
	AccountTypeSetupToken     = domain.AccountTypeSetupToken     // Setup Token类型账号（inference only scope）
	AccountTypeAPIKey         = domain.AccountTypeAPIKey         // API Key类型账号
	AccountTypeUpstream       = domain.AccountTypeUpstream       // 上游透传类型账号（通过 Base URL + API Key 连接上游）
	AccountTypeBedrock        = domain.AccountTypeBedrock        // AWS Bedrock 类型账号（通过 SigV4 签名或 API Key 连接 Bedrock，由 credentials.auth_mode 区分）
	AccountTypeServiceAccount = domain.AccountTypeServiceAccount // Google Service Account 类型账号（用于 Vertex AI）
)

// Redeem type constants
const (
	RedeemTypeBalance          = domain.RedeemTypeBalance
	RedeemTypeConcurrency      = domain.RedeemTypeConcurrency
	RedeemTypeSubscription     = domain.RedeemTypeSubscription
	RedeemTypeInvitation       = domain.RedeemTypeInvitation
	RedeemTypeAffiliateBalance = "affiliate_balance"
)

// PromoCode status constants
const (
	PromoCodeStatusActive   = domain.PromoCodeStatusActive
	PromoCodeStatusDisabled = domain.PromoCodeStatusDisabled
)

// Admin adjustment type constants
const (
	AdjustmentTypeAdminBalance     = domain.AdjustmentTypeAdminBalance     // 管理员调整余额
	AdjustmentTypeAdminConcurrency = domain.AdjustmentTypeAdminConcurrency // 管理员调整并发数
)

// Group subscription type constants
const (
	SubscriptionTypeStandard     = domain.SubscriptionTypeStandard     // 标准计费模式（按余额扣费）
	SubscriptionTypeSubscription = domain.SubscriptionTypeSubscription // 订阅模式（按限额控制）
)

// Subscription status constants
const (
	SubscriptionStatusActive    = domain.SubscriptionStatusActive
	SubscriptionStatusExpired   = domain.SubscriptionStatusExpired
	SubscriptionStatusSuspended = domain.SubscriptionStatusSuspended
	SubscriptionStatusRevoked   = domain.SubscriptionStatusRevoked
)

// LinuxDoConnectSyntheticEmailDomain 是 LinuxDo Connect 用户的合成邮箱后缀（RFC 保留域名）。
const LinuxDoConnectSyntheticEmailDomain = "@linuxdo-connect.invalid"

// OIDCConnectSyntheticEmailDomain 是 OIDC 用户的合成邮箱后缀（RFC 保留域名）。
const OIDCConnectSyntheticEmailDomain = "@oidc-connect.invalid"

// WeChatConnectSyntheticEmailDomain 是 WeChat Connect 用户的合成邮箱后缀（RFC 保留域名）。
const WeChatConnectSyntheticEmailDomain = "@wechat-connect.invalid"

// DingTalkConnectSyntheticEmailDomain 是 DingTalk Connect 用户的合成邮箱后缀（RFC 保留域名）。
const DingTalkConnectSyntheticEmailDomain = "@dingtalk-connect.invalid"

// Setting keys
const (
	// 注册设置
	SettingKeyRegistrationEnabled                 = "registration_enabled"                    // 是否开放注册
	SettingKeyEmailVerifyEnabled                  = "email_verify_enabled"                    // 是否开启邮件验证
	SettingKeyRegistrationEmailSuffixWhitelist    = "registration_email_suffix_whitelist"     // 注册邮箱后缀白名单（JSON 数组）
	SettingKeyRegistrationEmailDomainQuotaEnabled = "registration_email_domain_quota_enabled" // 非白名单主域名单账户配额，默认关闭
	SettingKeyOpenAICodexRoutingHintEnabled       = "openai_codex_routing_hint_enabled"
	SettingKeyPromoCodeEnabled                    = "promo_code_enabled"               // 是否启用优惠码功能
	SettingKeyPasswordResetEnabled                = "password_reset_enabled"           // 是否启用忘记密码功能（需要先开启邮件验证）
	SettingKeyFrontendURL                         = "frontend_url"                     // 前端基础URL，用于生成邮件中的重置密码链接
	SettingKeyFrontendURLAllowlist                = "frontend_url_allowlist"           // 密码重置邮件允许使用的前端基础 URL 白名单
	SettingKeyInvitationCodeEnabled               = "invitation_code_enabled"          // 是否启用邀请码注册
	SettingKeyAffiliateEnabled                    = "affiliate_enabled"                // 邀请返利功能总开关
	SettingKeyAffiliateRebateRate                 = "affiliate_rebate_rate"            // 邀请返利比例（百分比，0-100）
	SettingKeyAffiliateRebateFreezeHours          = "affiliate_rebate_freeze_hours"    // 返利冻结期（小时，0=不冻结）
	SettingKeyAffiliateRebateDurationDays         = "affiliate_rebate_duration_days"   // 返利有效期（天，0=永久）
	SettingKeyAffiliateRebatePerInviteeCap        = "affiliate_rebate_per_invitee_cap" // 单人返利上限（0=无上限）
	SettingKeyAffiliateAdminRechargeEnabled       = "affiliate_admin_recharge_enabled" // 管理员充值是否产生返利
	SettingKeyRiskControlEnabled                  = "risk_control_enabled"             // 是否启用风控中心入口与审计链路
	SettingKeyPromptAuditEnabled                  = "prompt_audit_enabled"             // 是否启用 Prompt 审计入口与异步采集链路
	SettingKeyContentModerationConfig             = "content_moderation_config"        // 内容审计配置（JSON）
	SettingKeyLoginAgreementEnabled               = "login_agreement_enabled"          // 登录前是否要求同意条款
	SettingKeyLoginAgreementMode                  = "login_agreement_mode"             // 条款确认展示模式：modal / checkbox
	SettingKeyLoginAgreementUpdatedAt             = "login_agreement_updated_at"       // 条款更新日期（展示用）
	SettingKeyLoginAgreementDocuments             = "login_agreement_documents"        // 条款文档列表（JSON，Markdown 内容）

	// 邮件服务设置
	SettingKeySMTPHost     = "smtp_host"      // SMTP服务器地址
	SettingKeySMTPPort     = "smtp_port"      // SMTP端口
	SettingKeySMTPUsername = "smtp_username"  // SMTP用户名
	SettingKeySMTPPassword = "smtp_password"  // SMTP密码（加密存储）
	SettingKeySMTPFrom     = "smtp_from"      // 发件人地址
	SettingKeySMTPFromName = "smtp_from_name" // 发件人名称
	SettingKeySMTPUseTLS   = "smtp_use_tls"   // 是否使用TLS

	// Cloudflare Turnstile 设置
	SettingKeyTurnstileEnabled   = "turnstile_enabled"    // 是否启用 Turnstile 验证
	SettingKeyTurnstileSiteKey   = "turnstile_site_key"   // Turnstile Site Key
	SettingKeyTurnstileSecretKey = "turnstile_secret_key" // Turnstile Secret Key

	// API Key IP 访问控制设置
	SettingKeyAPIKeyACLTrustForwardedIP = "api_key_acl_trust_forwarded_ip" // API Key IP 白/黑名单是否信任转发 IP
	SettingKeyForwardedClientIPHeaders  = "forwarded_client_ip_headers"    // 自定义 CDN 客户端 IP 请求头（JSON 数组）

	// TOTP 双因素认证设置
	SettingKeyTotpEnabled           = "totp_enabled"             // 是否启用 TOTP 2FA 功能
	SettingKeyPasskeyEnabled        = "passkey_enabled"          // 是否启用 Passkey（还需静态 WebAuthn 配置）
	SettingKeyAuditLogRetentionDays = "audit_log_retention_days" // 审计日志保留天数，0 表示永久
	SettingKeySessionBindingEnabled = "session_binding_enabled"  // 登录会话 IP/UA 绑定，默认关闭
	// SettingKeyUpstreamBillingProbeSettings stores the observation-only upstream billing probe runner config.
	SettingKeyUpstreamBillingProbeSettings = "upstream_billing_probe_settings"

	// LinuxDo Connect OAuth 登录设置
	SettingKeyLinuxDoConnectEnabled      = "linuxdo_connect_enabled"
	SettingKeyLinuxDoConnectClientID     = "linuxdo_connect_client_id"
	SettingKeyLinuxDoConnectClientSecret = "linuxdo_connect_client_secret"
	SettingKeyLinuxDoConnectRedirectURL  = "linuxdo_connect_redirect_url"

	// DingTalk Connect OAuth 登录设置
	SettingKeyDingTalkConnectEnabled                 = "dingtalk_connect_enabled"
	SettingKeyDingTalkConnectClientID                = "dingtalk_connect_client_id"
	SettingKeyDingTalkConnectClientSecret            = "dingtalk_connect_client_secret"
	SettingKeyDingTalkConnectRedirectURL             = "dingtalk_connect_redirect_url"
	SettingKeyDingTalkConnectCorpRestrictionPolicy   = "dingtalk_connect_corp_restriction_policy"
	SettingKeyDingTalkConnectInternalCorpID          = "dingtalk_connect_internal_corp_id"
	SettingKeyDingTalkConnectBypassRegistration      = "dingtalk_connect_bypass_registration"
	SettingKeyDingTalkConnectSyncCorpEmail           = "dingtalk_connect_sync_corp_email"
	SettingKeyDingTalkConnectSyncDisplayName         = "dingtalk_connect_sync_display_name"
	SettingKeyDingTalkConnectSyncDept                = "dingtalk_connect_sync_dept"
	SettingKeyDingTalkConnectSyncCorpEmailAttrKey    = "dingtalk_connect_sync_corp_email_attr_key"
	SettingKeyDingTalkConnectSyncDisplayNameAttrKey  = "dingtalk_connect_sync_display_name_attr_key"
	SettingKeyDingTalkConnectSyncDeptAttrKey         = "dingtalk_connect_sync_dept_attr_key"
	SettingKeyDingTalkConnectSyncCorpEmailAttrName   = "dingtalk_connect_sync_corp_email_attr_name"
	SettingKeyDingTalkConnectSyncDisplayNameAttrName = "dingtalk_connect_sync_display_name_attr_name"
	SettingKeyDingTalkConnectSyncDeptAttrName        = "dingtalk_connect_sync_dept_attr_name"

	// WeChat Connect OAuth 登录设置
	SettingKeyWeChatConnectEnabled             = "wechat_connect_enabled"
	SettingKeyWeChatConnectAppID               = "wechat_connect_app_id"
	SettingKeyWeChatConnectAppSecret           = "wechat_connect_app_secret"
	SettingKeyWeChatConnectOpenAppID           = "wechat_connect_open_app_id"
	SettingKeyWeChatConnectOpenAppSecret       = "wechat_connect_open_app_secret"
	SettingKeyWeChatConnectMPAppID             = "wechat_connect_mp_app_id"
	SettingKeyWeChatConnectMPAppSecret         = "wechat_connect_mp_app_secret"
	SettingKeyWeChatConnectMobileAppID         = "wechat_connect_mobile_app_id"
	SettingKeyWeChatConnectMobileAppSecret     = "wechat_connect_mobile_app_secret"
	SettingKeyWeChatConnectOpenEnabled         = "wechat_connect_open_enabled"
	SettingKeyWeChatConnectMPEnabled           = "wechat_connect_mp_enabled"
	SettingKeyWeChatConnectMobileEnabled       = "wechat_connect_mobile_enabled"
	SettingKeyWeChatConnectMode                = "wechat_connect_mode"
	SettingKeyWeChatConnectScopes              = "wechat_connect_scopes"
	SettingKeyWeChatConnectRedirectURL         = "wechat_connect_redirect_url"
	SettingKeyWeChatConnectFrontendRedirectURL = "wechat_connect_frontend_redirect_url"

	// Generic OIDC OAuth 登录设置
	SettingKeyOIDCConnectEnabled              = "oidc_connect_enabled"
	SettingKeyOIDCConnectProviderName         = "oidc_connect_provider_name"
	SettingKeyOIDCConnectClientID             = "oidc_connect_client_id"
	SettingKeyOIDCConnectClientSecret         = "oidc_connect_client_secret"
	SettingKeyOIDCConnectIssuerURL            = "oidc_connect_issuer_url"
	SettingKeyOIDCConnectDiscoveryURL         = "oidc_connect_discovery_url"
	SettingKeyOIDCConnectAuthorizeURL         = "oidc_connect_authorize_url"
	SettingKeyOIDCConnectTokenURL             = "oidc_connect_token_url"
	SettingKeyOIDCConnectUserInfoURL          = "oidc_connect_userinfo_url"
	SettingKeyOIDCConnectJWKSURL              = "oidc_connect_jwks_url"
	SettingKeyOIDCConnectScopes               = "oidc_connect_scopes"
	SettingKeyOIDCConnectRedirectURL          = "oidc_connect_redirect_url"
	SettingKeyOIDCConnectFrontendRedirectURL  = "oidc_connect_frontend_redirect_url"
	SettingKeyOIDCConnectTokenAuthMethod      = "oidc_connect_token_auth_method"
	SettingKeyOIDCConnectUsePKCE              = "oidc_connect_use_pkce"
	SettingKeyOIDCConnectValidateIDToken      = "oidc_connect_validate_id_token"
	SettingKeyOIDCConnectAllowedSigningAlgs   = "oidc_connect_allowed_signing_algs"
	SettingKeyOIDCConnectClockSkewSeconds     = "oidc_connect_clock_skew_seconds"
	SettingKeyOIDCConnectRequireEmailVerified = "oidc_connect_require_email_verified"
	SettingKeyOIDCConnectUserInfoEmailPath    = "oidc_connect_userinfo_email_path"
	SettingKeyOIDCConnectUserInfoIDPath       = "oidc_connect_userinfo_id_path"
	SettingKeyOIDCConnectUserInfoUsernamePath = "oidc_connect_userinfo_username_path"

	// GitHub / Google 邮箱快捷登录设置
	SettingKeyGitHubOAuthEnabled             = "github_oauth_enabled"
	SettingKeyGitHubOAuthClientID            = "github_oauth_client_id"
	SettingKeyGitHubOAuthClientSecret        = "github_oauth_client_secret"
	SettingKeyGitHubOAuthRedirectURL         = "github_oauth_redirect_url"
	SettingKeyGitHubOAuthFrontendRedirectURL = "github_oauth_frontend_redirect_url"
	SettingKeyGoogleOAuthEnabled             = "google_oauth_enabled"
	SettingKeyGoogleOAuthClientID            = "google_oauth_client_id"
	SettingKeyGoogleOAuthClientSecret        = "google_oauth_client_secret"
	SettingKeyGoogleOAuthRedirectURL         = "google_oauth_redirect_url"
	SettingKeyGoogleOAuthFrontendRedirectURL = "google_oauth_frontend_redirect_url"

	// OEM设置
	SettingKeySiteName                    = "site_name"                     // 网站名称
	SettingKeySiteLogo                    = "site_logo"                     // 网站Logo (base64)
	SettingKeySiteSubtitle                = "site_subtitle"                 // 网站副标题
	SettingKeyAPIBaseURL                  = "api_base_url"                  // API端点地址（用于客户端配置和导入）
	SettingKeyContactInfo                 = "contact_info"                  // 客服联系方式
	SettingKeyDocURL                      = "doc_url"                       // 文档链接
	SettingKeyHomeContent                 = "home_content"                  // 首页内容（支持 Markdown/HTML，或 URL 作为 iframe src）
	SettingKeyCompactHomeEnabled          = "compact_home_enabled"          // 使用精简首页预设
	SettingKeyHideCcsImportButton         = "hide_ccs_import_button"        // 是否隐藏 API Keys 页面的导入 CCS 按钮
	SettingKeyPurchaseSubscriptionEnabled = "purchase_subscription_enabled" // 是否展示"购买订阅"页面入口
	SettingKeyPurchaseSubscriptionURL     = "purchase_subscription_url"     // "购买订阅"页面 URL（作为 iframe src）
	SettingKeyTableDefaultPageSize        = "table_default_page_size"       // 表格默认每页条数
	SettingKeyTablePageSizeOptions        = "table_page_size_options"       // 表格可选每页条数（JSON 数组）
	SettingKeyCustomMenuItems             = "custom_menu_items"             // 自定义菜单项（JSON 数组）
	SettingKeyCustomEndpoints             = "custom_endpoints"              // 自定义端点列表（JSON 数组）
	SettingKeyAnthropicKiroKnowledgePack  = "anthropic_kiro_knowledge_pack" // Kiro 保护知识包（JSON，可由后台任务自动刷新）

	// 默认配置
	SettingKeyDefaultConcurrency   = "default_concurrency"    // 新用户默认并发量
	SettingKeyDefaultBalance       = "default_balance"        // 新用户默认余额
	SettingKeyDefaultSubscriptions = "default_subscriptions"  // 新用户默认订阅列表（JSON）
	SettingKeyDefaultUserRPMLimit  = "default_user_rpm_limit" // 新用户默认 RPM 限制（0 = 不限制）

	// 第三方认证来源默认授予配置
	SettingKeyAuthSourceDefaultEmailBalance             = "auth_source_default_email_balance"
	SettingKeyAuthSourceDefaultEmailConcurrency         = "auth_source_default_email_concurrency"
	SettingKeyAuthSourceDefaultEmailSubscriptions       = "auth_source_default_email_subscriptions"
	SettingKeyAuthSourceDefaultEmailGrantOnSignup       = "auth_source_default_email_grant_on_signup"
	SettingKeyAuthSourceDefaultEmailGrantOnFirstBind    = "auth_source_default_email_grant_on_first_bind"
	SettingKeyAuthSourceDefaultLinuxDoBalance           = "auth_source_default_linuxdo_balance"
	SettingKeyAuthSourceDefaultLinuxDoConcurrency       = "auth_source_default_linuxdo_concurrency"
	SettingKeyAuthSourceDefaultLinuxDoSubscriptions     = "auth_source_default_linuxdo_subscriptions"
	SettingKeyAuthSourceDefaultLinuxDoGrantOnSignup     = "auth_source_default_linuxdo_grant_on_signup"
	SettingKeyAuthSourceDefaultLinuxDoGrantOnFirstBind  = "auth_source_default_linuxdo_grant_on_first_bind"
	SettingKeyAuthSourceDefaultOIDCBalance              = "auth_source_default_oidc_balance"
	SettingKeyAuthSourceDefaultOIDCConcurrency          = "auth_source_default_oidc_concurrency"
	SettingKeyAuthSourceDefaultOIDCSubscriptions        = "auth_source_default_oidc_subscriptions"
	SettingKeyAuthSourceDefaultOIDCGrantOnSignup        = "auth_source_default_oidc_grant_on_signup"
	SettingKeyAuthSourceDefaultOIDCGrantOnFirstBind     = "auth_source_default_oidc_grant_on_first_bind"
	SettingKeyAuthSourceDefaultWeChatBalance            = "auth_source_default_wechat_balance"
	SettingKeyAuthSourceDefaultWeChatConcurrency        = "auth_source_default_wechat_concurrency"
	SettingKeyAuthSourceDefaultWeChatSubscriptions      = "auth_source_default_wechat_subscriptions"
	SettingKeyAuthSourceDefaultWeChatGrantOnSignup      = "auth_source_default_wechat_grant_on_signup"
	SettingKeyAuthSourceDefaultWeChatGrantOnFirstBind   = "auth_source_default_wechat_grant_on_first_bind"
	SettingKeyAuthSourceDefaultGitHubBalance            = "auth_source_default_github_balance"
	SettingKeyAuthSourceDefaultGitHubConcurrency        = "auth_source_default_github_concurrency"
	SettingKeyAuthSourceDefaultGitHubSubscriptions      = "auth_source_default_github_subscriptions"
	SettingKeyAuthSourceDefaultGitHubGrantOnSignup      = "auth_source_default_github_grant_on_signup"
	SettingKeyAuthSourceDefaultGitHubGrantOnFirstBind   = "auth_source_default_github_grant_on_first_bind"
	SettingKeyAuthSourceDefaultGoogleBalance            = "auth_source_default_google_balance"
	SettingKeyAuthSourceDefaultGoogleConcurrency        = "auth_source_default_google_concurrency"
	SettingKeyAuthSourceDefaultGoogleSubscriptions      = "auth_source_default_google_subscriptions"
	SettingKeyAuthSourceDefaultGoogleGrantOnSignup      = "auth_source_default_google_grant_on_signup"
	SettingKeyAuthSourceDefaultGoogleGrantOnFirstBind   = "auth_source_default_google_grant_on_first_bind"
	SettingKeyAuthSourceDefaultDingTalkBalance          = "auth_source_default_dingtalk_balance"
	SettingKeyAuthSourceDefaultDingTalkConcurrency      = "auth_source_default_dingtalk_concurrency"
	SettingKeyAuthSourceDefaultDingTalkSubscriptions    = "auth_source_default_dingtalk_subscriptions"
	SettingKeyAuthSourceDefaultDingTalkGrantOnSignup    = "auth_source_default_dingtalk_grant_on_signup"
	SettingKeyAuthSourceDefaultDingTalkGrantOnFirstBind = "auth_source_default_dingtalk_grant_on_first_bind"
	SettingKeyForceEmailOnThirdPartySignup              = "force_email_on_third_party_signup"

	// 管理员 API Key
	SettingKeyAdminAPIKey = "admin_api_key" // 全局管理员 API Key（用于外部系统集成）

	// Gemini 配额策略（JSON）
	SettingKeyGeminiQuotaPolicy = "gemini_quota_policy"

	// Model fallback settings
	SettingKeyEnableModelFallback      = "enable_model_fallback"
	SettingKeyFallbackModelAnthropic   = "fallback_model_anthropic"
	SettingKeyFallbackModelOpenAI      = "fallback_model_openai"
	SettingKeyFallbackModelGemini      = "fallback_model_gemini"
	SettingKeyFallbackModelAntigravity = "fallback_model_antigravity"

	// Request identity patch (Claude -> Gemini systemInstruction injection)
	SettingKeyEnableIdentityPatch = "enable_identity_patch"
	SettingKeyIdentityPatchPrompt = "identity_patch_prompt"

	// =========================
	// Ops Monitoring (vNext)
	// =========================

	// SettingKeyOpsMonitoringEnabled is a DB-backed soft switch to enable/disable ops module at runtime.
	SettingKeyOpsMonitoringEnabled = "ops_monitoring_enabled"

	// SettingKeyOpsRealtimeMonitoringEnabled controls realtime features (e.g. WS/QPS push).
	SettingKeyOpsRealtimeMonitoringEnabled = "ops_realtime_monitoring_enabled"

	// SettingKeyOpsQueryModeDefault controls the default query mode for ops dashboard (auto/raw/preagg).
	SettingKeyOpsQueryModeDefault = "ops_query_mode_default"

	// SettingKeyOpsEmailNotificationConfig stores JSON config for ops email notifications.
	SettingKeyOpsEmailNotificationConfig = "ops_email_notification_config"

	// SettingKeyOpsAlertRuntimeSettings stores JSON config for ops alert evaluator runtime settings.
	SettingKeyOpsAlertRuntimeSettings = "ops_alert_runtime_settings"

	// SettingKeyOpsMetricsIntervalSeconds controls the ops metrics collector interval (>=60).
	SettingKeyOpsMetricsIntervalSeconds = "ops_metrics_interval_seconds"

	// SettingKeyOpsAdvancedSettings stores JSON config for ops advanced settings (data retention, aggregation).
	SettingKeyOpsAdvancedSettings = "ops_advanced_settings"

	// SettingKeyOpsRuntimeLogConfig stores JSON config for runtime log settings.
	SettingKeyOpsRuntimeLogConfig = "ops_runtime_log_config"

	// =========================
	// Channel Monitor (渠道监控)
	// =========================

	// SettingKeyChannelMonitorEnabled is a DB-backed soft switch for the channel monitor feature.
	// When false: runner skips scheduling and user-facing endpoints return an empty list.
	SettingKeyChannelMonitorEnabled = "channel_monitor_enabled"

	// SettingKeyChannelMonitorDefaultIntervalSeconds controls the default interval (seconds)
	// pre-filled when creating a new channel monitor from the admin UI. Range: [15, 3600].
	SettingKeyChannelMonitorDefaultIntervalSeconds = "channel_monitor_default_interval_seconds"

	// SettingKeyAvailableChannelsEnabled is a DB-backed soft switch for the "Available Channels"
	// user-facing aggregate view. When false: user endpoint returns an empty list and the
	// sidebar entry is hidden. Defaults to false (opt-in feature).
	SettingKeyAvailableChannelsEnabled = "available_channels_enabled"

	// Model Plaza is an opt-in, read-only model and group pricing catalog.
	SettingKeyModelPlazaEnabled     = "model_plaza_enabled"
	SettingKeyModelPlazaRequireAuth = "model_plaza_require_auth"
	SettingKeyModelPlazaDescription = "model_plaza_description"

	// =========================
	// Overload Cooldown (529)
	// =========================

	// SettingKeyOverloadCooldownSettings stores JSON config for 529 overload cooldown handling.
	SettingKeyOverloadCooldownSettings = "overload_cooldown_settings"

	// SettingKeyRateLimit429CooldownSettings stores JSON config for 429 fallback cooldown handling.
	SettingKeyRateLimit429CooldownSettings = "rate_limit_429_cooldown_settings"
	SettingKeyPanelRateLimitSettings       = "panel_rate_limit_settings"

	// =========================
	// Stream Timeout Handling
	// =========================

	// SettingKeyStreamTimeoutSettings stores JSON config for stream timeout handling.
	SettingKeyStreamTimeoutSettings = "stream_timeout_settings"

	// =========================
	// Request Rectifier (请求整流器)
	// =========================

	// SettingKeyRectifierSettings stores JSON config for rectifier settings (thinking signature + budget).
	SettingKeyRectifierSettings = "rectifier_settings"

	// =========================
	// Beta Policy Settings
	// =========================

	// SettingKeyBetaPolicySettings stores JSON config for beta policy rules.
	SettingKeyBetaPolicySettings = "beta_policy_settings"

	// SettingKeyOpenAIFastPolicySettings stores JSON config for OpenAI
	// service_tier (fast/flex) policy rules. Mirrors BetaPolicySettings but
	// targets OpenAI's body-level service_tier field instead of Claude's
	// anthropic-beta header.
	SettingKeyOpenAIFastPolicySettings = "openai_fast_policy_settings"

	// =========================
	// Claude Code Version Check
	// =========================

	// SettingKeyMinClaudeCodeVersion 最低 Claude Code 版本号要求 (semver, 如 "2.1.0"，空值=不检查)
	SettingKeyMinClaudeCodeVersion = "min_claude_code_version"

	// SettingKeyMaxClaudeCodeVersion 最高 Claude Code 版本号限制 (semver, 如 "3.0.0"，空值=不检查)
	SettingKeyMaxClaudeCodeVersion = "max_claude_code_version"

	// SettingKeyAllowUngroupedKeyScheduling 允许未分组 API Key 调度（默认 false：未分组 Key 返回 403）
	SettingKeyAllowUngroupedKeyScheduling = "allow_ungrouped_key_scheduling"
	// SettingKeyOpenAIPoolDownstreamModelLimitProtectionEnabled OpenAI 池模式对下游隐藏模型路由 404/model_not_found，避免下游写入模型限流（默认 true）
	SettingKeyOpenAIPoolDownstreamModelLimitProtectionEnabled = "openai_pool_downstream_model_limit_protection_enabled"
	// SettingKeyOpenAIPoolRecoveryProbeEnabled 非图片池软冷却到期后是否启用恢复探测（默认 true）
	SettingKeyOpenAIPoolRecoveryProbeEnabled = "openai_pool_recovery_probe_enabled"
	// SettingKeyOpenAIPoolRecoveryProbeModel 非图片池恢复探测模型（默认 OpenAI 默认测试模型）
	SettingKeyOpenAIPoolRecoveryProbeModel = "openai_pool_recovery_probe_model"
	// SettingKeyOpenAIPoolSoftCooldownMaxSeconds 非图片池软冷却最大秒数（默认 30）
	SettingKeyOpenAIPoolSoftCooldownMaxSeconds = "openai_pool_soft_cooldown_max_seconds"
	// SettingKeyOpenAIPoolProbeTimeoutSeconds 非图片池恢复探测超时秒数（默认 5）
	SettingKeyOpenAIPoolProbeTimeoutSeconds = "openai_pool_probe_timeout_seconds"
	// SettingKeyOpenAIImagePoolRecoveryProbeEnabled 图片池软冷却到期后是否启用恢复探测（默认 true）
	SettingKeyOpenAIImagePoolRecoveryProbeEnabled = "openai_image_pool_recovery_probe_enabled"
	// SettingKeyOpenAIImagePoolRecoveryProbeModel 图片池恢复探测模型（默认 gpt-image-2）
	SettingKeyOpenAIImagePoolRecoveryProbeModel = "openai_image_pool_recovery_probe_model"
	// SettingKeyOpenAIImagePoolSoftCooldownMaxSeconds 图片池软冷却最大秒数（默认 30）
	SettingKeyOpenAIImagePoolSoftCooldownMaxSeconds = "openai_image_pool_soft_cooldown_max_seconds"
	// SettingKeyOpenAIImagePoolProbeTimeoutSeconds 图片池恢复探测超时秒数（默认 360）
	SettingKeyOpenAIImagePoolProbeTimeoutSeconds = "openai_image_pool_probe_timeout_seconds"
	// SettingKeyAnthropicPoolRecoveryProbeEnabled Anthropic 池软冷却到期后是否启用恢复探测（默认 true）
	SettingKeyAnthropicPoolRecoveryProbeEnabled = "anthropic_pool_recovery_probe_enabled"
	// SettingKeyAnthropicPoolRecoveryProbeModel Anthropic 池恢复探测模型（默认 claude-sonnet-4-6）
	SettingKeyAnthropicPoolRecoveryProbeModel = "anthropic_pool_recovery_probe_model"
	// SettingKeyAnthropicPoolSoftCooldownMaxSeconds Anthropic 池软冷却最大秒数（默认 30）
	SettingKeyAnthropicPoolSoftCooldownMaxSeconds = "anthropic_pool_soft_cooldown_max_seconds"
	// SettingKeyAnthropicPoolProbeTimeoutSeconds Anthropic 池恢复探测超时秒数（默认 5）
	SettingKeyAnthropicPoolProbeTimeoutSeconds = "anthropic_pool_probe_timeout_seconds"
	SettingKeyNonOpenAIPoolSettings            = "non_openai_pool_settings"

	// SettingKeyBackendModeEnabled Backend 模式：禁用用户注册和自助服务，仅管理员可登录
	SettingKeyBackendModeEnabled = "backend_mode_enabled"

	// Gateway Forwarding Behavior
	// SettingKeyEnableFingerprintUnification 是否统一 OAuth 账号的 X-Stainless-* 指纹头（默认 true）
	SettingKeyEnableFingerprintUnification = "enable_fingerprint_unification"
	// SettingKeyEnableMetadataPassthrough 是否透传客户端原始 metadata.user_id（默认 false）
	SettingKeyEnableMetadataPassthrough = "enable_metadata_passthrough"
	// SettingKeyEnableCCHSigning 已废弃（no-op）：新版 Claude Code CLI 已取消 cch 签名字段。
	// 保留该 key 仅为向后兼容，开关不再产生任何效果。
	SettingKeyEnableCCHSigning = "enable_cch_signing"
	// SettingKeyEnableClaudeOAuthSystemPromptInjection 是否对 Claude OAuth mimic 路径注入可配置 Claude Code system blocks（默认 false）
	SettingKeyEnableClaudeOAuthSystemPromptInjection = "enable_claude_oauth_system_prompt_injection"
	// SettingKeyClaudeOAuthSystemPrompt Claude OAuth mimic 路径注入的通用扩展 system prompt（空值使用内置默认）
	SettingKeyClaudeOAuthSystemPrompt = "claude_oauth_system_prompt"
	// SettingKeyClaudeOAuthSystemPromptBlocks Claude OAuth mimic 路径注入的 system blocks JSON 配置（空值使用内置默认）
	SettingKeyClaudeOAuthSystemPromptBlocks = "claude_oauth_system_prompt_blocks"
	// SettingKeyEnableAnthropicCacheTTL1hInjection 是否对 Anthropic OAuth/SetupToken 请求体注入 1h cache_control ttl（默认 false）
	SettingKeyEnableAnthropicCacheTTL1hInjection = "enable_anthropic_cache_ttl_1h_injection"
	// SettingKeyRewriteMessageCacheControl 是否改写 messages[*].content[*].cache_control（默认 false）
	SettingKeyRewriteMessageCacheControl = "rewrite_message_cache_control"
	// SettingKeyEnableClientDatelineNormalization 是否清洗 Anthropic 客户端 dateline 指纹（默认 true）
	SettingKeyEnableClientDatelineNormalization = "enable_client_dateline_normalization"
	// SettingKeyStreamLowLatencyMode OpenAI 流式低延迟策略：off/smart/aggressive
	SettingKeyStreamLowLatencyMode = "stream_low_latency_mode"
	// Gateway concurrency profile. Time values are persisted as integer
	// milliseconds so the admin UI can edit them without duration parsing.
	SettingKeyGatewayUserSlotWaitTimeoutMS    = "gateway_user_slot_wait_timeout_ms"
	SettingKeyGatewayAccountSlotWaitTimeoutMS = "gateway_account_slot_wait_timeout_ms"
	SettingKeyGatewayEdgeQueueWaitBudgetMS    = "gateway_edge_queue_wait_budget_ms"
	SettingKeyGatewayEdgeGlobalWorkers        = "gateway_edge_global_workers"
	SettingKeyGatewayUserWaitingExtra         = "gateway_user_waiting_extra"
	SettingKeyGatewayRetryAfterMS             = "gateway_retry_after_ms"
	// OpenAI upstream response-header protection is separate from the
	// concurrency wait profile. Zero means unlimited when the protection is on.
	SettingKeyGatewayOpenAIResponseHeaderTimeoutEnabled = "gateway_openai_response_header_timeout_enabled"
	SettingKeyGatewayOpenAIResponseHeaderTimeoutMS      = "gateway_openai_response_header_timeout_ms"
	// Edge upstream protection is independent from the concurrency wait profile.
	SettingKeyGatewayProtectionEnabled             = "gateway_edge_protection_enabled"
	SettingKeyGatewayEdgeConnectTimeoutMS          = "gateway_edge_connect_timeout_ms"
	SettingKeyGatewayEdgeResponseHeaderTimeoutMS   = "gateway_edge_response_header_timeout_ms"
	SettingKeyGatewayEdgeResponseHeaderBudgetMS    = "gateway_edge_response_header_budget_ms"
	SettingKeyGatewayEdgeBodyIdleTimeoutMS         = "gateway_edge_body_idle_timeout_ms"
	SettingKeyGatewayEdgeResponseHeaderMaxAttempts = "gateway_edge_response_header_max_attempts"
	SettingKeyGatewayEdgeResponseHeaderFailover    = "gateway_edge_response_header_failover"
	SettingKeyGatewayEdgeExposeRetriedUsage        = "gateway_edge_expose_retried_usage"
	// Dedicated OpenAI Responses health probes may reuse a recent successful
	// business request for the same API key, platform and requested model.
	SettingKeyOpenAIHealthProbeRecentSuccessEnabled    = "openai_health_probe_recent_success_enabled"
	SettingKeyOpenAIHealthProbeRecentSuccessTTLSeconds = "openai_health_probe_recent_success_ttl_seconds"
	SettingKeyOpenAIHealthProbeMaxAccountSwitches      = "openai_health_probe_max_account_switches"
	SettingKeyOpenAIHealthProbeTotalTimeoutSeconds     = "openai_health_probe_total_timeout_seconds"
	// SettingKeyGatewayEdgeLocalDataPlaneEnabled enables the versioned Rust
	// OpenAI HTTP/SSE data plane. It defaults on, while Edge readiness and the
	// durable-settlement guard still fail closed before any local hint is used.
	SettingKeyGatewayEdgeLocalDataPlaneEnabled = "gateway_edge_local_data_plane_enabled"
	// OpenAI first-token timeout placeholder defaults. These are templates for
	// accounts without an explicit account-level policy; account switches and
	// saved per-account stages remain authoritative.
	SettingKeyGatewayOpenAIAPIKeyFirstTokenTimeoutPlaceholderStages = "gateway_openai_apikey_first_token_timeout_placeholder_stages"
	SettingKeyGatewayOpenAIOAuthFirstTokenTimeoutPlaceholderStages  = "gateway_openai_oauth_first_token_timeout_placeholder_stages"
	// SettingKeyGatewayRetryAfterSeconds is kept for reading settings saved by
	// older versions; new writes and API payloads use milliseconds.
	SettingKeyGatewayRetryAfterSeconds = "gateway_retry_after_seconds"
	// SettingKeyLowLatencyStreamHeaders 旧版开关；true 兼容映射为 smart
	SettingKeyLowLatencyStreamHeaders = "low_latency_stream_headers"
	// SettingKeyAntigravityUserAgentVersion Antigravity 上游 User-Agent 版本号（空值使用环境变量/默认值）
	SettingKeyAntigravityUserAgentVersion = "antigravity_user_agent_version"
	// SettingKeyOpenAICodexUserAgent OpenAI Codex 完整 User-Agent（空值使用内置默认）
	// 当客户端 UA 被识别为浏览器（Chrome/Firefox/Safari/Edge 等）时，转发给 OpenAI 上游前会替换为此值，
	// 用于避免 Cloudflare 对浏览器型 UA 的质询拦截。
	SettingKeyOpenAICodexUserAgent = "openai_codex_user_agent"
	// SettingKeyOpenAICodexClientVersion is the administrator-pinned Codex
	// client version. It takes precedence over the background-synced value.
	SettingKeyOpenAICodexClientVersion = "openai_codex_client_version"
	// SettingKeyOpenAICodexClientVersionSynced is owned by the background
	// release synchronizer and is exposed read-only through the admin API.
	SettingKeyOpenAICodexClientVersionSynced = "openai_codex_client_version_synced"
	// SettingKeyOpenAICodexVersionAutoSyncEnabled controls GitHub release sync.
	// Missing and empty values are treated as disabled for local compatibility.
	SettingKeyOpenAICodexVersionAutoSyncEnabled = "openai_codex_version_auto_sync_enabled"
	// SettingKeyOpenAIAllowClaudeCodeCodexPlugin 全局开关：是否额外放行 Claude Code 的 Codex 插件（默认 false）。
	// 仅在账号 codex_cli_only 开启时生效；开启后无需逐账号配置 codex_cli_only_allowed_clients。
	SettingKeyOpenAIAllowClaudeCodeCodexPlugin = "openai_allow_claude_code_codex_plugin"
	// SettingKeyMinCodexVersion 最低 Codex 引擎版本要求（空值=不检查）。
	SettingKeyMinCodexVersion = "min_codex_version"
	// SettingKeyMaxCodexVersion 最高 Codex 引擎版本限制（空值=不检查）。
	SettingKeyMaxCodexVersion = "max_codex_version"
	// SettingKeyCodexCLIOnlyBlacklist 全局 codex_cli_only 黑名单 JSON。
	SettingKeyCodexCLIOnlyBlacklist = "codex_cli_only_blacklist"
	// SettingKeyCodexCLIOnlyWhitelist 全局 codex_cli_only 自由白名单 JSON。
	SettingKeyCodexCLIOnlyWhitelist = "codex_cli_only_whitelist"
	// SettingKeyCodexCLIOnlyAllowAppServerClients 是否允许 app-server 客户端策略扩展。
	SettingKeyCodexCLIOnlyAllowAppServerClients = "codex_cli_only_allow_app_server_clients"
	// SettingKeyCodexCLIOnlyEngineFingerprintSignals codex_cli_only 引擎指纹信号 JSON。
	SettingKeyCodexCLIOnlyEngineFingerprintSignals = "codex_cli_only_engine_fingerprint_signals"

	// 余额不足提醒
	SettingKeyBalanceLowNotifyEnabled     = "balance_low_notify_enabled"      // 全局开关
	SettingKeyBalanceLowNotifyThreshold   = "balance_low_notify_threshold"    // 默认阈值（USD）
	SettingKeyBalanceLowNotifyRechargeURL = "balance_low_notify_recharge_url" // 充值页面 URL

	// 订阅到期提醒
	SettingKeySubscriptionExpiryNotifyEnabled = "subscription_expiry_notify_enabled" // 订阅到期提醒全局开关，默认开启

	// 账号限额通知
	SettingKeyAccountQuotaNotifyEnabled = "account_quota_notify_enabled" // 全局开关
	SettingKeyAccountQuotaNotifyEmails  = "account_quota_notify_emails"  // 管理员通知邮箱列表（JSON 数组）

	// Web Search Emulation
	SettingKeyWebSearchEmulationConfig = "web_search_emulation_config" // JSON 配置
)

// SettingKeyDefaultPlatformQuotas —— 系统全局：每用户 × 平台日/周/月 USD 上限（JSON）。
// 值为 map[platform]{daily,weekly,monthly}，null/缺省 = 不限制；0 = 禁用；>0 = USD 上限。
const SettingKeyDefaultPlatformQuotas = "default_platform_quotas"

// QuotaDimension constants for spark shadow accounts.
const (
	QuotaDimensionGlobal = "global"
	QuotaDimensionSpark  = "spark"
)

// SettingKeyAuthSourcePlatformQuotas 返回某 auth source 的 platform quota JSON key。
// 形如 auth_source_default_{source}_platform_quotas
func SettingKeyAuthSourcePlatformQuotas(source string) string {
	return fmt.Sprintf("auth_source_default_%s_platform_quotas", source)
}

// AdminAPIKeyPrefix is the prefix for admin API keys (distinct from user "sk-" keys).
const AdminAPIKeyPrefix = "admin-"

// SettingKeyAllowUserViewErrorRequests controls whether end users can view
// their own failed requests on the usage page. Default false (opt-in).
const SettingKeyAllowUserViewErrorRequests = "allow_user_view_error_requests"
