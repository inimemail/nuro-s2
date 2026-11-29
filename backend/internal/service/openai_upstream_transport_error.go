package service

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

const openAITransportErrorTempUnschedDuration = 10 * time.Minute
const openAITransportReachabilityShortCooldown = 30 * time.Second

var shortOpenAIReachabilityCooldownEnabled = strings.EqualFold(strings.TrimSpace(os.Getenv("GATEWAY_OPENAI_SHORT_REACHABILITY_COOLDOWN")), "true")

var openAITransportFailoverBody = []byte(`{"error":{"type":"upstream_error","message":"Upstream request failed"}}`)

type openAITransportErrorClass struct {
	Persistent bool
	ProxyAuth  bool
}

var openAIPersistentTransportErrorMarkers = []string{
	"authentication failed",
	"proxy authentication required",
	"connection refused",
	"no route to host",
	"network is unreachable",
	"no such host",
}

func classifyOpenAITransportError(err error) openAITransportErrorClass {
	if err == nil {
		return openAITransportErrorClass{}
	}
	if errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.EHOSTUNREACH) ||
		errors.Is(err, syscall.ENETUNREACH) {
		return openAITransportErrorClass{Persistent: true}
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		return openAITransportErrorClass{Persistent: true}
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "authentication failed") || strings.Contains(msg, "proxy authentication required") {
		return openAITransportErrorClass{Persistent: true, ProxyAuth: true}
	}
	for _, marker := range openAIPersistentTransportErrorMarkers {
		if strings.Contains(msg, marker) {
			return openAITransportErrorClass{Persistent: true}
		}
	}
	return openAITransportErrorClass{}
}

func (s *OpenAIGatewayService) handleOpenAIUpstreamTransportError(ctx context.Context, c *gin.Context, account *Account, err error, passthrough bool) error {
	safeErr := sanitizeUpstreamErrorMessageForOps(err.Error())
	if account == nil {
		return &UpstreamFailoverError{
			StatusCode:   http.StatusBadGateway,
			ResponseBody: openAITransportFailoverBody,
		}
	}
	setOpsUpstreamError(c, 0, safeErr, "")
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID:            opsUpstreamProxyID(account),
		ProxyName:          opsUpstreamProxyName(account),
		Platform:           account.Platform,
		AccountID:          account.ID,
		AccountName:        account.Name,
		UpstreamStatusCode: 0,
		Passthrough:        passthrough,
		Kind:               "request_error",
		Message:            safeErr,
	})

	if errors.Is(err, context.Canceled) {
		// Context cancellation includes downstream disconnects and the shared
		// response-header race losing branch. Preserve the historical behavior:
		// cancellation must not trigger another account switch or replay the POST.
		return err
	}
	if account.IsPoolMode() && nonOpenAIPoolPlatform(account.Platform) && s != nil && s.nonOpenAIPoolRuntime != nil {
		s.nonOpenAIPoolRuntime.markFailure(ctx, nonOpenAIPoolSettings(ctx, s.settingService), account, 0, safeErr, "transport_error")
	}
	// Pool accounts use their assignment/lease retry path. A transient or
	// transport failure must not write account-level temporary unschedulable
	// state that removes the whole pool from scheduling.
	if failure := classifyOpenAITransportError(err); failure.Persistent && !account.IsPoolMode() {
		cooldown := openAITransportErrorTempUnschedDuration
		if shortOpenAIReachabilityCooldownEnabled && account.IsOpenAI() && !failure.ProxyAuth {
			cooldown = openAITransportReachabilityShortCooldown
		}
		s.tempUnscheduleOpenAITransportErrorFor(ctx, account, safeErr, cooldown)
	}
	failoverErr := &UpstreamFailoverError{
		StatusCode:   http.StatusBadGateway,
		ResponseBody: openAITransportFailoverBody,
	}
	if account.IsOpenAIUpstreamConcurrencyRaceEnabled() {
		failoverErr.RetryRuleKey, failoverErr.RetryRuleLimit, _ = account.OpenAIUpstreamConcurrencyRaceRetryRule(0)
		failoverErr.RetryRuleTransport = failoverErr.RetryRuleKey == "transport"
		failoverErr.RetryableOnSameAccount = failoverErr.RetryRuleKey != "" && failoverErr.RetryRuleLimit > 0
	}
	return failoverErr
}

func (s *OpenAIGatewayService) tempUnscheduleOpenAITransportError(ctx context.Context, account *Account, safeErr string) {
	s.tempUnscheduleOpenAITransportErrorFor(ctx, account, safeErr, openAITransportErrorTempUnschedDuration)
}

func (s *OpenAIGatewayService) tempUnscheduleOpenAITransportErrorFor(ctx context.Context, account *Account, safeErr string, cooldown time.Duration) {
	if s == nil || account == nil {
		return
	}
	if account.IsPoolMode() {
		return
	}
	until := time.Now().Add(cooldown)
	reason := "upstream transport error (proxy/network): " + safeErr

	s.BlockAccountScheduling(account, until, "transport_error")

	log := logger.L().With(zap.String("component", "service.openai_gateway"))
	if s.accountRepo == nil {
		log.Warn(
			"openai.account_temp_unscheduled_transport_memory_only",
			zap.Int64("account_id", account.ID),
			zap.String("account_name", account.Name),
			zap.String("platform", account.Platform),
			zap.Time("until", until),
			zap.String("reason", reason),
		)
		return
	}

	bgCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), openAIAccountStateUpdateTimeout)
	defer cancel()
	if err := s.accountRepo.SetTempUnschedulable(bgCtx, account.ID, until, reason); err != nil {
		log.Warn(
			"openai.account_temp_unscheduled_transport_failed",
			zap.Int64("account_id", account.ID),
			zap.Error(err),
		)
		return
	}

	log.Warn(
		"openai.account_temp_unscheduled_transport",
		zap.Int64("account_id", account.ID),
		zap.String("account_name", account.Name),
		zap.String("platform", account.Platform),
		zap.Time("until", until),
		zap.String("reason", reason),
	)
}
