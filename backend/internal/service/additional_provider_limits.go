package service

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

type additionalProviderLimitRepository interface {
	SetAdditionalProviderModelRateLimit(context.Context, *Account, string, time.Time, string, []byte) error
}

func IsAdditionalProviderQuotaFailure(account *Account, failure *UpstreamFailoverError) bool {
	if failure == nil {
		return false
	}
	reason, _ := additionalProviderQuotaError(account, failure.StatusCode, failure.ResponseBody)
	return reason != ""
}

func setAdditionalProviderModelRateLimit(ctx context.Context, repo AccountRepository, account *Account, scope string, until time.Time, reason string, observed []byte) {
	if writer, ok := repo.(additionalProviderLimitRepository); ok {
		_ = writer.SetAdditionalProviderModelRateLimit(ctx, account, scope, until, reason, observed)
	}
}

func (s *RateLimitService) handleAdditionalProviderLimit(
	ctx context.Context, account *Account, status int, body []byte, requestedModels []string,
) bool {
	if s.accountRepo == nil {
		return false
	}
	reason, message := additionalProviderQuotaError(account, status, body)
	if reason == "" {
		return false
	}

	model := ""
	if len(requestedModels) != 0 {
		model = strings.TrimSpace(requestedModels[0])
	}
	now := time.Now()
	reset := now.Add(5 * time.Minute)
	scope := commandCodeWalletLimitKey
	if account.Platform == PlatformCline {
		scope = clineWalletKey(model)
		switch reason {
		case "cline_free_model_limit":
			scope = ""
			if strings.HasPrefix(strings.ToLower(model), "cline-free/") {
				scope = model
				if _, duration, found := strings.Cut(message, "try again in "); found {
					if delay := parseOpenCodeGoUsageLimitResetDuration("resets in " + duration); delay > 0 && delay <= 25*time.Hour {
						reset = now.Add(delay)
					}
				}
			}
		case "cline_credits_exhausted", "cline_spend_limit":
			if model == "" {
				scope = clineCreditsRateLimitKey
			}
		case "cline_pass_limit", "cline_pass_not_subscribed":
			if model == "" {
				scope = clinePassRateLimitKey
			}
		}
		if scope == clinePassRateLimitKey && reason == "cline_pass_limit" {
			window := "5h"
			if strings.Contains(message, "month") {
				window = "monthly"
			} else if strings.Contains(message, "week") {
				window = "weekly"
			}
			if at, err := parseSchedulingTime(valueAsString(account.Extra["cline_"+window+"_reset_at"])); err == nil && at.After(now) && at.Sub(now) <= 31*24*time.Hour {
				reset = at
			}
		}
	} else {
		switch reason {
		case "command_code_spend_limit":
			_, target, found := strings.Cut(message, "spending limit your organization set for ")
			if !found {
				target, found = strings.CutPrefix(message, "spending limit for ")
			}
			if found && target != "" && !strings.HasPrefix(target, "you") && model != "" {
				scope = model
			}
		case "command_code_window_limit":
			if purchased, ok := cnParseF64(account.Extra["command_code_purchased_credits"]); ok && purchased > 0 {
				return true
			}
		}
		if delay := parseOpenCodeGoUsageLimitResetDuration(message); delay > 0 && delay <= 31*24*time.Hour {
			if reason == "command_code_spend_limit" && scope == commandCodeWalletLimitKey && delay > time.Hour {
				delay = time.Hour
			}
			reset = now.Add(delay)
		}
	}
	if scope != "" {
		setAdditionalProviderModelRateLimit(ctx, s.accountRepo, account, scope, reset, reason, nil)
	}
	return true
}

func additionalProviderQuotaError(account *Account, status int, body []byte) (reason, message string) {
	if account == nil || account.Platform == PlatformOllamaCloud || !IsAdditionalAPIKeyProvider(account.Platform) || account.additionalProviderOfficialHost() == "" {
		return "", ""
	}
	switch status {
	case http.StatusBadRequest, http.StatusPaymentRequired, http.StatusForbidden, http.StatusTooManyRequests:
	default:
		return "", ""
	}

	if account.Platform == PlatformCline {
		for _, field := range []string{"error.code", "error.details.code"} {
			switch strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, field).String())) {
			case "insufficient_credits":
				return "cline_credits_exhausted", ""
			case "spend_limit_exceeded":
				return "cline_spend_limit", ""
			case "inference_cap_error":
				message = strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "error.message").String()))
				return "cline_pass_limit", message
			}
		}
		for _, field := range []string{"error.message", "error.details.message"} {
			message = strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, field).String()))
			switch {
			case strings.HasPrefix(message, "free limit reached on model"):
				return "cline_free_model_limit", message
			case strings.Contains(message, "not subscribed to required model plan"), strings.Contains(message, "organization accounts cannot use individual model inference subscriptions"):
				return "cline_pass_not_subscribed", message
			case strings.HasPrefix(message, "you have reached your ") && strings.Contains(message, "clinepass limit"):
				return "cline_pass_limit", message
			}
		}
		if status == http.StatusPaymentRequired {
			return "cline_credits_exhausted", ""
		}
		return "", ""
	}

	message = strings.ToLower(strings.TrimSpace(extractUpstreamErrorMessage(body)))
	reachedLimit := strings.HasPrefix(message, "you've reached ") || strings.HasPrefix(message, "you have reached ")
	switch {
	case strings.HasPrefix(message, "spending limit "), reachedLimit && strings.Contains(message, "spending limit"):
		return "command_code_spend_limit", message
	case strings.HasPrefix(message, "usage limit "), reachedLimit && strings.Contains(message, "usage limit"):
		return "command_code_window_limit", message
	case status == http.StatusPaymentRequired, strings.Contains(message, "insufficient credit"), strings.Contains(message, "out of credits"),
		strings.EqualFold(extractUpstreamErrorCode(body), "usage_exceeded"):
		return "command_code_credits_exhausted", message
	}
	return "", ""
}
