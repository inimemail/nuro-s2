package service

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	openAIUpstreamClientErrorFallbackType    = "invalid_request_error"
	openAIUpstreamClientErrorFallbackMessage = "Upstream rejected the request"
)

// Only 400 is deterministic for the same request. Authentication, endpoint,
// billing and rate-limit failures remain gateway/account concerns.
func isOpenAIDeterministicClientError(statusCode int) bool {
	return statusCode == http.StatusBadRequest
}

// upstreamMsg has already passed the gateway's identity/error sanitizers.
func writeOpenAIUpstreamClientError(c *gin.Context, statusCode int, body []byte, upstreamMsg string) {
	payload := gin.H{"type": openAIUpstreamClientErrorFallbackType}
	if value := strings.TrimSpace(gjson.GetBytes(body, "error.type").String()); value != "" {
		payload["type"] = value
	}
	if value := strings.TrimSpace(extractUpstreamErrorCode(body)); value != "" {
		payload["code"] = value
	}
	if value := strings.TrimSpace(gjson.GetBytes(body, "error.param").String()); value != "" {
		payload["param"] = value
	}
	if upstreamMsg == "" {
		upstreamMsg = openAIUpstreamClientErrorFallbackMessage
	}
	payload["message"] = upstreamMsg
	c.JSON(statusCode, gin.H{"error": payload})
}

func isOpenAIStreamDeterministicClientErrorCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "invalid_request",
		"invalid_request_error",
		"bad_request_error",
		"invalid_argument",
		"invalid_value",
		"invalid_type",
		"invalid_prompt",
		"invalid_json_schema",
		"invalid_encrypted_content",
		"invalid_image",
		"invalid_image_format",
		"invalid_image_url",
		"invalid_base64_image",
		"invalid_file",
		"missing_required_parameter",
		"unknown_parameter",
		"unsupported_value",
		"unsupported_parameter",
		"context_length_exceeded",
		"context_too_large",
		"string_above_max_length",
		"integer_below_min_value",
		"array_above_max_length",
		"previous_response_not_found",
		"thinking_signature_invalid",
		"cyber_policy",
		"content_policy_violation":
		return true
	default:
		return false
	}
}

func isOpenAIStreamNonClientProviderCode(lowerCode string) bool {
	switch lowerCode {
	case "insufficient_quota",
		"billing_hard_limit_reached",
		"usage_limit_reached",
		"quota_exceeded",
		"rate_limit_exceeded",
		"rate_limit_error",
		"model_not_found",
		"model_not_available",
		"unsupported_model",
		"model_not_supported",
		"authentication_error",
		"permission_error",
		"permission_denied",
		"invalid_api_key",
		"token_expired",
		"token_revoked":
		return true
	default:
		return false
	}
}

func isOpenAIStreamGenericServerCodeOrType(lower string) bool {
	switch lower {
	case "server_error",
		"internal_server_error",
		"internal_error",
		"upstream_error",
		"service_unavailable",
		"overloaded_error",
		"api_error":
		return true
	default:
		return false
	}
}

func hasOpenAIStreamProviderOrAuthErrorMarker(combinedLower string) bool {
	if combinedLower == "" {
		return false
	}
	for _, marker := range []string{
		"insufficient_quota",
		"billing_hard_limit",
		"usage_limit",
		"quota_exceeded",
		"rate_limit",
		"model_not_found",
		"model not found",
		"model is not supported",
		"unknown model",
		"unknown provider for model",
		"unauthorized",
		"authentication",
		"invalid_api_key",
		"token_expired",
		"token expired",
		"token_revoked",
		"access denied",
		"forbidden",
		"permission_error",
		"permission_denied",
	} {
		if strings.Contains(combinedLower, marker) {
			return true
		}
	}
	return false
}

func hasOpenAIStreamTransientRetryMarker(combinedLower string) bool {
	if combinedLower == "" {
		return false
	}
	return strings.Contains(combinedLower, "temporary") ||
		strings.Contains(combinedLower, "try again") ||
		strings.Contains(combinedLower, "please retry")
}

const openAIParameterFailureKey = "openai.request_parameter_failure"

func OpenAIParameterFailure(c *gin.Context) bool {
	return c != nil && c.GetBool(openAIParameterFailureKey)
}

func isOpenAIStreamDeterministicClientError(payload []byte, message string) bool {
	if !gjson.ValidBytes(payload) || isOpenAITransientProcessingError(400, message, payload) || isOpenAIUpstreamCapacityShedEvent(payload) || openAIStreamFailureStatus(payload, message) == 429 {
		return false
	}
	root := gjson.ParseBytes(payload)
	confirmed := false
	for _, parent := range []gjson.Result{root, root.Get("response"), root.Get("error"), root.Get("response.error")} {
		for _, k := range []string{"status", "status_code", "http_status", "http_status_code"} {
			v := parent.Get(k)
			if !v.Exists() || v.Type == gjson.Null {
				continue
			}
			switch strings.TrimSpace(v.String()) {
			case "400", "failed", "error":
			default:
				return false
			}
		}
	}
	for _, prefix := range []string{"error.", "response.error.", ""} {
		code := strings.ToLower(strings.TrimSpace(root.Get(prefix + "code").String()))
		kind := ""
		if prefix != "" {
			kind = strings.ToLower(strings.TrimSpace(root.Get(prefix + "type").String()))
		}
		if isOpenAIStreamNonClientProviderCode(code) || isOpenAIStreamNonClientProviderCode(kind) || isOpenAIStreamGenericServerCodeOrType(code) || isOpenAIStreamGenericServerCodeOrType(kind) {
			return false
		}
		if code != "" && !isOpenAIStreamDeterministicClientErrorCode(code) {
			return false
		}
		combined := strings.ToLower(message + " " + root.Get(prefix+"message").String() + " " + code + " " + kind)
		if hasOpenAIStreamProviderOrAuthErrorMarker(combined) || hasOpenAIStreamTransientRetryMarker(combined) {
			return false
		}
		for _, marker := range []string{"capacity", "overload", "retry later", "timed out", "timeout", "temporarily", "rate limit", "quota", "invalid token", "token_invalidated", "billing", "service unavailable", "connection reset"} {
			if strings.Contains(combined, marker) {
				return false
			}
		}
		if isOpenAIStreamDeterministicClientErrorCode(code) || isOpenAIStreamDeterministicClientErrorCode(kind) {
			confirmed = true
		}
	}
	return confirmed
}

func markOpenAIParameterFailure(c *gin.Context, started bool) bool {
	c.Set(openAIParameterFailureKey, true)
	if started || c.Writer.Written() || IsResponseCommitted(c) {
		return false
	}
	MarkResponseCommitted(c)
	c.Header("Content-Type", "application/json; charset=utf-8")
	writeOpenAIUpstreamClientError(c, http.StatusBadRequest, nil, openAIUpstreamClientErrorFallbackMessage)
	return true
}
