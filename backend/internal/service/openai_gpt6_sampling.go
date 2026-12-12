package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// normalizeGPT6ResponsesSampling operates on the final upstream request.
// mode and effort are independent; effort=none permits sampling.
func normalizeGPT6ResponsesSampling(body []byte) ([]byte, error) {
	model := gjson.GetBytes(body, "model").String()
	effort := strings.TrimSpace(gjson.GetBytes(body, "reasoning.effort").String())
	if effort == "" {
		effort = strings.TrimSpace(gjson.GetBytes(body, "reasoning_effort").String())
	}
	if effort == "" {
		effort = strings.TrimSpace(gjson.GetBytes(body, "output_config.effort").String())
	}
	if strings.EqualFold(strings.TrimSpace(gjson.GetBytes(body, "thinking.type").String()), "disabled") {
		effort = "none"
	}
	if err := openai.ValidateGPT62ModelRequest(model, effort); err != nil {
		return nil, err
	}
	if err := openai.ValidateGPT63ModelRequest(model, effort); err != nil {
		return nil, err
	}
	if err := openai.ValidateGPT61TerraModelRequest(model, effort); err != nil {
		return nil, err
	}
	if openai.IsGPT61SolModelSpelling(model) {
		if err := openai.ValidateGPT61SolModelRequest(model, effort); err != nil {
			return nil, err
		}
	}
	if openai.GPT63ModelID(model) == "" && openai.GPT62ModelID(model) == "" && !openai.IsGPT6SolOrLunaModelSpelling(model) && !openai.IsGPT61SolModelSpelling(model) && !openai.IsGPT61TerraModelSpelling(model) || ((openai.IsGPT6SolOrLunaModelSpelling(model) || openai.IsGPT61TerraModelSpelling(model)) && strings.EqualFold(effort, "none")) {
		return body, nil
	}
	return stripOpenAIReasoningSampling(body)
}

func stripOpenAIReasoningSampling(body []byte) ([]byte, error) {
	out := body
	for _, key := range []string{"temperature", "top_p", "top_logprobs", "logprobs"} {
		if !gjson.GetBytes(out, key).Exists() {
			continue
		}
		var err error
		out, err = sjson.DeleteBytes(out, key)
		if err != nil {
			return nil, fmt.Errorf("normalize GPT-6 sampling: %w", err)
		}
	}
	if includes := gjson.GetBytes(out, "include"); includes.IsArray() {
		items := includes.Array()
		for i := len(items) - 1; i >= 0; i-- {
			if items[i].String() != "message.output_text.logprobs" {
				continue
			}
			var err error
			out, err = sjson.DeleteBytes(out, fmt.Sprintf("include.%d", i))
			if err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func normalizeGPT63ResponsesRequest(body []byte, model string) ([]byte, error) {
	if openai.GPT63ModelID(model) == "" {
		return body, nil
	}
	if err := validateGPT61SolRequestBody(body, model); err != nil {
		return body, err
	}
	if _, effort := latestGPT63ConfigurationEffort(body); effort != "" {
		if err := openai.ValidateGPT63ReasoningEffort(model, effort); err != nil {
			return body, &gpt63RequestError{err: err}
		}
	}
	return stripOpenAIReasoningSampling(body)
}

func prepareGPT63UpstreamRequest(ctx context.Context, account *Account, model string, body []byte) ([]byte, error) {
	if account == nil || !account.IsOpenAI() || openai.GPT63ModelID(model) == "" {
		return body, nil
	}
	maxEffort, action := "", ""
	if ctx != nil {
		if policy, ok := ctx.Value(openAIReasoningEffortPolicyContextKey{}).(openAIReasoningEffortPolicy); ok {
			maxEffort, action = policy.maxEffort, policy.overLimit
		} else if group, _ := ctx.Value(ctxkey.Group).(*Group); group != nil {
			maxEffort, action = group.MaxReasoningEffort, group.MaxReasoningEffortOverLimit
		}
	}
	normalized, err := normalizeGPT63ResponsesRequest(body, model)
	if err != nil {
		if IsGPT63RequestError(err) {
			return body, err
		}
		return body, &gpt63RequestError{err: err}
	}
	// Client-scoped mappings have already run. After mapping the model, enforce
	// the ceiling again without applying those mappings a second time.
	capped, _, err := applyOpenAIReasoningEffortPolicyWithModel(normalized, model, maxEffort, nil, action)
	if err != nil {
		return body, &gpt63RequestError{err: err}
	}
	return capped, nil
}

type gpt63RequestError struct{ err error }

func (e *gpt63RequestError) Error() string { return e.err.Error() }
func (e *gpt63RequestError) Unwrap() error { return e.err }

// IsGPT63RequestError identifies a local validation failure before forwarding.
func IsGPT63RequestError(err error) bool {
	var requestErr *gpt63RequestError
	return errors.As(err, &requestErr)
}

func writeGPT63RequestError(c *gin.Context, err error) {
	var requestErr *gpt63RequestError
	if !errors.As(err, &requestErr) || c == nil || c.Writer == nil {
		return
	}
	status, kind := http.StatusBadRequest, "invalid_request_error"
	var denied *ReasoningEffortOverLimitError
	if errors.As(err, &denied) {
		status, kind = http.StatusForbidden, "permission_error"
		MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
	}
	StopOpenAICompactSSEKeepaliveCommitted(c)
	writeOpenAIErrorJSON(c, status, gin.H{"error": gin.H{"type": kind, "message": requestErr.Error()}})
}
