package antigravity

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeminiToolFailureSeparatesResult(t *testing.T) {
	for _, gemini := range []bool{true, false} {
		parts, _, err := buildParts([]byte(`[{"type":"tool_result","tool_use_id":"ref","is_error":true,"content":"operation failed"}]`), map[string]string{"ref": "lookup"}, gemini)
		require.NoError(t, err)
		require.Len(t, parts, 1)
		resp := parts[0].FunctionResponse
		require.Equal(t, "ref", resp.ID)
		require.Len(t, resp.Response, 1)
		if gemini {
			require.Contains(t, resp.Response, "error")
		} else {
			require.Contains(t, resp.Response, "result")
		}
	}
}
