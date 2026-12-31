package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type noAccountErrorClassification struct {
	Status            int
	ErrType           string
	Message           string
	ModelNotFound     bool
	RetryAfterSeconds int
}

// A cached limit cannot explain a failed lookup, cancellation or a mixed error.
// Only a pure no-account result (possibly wrapped) supports this diagnosis.
func canDiagnoseAccountRateLimit(ctx context.Context, selectionErr error) bool {
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if selectionErr == nil {
		return true
	}
	for err := selectionErr; err != nil; err = errors.Unwrap(err) {
		if err == service.ErrNoAvailableAccounts {
			return true
		}
	}
	return false
}

func classifyNoAccountError(
	ctx context.Context,
	diag service.ModelAvailabilityDiagnoser,
	apiKey *service.APIKey,
	routingModel string,
	_ string,
	platform string,
	selectionErr ...error,
) noAccountErrorClassification {
	fallback := noAccountErrorClassification{
		Status:  http.StatusServiceUnavailable,
		ErrType: "api_error",
		Message: "Service temporarily unavailable",
	}

	routingModel = strings.TrimSpace(routingModel)
	if diag == nil || apiKey == nil || apiKey.GroupID == nil || routingModel == "" {
		return fallback
	}

	result := diag.DiagnoseModelAvailabilityForPlatform(ctx, apiKey.GroupID, routingModel, platform)
	if result.HasAccountsInPool && !result.HasModelSupport {
		return noAccountErrorClassification{
			Status:        http.StatusBadRequest,
			ErrType:       "invalid_request_error",
			Message:       service.OpenAIPoolModelRoutingClientMessage(),
			ModelNotFound: true,
		}
	}
	var cause error
	if len(selectionErr) > 0 {
		cause = selectionErr[0]
	}
	if result.AllRateLimited && result.RetryAfterSeconds > 0 && apiKey.Group != nil && apiKey.Group.Platform == platform &&
		platform != service.PlatformComposite && canDiagnoseAccountRateLimit(ctx, cause) {
		return noAccountErrorClassification{Status: http.StatusTooManyRequests, ErrType: "rate_limit_error", Message: "Rate limit exceeded. Please retry later.", RetryAfterSeconds: result.RetryAfterSeconds}
	}
	fallback.RetryAfterSeconds = result.RetryAfterSeconds
	return fallback
}

// One failed composite candidate is not evidence that all routes are forbidden.
func channelDenied(key *service.APIKey, err error) bool {
	return key != nil && key.Group != nil && key.Group.Platform != service.PlatformComposite && errors.Is(err, service.ErrChannelModelRestricted)
}
func channelDeniedResponse() noAccountErrorClassification {
	return noAccountErrorClassification{Status: http.StatusNotFound, ErrType: "model_not_found", Message: "The requested model is not available on this channel", ModelNotFound: true}
}

func classifyNoAccountErrorFromGin(
	c *gin.Context,
	diag service.ModelAvailabilityDiagnoser,
	apiKey *service.APIKey,
	routingModel string,
	displayModel string,
	platform string, selectionErr ...error,
) noAccountErrorClassification {
	if len(selectionErr) > 0 && channelDenied(apiKey, selectionErr[0]) {
		return channelDeniedResponse()
	}
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	result := classifyNoAccountError(ctx, diag, apiKey, routingModel, displayModel, platform, selectionErr...)
	if c != nil && !c.Writer.Written() && result.RetryAfterSeconds > 0 && c.Writer.Header().Get("Retry-After") == "" {
		c.Header("Retry-After", strconv.Itoa(result.RetryAfterSeconds))
	}
	return result
}

func applyCompositeSelectionError(c *gin.Context, key *service.APIKey, err error, cls noAccountErrorClassification) noAccountErrorClassification {
	if channelDenied(key, err) {
		return channelDeniedResponse()
	}
	if cls.Status == http.StatusServiceUnavailable && key != nil && key.Group != nil && key.Group.Platform == service.PlatformComposite && (err == nil || errors.Is(err, service.ErrNoAvailableAccounts)) {
		cls.Status, cls.Message = service.ApplyCompositeNoAccountRule(c, cls.Message)
	}
	return cls
}

func selectionUnavailable(c *gin.Context, key *service.APIKey, err error) noAccountErrorClassification {
	return applyCompositeSelectionError(c, key, err, noAccountErrorClassification{Status: http.StatusServiceUnavailable, ErrType: "api_error", Message: "Service temporarily unavailable"})
}

func classifyOpenAICompatibleNoAccountErrorFromGin(
	c *gin.Context,
	diag service.ModelAvailabilityDiagnoser,
	apiKey *service.APIKey,
	routingModel string,
	displayModel string, selectionErr error,
) noAccountErrorClassification {
	if channelDenied(apiKey, selectionErr) {
		return channelDeniedResponse()
	}
	ctx := c.Request.Context()
	cls := classifyNoAccountError(ctx, diag, apiKey, routingModel, displayModel, openAICompatibleRequestPlatform(ctx, apiKey), selectionErr)
	cls = applyCompositeSelectionError(c, apiKey, selectionErr, cls)
	if !c.Writer.Written() && cls.RetryAfterSeconds > 0 && (cls.Status == 429 || cls.Status == 503 || cls.Status == 529) && c.Writer.Header().Get("Retry-After") == "" {
		c.Header("Retry-After", strconv.Itoa(cls.RetryAfterSeconds))
	}
	return cls
}

func openAICompatibleSelectionErrorForLog(err error, platform string) error {
	if err == nil || platform != service.PlatformGrok {
		return err
	}
	message := strings.ReplaceAll(err.Error(), "OpenAI accounts", "Grok accounts")
	if message == err.Error() {
		return err
	}
	return fmt.Errorf("%s", message)
}
