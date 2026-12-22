package service

import (
	"context"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/gin-gonic/gin"
)

const errorPassthroughServiceContextKey = "error_passthrough_service"

// BindErrorPassthroughService 将错误透传服务绑定到请求上下文，供 service 层在非 failover 场景下复用规则。
func BindErrorPassthroughService(c *gin.Context, svc *ErrorPassthroughService) {
	if c == nil || svc == nil {
		return
	}
	c.Set(errorPassthroughServiceContextKey, svc)
	if c.Request != nil {
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), errorPassthroughRequestKey{}, svc))
	}
}

func getBoundErrorPassthroughService(c *gin.Context) *ErrorPassthroughService {
	if c == nil {
		return nil
	}
	v, ok := c.Get(errorPassthroughServiceContextKey)
	if !ok {
		return nil
	}
	svc, ok := v.(*ErrorPassthroughService)
	if !ok {
		return nil
	}
	return svc
}

// applyErrorPassthroughRule 按规则改写错误响应；未命中时返回默认响应参数。
func applyErrorPassthroughRule(
	c *gin.Context,
	platform string,
	upstreamStatus int,
	responseBody []byte,
	defaultStatus int,
	defaultErrType string,
	defaultErrMsg string,
) (status int, errType string, errMsg string, matched bool) {
	status = defaultStatus
	errType = defaultErrType
	errMsg = defaultErrMsg

	svc := getBoundErrorPassthroughService(c)
	if svc == nil {
		return status, errType, errMsg, false
	}

	rule := svc.MatchRule(platform, upstreamStatus, responseBody)
	if rule == nil {
		return status, errType, errMsg, false
	}

	status, errMsg = projectErrorPassthroughRule(c, rule, upstreamStatus, defaultErrMsg)
	return status, "upstream_error", errMsg, true
}

func projectErrorPassthroughRule(c *gin.Context, rule *model.ErrorPassthroughRule, upstreamStatus int, defaultErrMsg string) (status int, errMsg string) {
	status = upstreamStatus
	if !rule.PassthroughCode && rule.ResponseCode != nil {
		status = *rule.ResponseCode
	}

	// Matching still uses the original body internally. Public responses never
	// inherit provider-controlled diagnostics or upstream identity, including
	// identities accidentally included in an administrator-authored message.
	if !rule.PassthroughBody && rule.CustomMessage != nil {
		errMsg = sanitizeUpstreamErrorMessage(*rule.CustomMessage)
	} else {
		errMsg = sanitizeUpstreamErrorMessage(defaultErrMsg)
	}
	if strings.TrimSpace(errMsg) == "" {
		errMsg = firstNonEmptyString(sanitizeUpstreamErrorMessage(defaultErrMsg), safeUpstreamErrorMessage)
	}

	// 命中 skip_monitoring 时在 context 中标记，供 ops_error_logger 跳过记录。
	if rule.SkipMonitoring {
		c.Set(OpsSkipPassthroughKey, true)
	}

	return status, errMsg
}

const compositeNoAccountKeyword = "composite_no_available_accounts"

// ApplyCompositeNoAccountRule is strictly local. Never refresh the cache or
// perform another routing lookup in an already saturated pool.
func ApplyCompositeNoAccountRule(c *gin.Context, fallback string) (int, string) {
	svc := getBoundErrorPassthroughService(c)
	if svc == nil || c.Request == nil {
		return http.StatusServiceUnavailable, fallback
	}
	platform, _ := ResolvedTargetPlatformFromContext(c.Request.Context())
	svc.localCacheMu.RLock()
	rules := svc.localCache
	svc.localCacheMu.RUnlock()
	rule := svc.matchScopedRules(rules, platform, http.StatusServiceUnavailable, []byte(compositeNoAccountKeyword), true)
	if rule == nil {
		return http.StatusServiceUnavailable, fallback
	}
	status, message := projectErrorPassthroughRule(c, rule, http.StatusServiceUnavailable, fallback)
	if strings.Contains(strings.ToLower(message), compositeNoAccountKeyword) {
		message = fallback
	}
	return status, message
}

type errorPassthroughRequestKey struct{}

// Rules can select the final response for a 413 before failover, but never
// change attempt execution certainty or grant permission to replay.
func matchesOpenAI413Rule(ctx context.Context, c *gin.Context, platform string, status int, body []byte) bool {
	if status != http.StatusRequestEntityTooLarge {
		return false
	}
	var svc *ErrorPassthroughService
	if ctx != nil {
		svc, _ = ctx.Value(errorPassthroughRequestKey{}).(*ErrorPassthroughService)
	}
	if svc == nil {
		svc = getBoundErrorPassthroughService(c)
	}
	return svc != nil && svc.MatchRule(platform, status, body) != nil
}
