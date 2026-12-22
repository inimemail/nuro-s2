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

func classifyNoAccountError(
	ctx context.Context,
	diag service.ModelAvailabilityDiagnoser,
	apiKey *service.APIKey,
	routingModel string,
	_ string,
	platform string,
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
	fallback.RetryAfterSeconds = result.RetryAfterSeconds
	return fallback
}

func classifyNoAccountErrorFromGin(
	c *gin.Context,
	diag service.ModelAvailabilityDiagnoser,
	apiKey *service.APIKey,
	routingModel string,
	displayModel string,
	platform string,
) noAccountErrorClassification {
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	result := classifyNoAccountError(ctx, diag, apiKey, routingModel, displayModel, platform)
	if c != nil && !c.Writer.Written() && result.RetryAfterSeconds > 0 && c.Writer.Header().Get("Retry-After") == "" {
		c.Header("Retry-After", strconv.Itoa(result.RetryAfterSeconds))
	}
	return result
}

func applyCompositeSelectionError(c *gin.Context, key *service.APIKey, err error, cls noAccountErrorClassification) noAccountErrorClassification {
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
	ctx := c.Request.Context()
	cls := classifyNoAccountError(ctx, diag, apiKey, routingModel, displayModel, openAICompatibleRequestPlatform(ctx, apiKey))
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
