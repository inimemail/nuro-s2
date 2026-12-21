package handler

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func (h *GatewayHandler) GeminiV1BetaInteractions(c *gin.Context) { h.geminiV1BetaRequest(c, true) }
func decodeInteractionRequest(body []byte) (string, bool, string, error) {
	invalid := errors.New("invalid interaction")
	if !gjson.ValidBytes(body) {
		return "", false, "", invalid
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() {
		return "", false, "", invalid
	}
	// Reject ambiguous routing fields before model rewrite or ownership lookup.
	var model, prev string
	var stream bool
	seen := map[string]bool{}
	valid := true
	root.ForEach(func(k, v gjson.Result) bool {
		key := k.Str
		if key == "previousInteractionId" {
			key = "previous_interaction_id"
		}
		switch key {
		case "model":
			model = strings.TrimSpace(v.Str)
			valid = v.Type == gjson.String && model == v.Str
		case "stream":
			stream = v.Bool()
			valid = v.Type == gjson.True || v.Type == gjson.False
		case "previous_interaction_id":
			prev = v.Str
			valid = v.Type == gjson.String && prev != "" && len(prev) <= 512 && strings.TrimSpace(prev) == prev
		default:
			return true
		}
		valid = valid && !seen[key]
		seen[key] = true
		return valid
	})
	if !valid || model == "" || !service.IsSafeGeminiModelPathSegment(model) {
		return "", false, "", invalid
	}
	return model, stream, prev, nil
}

func interactionSessionKey(key *service.APIKey, model, target, id string) string {
	return fmt.Sprintf("gemini:interaction:%x", sha256.Sum256([]byte(fmt.Sprintf("%d:%d:gemini:%q:%q:%q", key.ID, key.Group.ID, model, target, id))))
}
