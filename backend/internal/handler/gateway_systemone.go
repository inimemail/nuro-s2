package handler

import (
	"context"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/typesafe"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// SystemOne handles the native TypeSafe System One API. It is deliberately
// separate from Messages/Responses/Chat Completions to preserve protocol
// isolation and avoid applying incompatible request transformations.
func (h *GatewayHandler) SystemOne(c *gin.Context) {
	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	if apiKey.Group == nil || (!service.IsSystemOnePlatform(apiKey.Group.Platform) && apiKey.Group.Platform != service.PlatformComposite) {
		h.errorResponse(c, http.StatusNotFound, "not_found_error", "System One is not enabled for this group")
		return
	}
	body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		status, message := requestBodyReadFailure(c.Request, err)
		h.errorResponse(c, status, "invalid_request_error", message)
		return
	}
	model, err := typesafe.ValidateSystemOneRequest(body)
	if err != nil {
		status := http.StatusBadRequest
		if err == typesafe.ErrStreamingUnsupported {
			status = http.StatusBadRequest
		}
		h.errorResponse(c, status, "invalid_request_error", err.Error())
		return
	}
	public := model
	platform := apiKey.Group.Platform
	if platform == service.PlatformComposite {
		resolver := service.DefaultCompositeRouteResolver()
		if resolver == nil || apiKey.GroupID == nil {
			h.errorResponse(c, 404, "not_found_error", "No System One route")
			return
		}
		route, e := resolver.Resolve(c.Request.Context(), *apiKey.GroupID, model, service.CompositeRouteEndpointSystemOne)
		if e != nil || route.Source != service.CompositeRouteSourceExplicit || !service.IsSystemOnePlatform(route.TargetPlatform) {
			h.errorResponse(c, 404, "not_found_error", "No System One route")
			return
		}
		platform = route.TargetPlatform
		if route.UpstreamModel != "" {
			model = route.UpstreamModel
		}
		c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(c.Request.Context(), platform))
	}
	mapping, restricted := h.gatewayService.ResolveChannelMappingAndRestrict(c.Request.Context(), apiKey.GroupID, model)
	if restricted {
		h.errorResponse(c, 403, "invalid_request_error", "Model is not available")
		return
	}
	if mapping.MappedModel != "" {
		model = mapping.MappedModel
	}
	c.Request = c.Request.WithContext(service.WithResolvedUpstreamModel(c.Request.Context(), model))
	// System One is a non-streaming generation endpoint, but it still shares
	// the same user concurrency and billing gates as the other generation APIs.
	// Keep these checks after request validation so malformed payloads do not
	// consume a user slot or trigger a balance lookup.
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		h.errorResponse(c, http.StatusInternalServerError, "api_error", "User context not found")
		return
	}
	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	maxWait := service.CalculateMaxWaitWithExtra(subject.Concurrency, h.concurrencyHelper.userWaitingExtra())
	canWait, err := h.concurrencyHelper.IncrementWaitCount(c.Request.Context(), subject.UserID, maxWait)
	waitCounted := false
	if err != nil {
		// Preserve the existing fail-open behavior when the wait counter backend
		// is unavailable; the actual slot acquisition still enforces capacity.
	} else if !canWait {
		h.concurrencyHelper.setRetryAfter(c)
		h.errorResponse(c, http.StatusTooManyRequests, "rate_limit_error", "Too many pending requests, please retry later")
		return
	} else {
		waitCounted = true
	}
	defer func() {
		if waitCounted {
			h.concurrencyHelper.DecrementWaitCount(c.Request.Context(), subject.UserID)
		}
	}()

	streamStarted := false
	userRelease, err := h.concurrencyHelper.AcquireUserSlotWithWait(c, subject.UserID, subject.Concurrency, false, &streamStarted)
	if err != nil {
		h.handleConcurrencyError(c, err, "user", streamStarted)
		return
	}
	if waitCounted {
		h.concurrencyHelper.DecrementWaitCount(c.Request.Context(), subject.UserID)
		waitCounted = false
	}
	userRelease = wrapReleaseOnDone(c.Request.Context(), userRelease)
	if userRelease != nil {
		defer userRelease()
	}

	if err := h.billingCacheService.CheckBillingEligibility(c.Request.Context(), apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(c.Request.Context(), apiKey)); err != nil {
		statusCode, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.errorResponse(c, statusCode, code, message)
		return
	}

	selection, err := h.gatewayService.SelectAccountWithLoadAwareness(c.Request.Context(), apiKey.GroupID, "", model, nil, "", apiKey.UserID)
	if err != nil || selection == nil || selection.Account == nil {
		h.errorResponse(c, http.StatusServiceUnavailable, "overloaded_error", "No available System One account")
		return
	}
	if release := wrapReleaseOnDone(c.Request.Context(), selection.ReleaseFunc); release != nil {
		defer release()
	}
	account := selection.Account
	if account.Platform != platform || !account.SupportsSystemOne(model) {
		h.errorResponse(c, http.StatusNotFound, "not_found_error", "No System One account is available")
		return
	}
	mapped := account.GetMappedModel(model)
	if h.gatewayService.ValidateModelPricing(c.Request.Context(), apiKey, mapped) != nil {
		h.errorResponse(c, 503, "billing_error", "System One model pricing is not configured")
		return
	}
	if !selection.Acquired {
		release, ok := h.waitSystemOneAccount(c, account, selection.WaitPlan)
		if !ok {
			return
		}
		if release != nil {
			defer release()
		}
	}
	if c.Request.Context().Err() != nil {
		return
	}
	result, responseBody, status, err := h.gatewayService.ForwardSystemOne(c.Request.Context(), account, body)
	if err != nil {
		// Keep adaptive scheduling health in sync with every completed upstream
		// attempt. TypeSafe is non-streaming, so there is no first-token sample.
		h.reportAccountScheduleResult(account, false, nil)
		if status < 400 {
			status = http.StatusBadGateway
		}
		h.errorResponse(c, status, "upstream_error", err.Error())
		return
	}
	c.Header("Content-Type", "application/json")
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "application/json", responseBody)
	if result == nil {
		h.reportAccountScheduleResult(account, false, nil)
		return
	}
	h.reportAccountScheduleResult(account, true, nil)
	result.Model = public

	usageFields := mapping.ToUsageFields(public, mapped)
	// Record the exact priced model validated above, including account aliases.
	usageFields.ChannelMappedModel = mapped
	usageFields.BillingModelSource = service.BillingModelSourceChannelMapped
	parsed := &service.ParsedRequest{Model: public, GroupID: apiKey.GroupID}
	quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
	payloadHash := service.HashUsageRequestPayload(body)
	userAgent, clientIP := c.GetHeader("User-Agent"), ip.GetClientIP(c)
	h.submitUsageRecordTask(c.Request.Context(), func(ctx context.Context) {
		if apiKey.Group.Platform == service.PlatformComposite {
			ctx = service.WithResolvedTargetPlatform(ctx, platform)
		}
		if err := h.gatewayService.RecordUsage(ctx, &service.RecordUsageInput{
			Result: result, ParsedRequest: parsed, APIKey: apiKey, User: apiKey.User, Account: account, Subscription: subscription,
			InboundEndpoint: EndpointSystemOne, UpstreamEndpoint: EndpointSystemOne,
			UserAgent: userAgent, IPAddress: clientIP,
			RequestPayloadHash: payloadHash, APIKeyService: h.apiKeyService,
			QuotaPlatform: quotaPlatform, ChannelUsageFields: usageFields,
		}); err != nil {
			logger.L().Error("systemone.record_usage_failed", zap.Int64("account_id", account.ID), zap.Error(err))
		}
	})
}

// A wait plan is not an admission. Count only the time spent in the queue,
// then hold the acquired account slot through the upstream request.
func (h *GatewayHandler) waitSystemOneAccount(c *gin.Context, account *service.Account, plan *service.AccountWaitPlan) (func(), bool) {
	if plan == nil {
		markOpsRoutingCapacityLimited(c)
		h.errorResponse(c, http.StatusServiceUnavailable, "overloaded_error", "No available System One account")
		return nil, false
	}
	ctx := c.Request.Context()
	canWait, err := h.concurrencyHelper.IncrementAccountWaitCount(ctx, account.ID, plan.MaxWaiting)
	if err == nil {
		if !canWait {
			h.concurrencyHelper.setRetryAfter(c)
			h.errorResponse(c, http.StatusTooManyRequests, "rate_limit_error", "Too many pending requests, please retry later")
			return nil, false
		}
		defer h.concurrencyHelper.DecrementAccountWaitCount(ctx, account.ID)
	}
	started := false
	release, err := h.concurrencyHelper.AcquireAccountSlotWithWaitTimeout(c, account.ID, plan.MaxConcurrency, plan.Timeout, false, &started, account.Platform)
	if err != nil {
		h.handleConcurrencyError(c, err, "account", false)
		return nil, false
	}
	return wrapReleaseOnDone(ctx, release), true
}
