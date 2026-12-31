package service

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const invalidPromptCategory = "openai_safety:invalid_prompt"

func invalidPromptWarning(payload []byte) bool {
	root := gjson.ParseBytes(payload)
	objects := [3]gjson.Result{root.Get("error"), root.Get("response.error")}
	if root.Get("type").String() == "error" {
		objects[2] = root
	}
	for _, obj := range objects {
		if !obj.IsObject() || obj.Get("code").String() != "invalid_prompt" {
			continue
		}
		message := obj.Get("message")
		if message.Type != gjson.String {
			continue
		}
		msg := strings.ToLower(message.String())
		for _, phrase := range []string{"flagged as potentially violating", "usage policy violation", "violating our usage policies", "violates our usage policies", "limited access to this content for safety reasons", "flagged by our safety system", "blocked by our safety system", "rejected by our safety system", "content policy violation", "violates our safety policy"} {
			if strings.Contains(msg, phrase) {
				return true
			}
		}
	}
	return false
}

const refusalActionKey = "moderation.refusal_action"

// Use structured error metadata only. Never retain prompts, upstream text or credentials.
func observeUpstreamRefusal(c *gin.Context, a *Account, model string, payload []byte) {
	if c == nil || a == nil || len(payload) == 0 || !gjson.ValidBytes(payload) {
		return
	}
	claude := a.Platform == PlatformAnthropic || strings.HasPrefix(strings.ToLower(strings.TrimPrefix(model, "models/")), "claude-")
	action := ""
	for _, path := range []string{"error.code", "error.type", "response.error.code", "response.error.type", "incomplete_details.reason", "response.incomplete_details.reason", "stop_reason", "delta.stop_reason"} {
		switch strings.ToLower(gjson.GetBytes(payload, path).String()) {
		case "safeguard", "safeguards", "claude_safeguard":
			if claude {
				action = "claude_safeguard"
			}
		case "content_policy_violation", "content_filter", "moderation_blocked", "safety_violation":
			if action == "" {
				action = "safety_refusal"
			}
		case "refusal":
			if claude && action == "" {
				action = "safety_refusal"
			}
		}
	}
	if claude {
		msg := strings.ToLower(gjson.GetBytes(payload, "error.message").String())
		if strings.Contains(msg, "triggered cyber-related safeguards") || strings.Contains(msg, "triggered bio-related safeguards") || strings.Contains(msg, "safeguards flagged this") {
			action = "claude_safeguard"
		}
	}
	if action == "" && a.IsOpenAI() && invalidPromptWarning(payload) {
		action = invalidPromptCategory
	}
	if action != "" && (action == "claude_safeguard" || c.GetString(refusalActionKey) == "" || c.GetString(refusalActionKey) == invalidPromptCategory) {
		c.Set(refusalActionKey, action)
	}
}

// Called once at request completion, after any duplicate error observers.
func (s *ContentModerationService) RecordUpstreamRefusal(c *gin.Context, input ContentModerationCheckInput, limit int) {
	if s == nil || s.asyncQueueReady == nil || c == nil || limit <= 0 {
		return
	}
	action := c.GetString(refusalActionKey)
	if GetOpsCyberPolicy(c) != nil {
		action = "cyber_policy"
	}
	switch action {
	case "cyber_policy", "claude_safeguard", "safety_refusal", invalidPromptCategory:
	default:
		return
	}
	input.Body = nil
	if s.enqueueTask(contentModerationTask{input: input, refusalAction: action, enqueuedAt: time.Now()}, limit) {
		s.asyncEnqueued.Add(1)
	} else {
		s.asyncDropped.Add(1)
	}
}
