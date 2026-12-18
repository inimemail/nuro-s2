package service

import (
	"testing"

	"github.com/gin-gonic/gin"
)

func TestOpenAIVideoSSEUsageKeepsProgressAndHonorsTerminal(t *testing.T) {
	var usage OpenAIUsage
	(&OpenAIGatewayService{}).parseSSEUsageBytesWithType([]byte(`{"usage":{"input_tokens":12,"output_tokens":2}}`), "response.in_progress", &usage)
	if usage.InputTokens != 12 || usage.OutputTokens != 2 {
		t.Fatalf("progress usage = %+v", usage)
	}
	(&OpenAIGatewayService{}).parseSSEUsageBytesWithType([]byte(`{"response":{"usage":{"input_tokens":0,"output_tokens":0}}}`), "response.completed", &usage)
	if usage.InputTokens != 12 || usage.OutputTokens != 2 {
		t.Fatalf("zero terminal erased progressive usage = %+v", usage)
	}
	(&OpenAIGatewayService{}).parseSSEUsageBytesWithType([]byte(`{"response":{"usage":{"input_tokens":20,"output_tokens":4}}}`), "response.completed", &usage)
	if usage.InputTokens != 20 || usage.OutputTokens != 4 {
		t.Fatalf("terminal usage = %+v", usage)
	}
}

func TestOpenAIVideoSSEParserDoesNotTreatUnterminatedFrameAsUsage(t *testing.T) {
	frames := 0
	forEachOpenAISSEFrame("event: response.completed\ndata: {\"response\":{\"usage\":{\"input_tokens\":3}}}", func(string, []byte) { frames++ })
	if frames != 0 {
		t.Fatalf("unterminated SSE frame count = %d", frames)
	}
	forEachOpenAISSEFrame("event: response.completed\r\ndata: {\"response\":{\"usage\":{\"input_tokens\":3}}}\r\n\r\n", func(event string, body []byte) {
		frames++
		if event != "response.completed" || len(body) == 0 {
			t.Fatalf("event=%q data=%q", event, body)
		}
	})
	if frames != 1 {
		t.Fatalf("complete SSE frame count = %d", frames)
	}
}

func TestOpenAIVideoResponseRestoresClientInstructionsEcho(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(nil)
	rememberOpenAIResponsesInstructions(c, []byte(`{"instructions":"client instruction"}`))
	syncOpenAIResponsesInstructions(c, []byte(`{"instructions":"gateway-normalized instruction"}`))
	got := restoreOpenAIResponsesInstructionsEchoInResponse(c, []byte(`{"id":"resp_1","instructions":"gateway-normalized instruction"}`))
	if string(got) != `{"id":"resp_1","instructions":"client instruction"}` {
		t.Fatalf("restored response = %s", got)
	}
}

func TestOpenAIVideoTerminalUsagePrefersResponseSnapshot(t *testing.T) {
	svc := &OpenAIGatewayService{}
	for _, prefix := range []string{"", `"type":"response.completed",`} {
		frame := "event: response.completed\ndata: {" + prefix + `"usage":{"input_tokens":97},"response":{"usage":{"input_tokens":7,"output_tokens":2}}}` + "\n\n"
		raw, usage, ok := svc.extractAuthoritativeOpenAIVideoSSEUsage(frame)
		if !ok || usage.InputTokens != 7 || usage.OutputTokens != 2 || string(raw) != `{"input_tokens":7,"output_tokens":2}` {
			t.Errorf("inconsistent terminal usage: raw=%s parsed=%+v", raw, usage)
		}
	}
}
