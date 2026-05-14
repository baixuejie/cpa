package kiro

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFramesToAnthropicMessageText(t *testing.T) {
	frames := []EventFrame{
		{Headers: map[string]string{":message-type": "event", ":event-type": "assistantResponseEvent"}, Payload: []byte(`{"content":"hello "}`)},
		{Headers: map[string]string{":message-type": "event", ":event-type": "assistantResponseEvent"}, Payload: []byte(`{"content":"world"}`)},
	}
	payload, err := FramesToAnthropicMessage(frames, "claude-sonnet-4-20250514", nil, false)
	if err != nil {
		t.Fatalf("FramesToAnthropicMessage() error = %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if got["stop_reason"] != "end_turn" {
		t.Fatalf("stop_reason = %v", got["stop_reason"])
	}
	if !strings.Contains(string(payload), "hello world") {
		t.Fatalf("payload missing text: %s", payload)
	}
}

func TestFramesToAnthropicMessageToolUse(t *testing.T) {
	frames := []EventFrame{
		{Headers: map[string]string{":message-type": "event", ":event-type": "toolUseEvent"}, Payload: []byte(`{"name":"Bash","toolUseId":"toolu_1","input":"{\"command\":\"pwd\"}","stop":true}`)},
	}
	payload, err := FramesToAnthropicMessage(frames, "claude-sonnet-4-20250514", nil, false)
	if err != nil {
		t.Fatalf("FramesToAnthropicMessage() error = %v", err)
	}
	if !strings.Contains(string(payload), `"stop_reason":"tool_use"`) {
		t.Fatalf("payload missing tool_use stop: %s", payload)
	}
	if !strings.Contains(string(payload), `"command":"pwd"`) {
		t.Fatalf("payload missing parsed tool input: %s", payload)
	}
}

func TestFramesToAnthropicMessageIgnoresIncompleteToolUse(t *testing.T) {
	frames := []EventFrame{
		{Headers: map[string]string{":message-type": "event", ":event-type": "toolUseEvent"}, Payload: []byte(`{"name":"Bash","toolUseId":"toolu_1","input":"{\"command\"","stop":false}`)},
	}
	if _, err := FramesToAnthropicMessage(frames, "claude-sonnet-4-20250514", nil, false); err == nil {
		t.Fatalf("FramesToAnthropicMessage() error is nil, want empty-content error")
	}
}

func TestFramesToAnthropicMessageCombinesPartialToolUseUntilStop(t *testing.T) {
	frames := []EventFrame{
		{Headers: map[string]string{":message-type": "event", ":event-type": "toolUseEvent"}, Payload: []byte(`{"name":"Bash","toolUseId":"toolu_1","input":"{\"command\"","stop":false}`)},
		{Headers: map[string]string{":message-type": "event", ":event-type": "toolUseEvent"}, Payload: []byte(`{"name":"Bash","toolUseId":"toolu_1","input":":\"pwd\"}","stop":true}`)},
	}
	payload, err := FramesToAnthropicMessage(frames, "claude-sonnet-4-20250514", nil, false)
	if err != nil {
		t.Fatalf("FramesToAnthropicMessage() error = %v", err)
	}
	if !strings.Contains(string(payload), `"type":"tool_use"`) {
		t.Fatalf("complete tool use should be emitted: %s", payload)
	}
	if !strings.Contains(string(payload), `"command":"pwd"`) {
		t.Fatalf("partial tool input should be combined and parsed: %s", payload)
	}
}

func TestConvertKiroUpstreamResponseEventStream(t *testing.T) {
	data := append(testEventFrame(t, "assistantResponseEvent", []byte(`{"content":"hello"}`)), testEventFrame(t, "assistantResponseEvent", []byte(`{"content":" world"}`))...)
	payload, converted, err := ConvertKiroUpstreamResponse(data, "claude-sonnet-4-20250514", nil, false)
	if err != nil {
		t.Fatalf("ConvertKiroUpstreamResponse() error = %v", err)
	}
	if !converted {
		t.Fatalf("converted = false, want true")
	}
	if !strings.Contains(string(payload), "hello world") {
		t.Fatalf("payload missing converted content: %s", payload)
	}
}

func TestFramesToAnthropicMessageRestoresToolName(t *testing.T) {
	frames := []EventFrame{
		{Headers: map[string]string{":message-type": "event", ":event-type": "toolUseEvent"}, Payload: []byte(`{"name":"short_name","toolUseId":"toolu_1","input":"{}","stop":true}`)},
	}
	payload, err := FramesToAnthropicMessage(frames, "claude-sonnet-4-20250514", map[string]string{"short_name": "very_long_original_tool_name"}, false)
	if err != nil {
		t.Fatalf("FramesToAnthropicMessage() error = %v", err)
	}
	if !strings.Contains(string(payload), `"name":"very_long_original_tool_name"`) {
		t.Fatalf("payload missing restored tool name: %s", payload)
	}
}

func TestFramesToAnthropicMessageExtractsThinkingWhenEnabled(t *testing.T) {
	frames := []EventFrame{
		{Headers: map[string]string{":message-type": "event", ":event-type": "assistantResponseEvent"}, Payload: []byte(`{"content":"<thinking>\nplan</thinking>\n\nanswer"}`)},
	}
	payload, err := FramesToAnthropicMessage(frames, "claude-sonnet-4-5-thinking", nil, true)
	if err != nil {
		t.Fatalf("FramesToAnthropicMessage() error = %v", err)
	}
	if !strings.Contains(string(payload), `"type":"thinking"`) || !strings.Contains(string(payload), `"thinking":"plan"`) {
		t.Fatalf("payload missing thinking block: %s", payload)
	}
	if !strings.Contains(string(payload), `"type":"text"`) || !strings.Contains(string(payload), `"text":"answer"`) {
		t.Fatalf("payload missing remaining text block: %s", payload)
	}
}

func TestFramesToAnthropicMessageDoesNotExtractThinkingWhenDisabled(t *testing.T) {
	frames := []EventFrame{
		{Headers: map[string]string{":message-type": "event", ":event-type": "assistantResponseEvent"}, Payload: []byte(`{"content":"<thinking>plan</thinking>\n\nanswer"}`)},
	}
	payload, err := FramesToAnthropicMessage(frames, "claude-sonnet-4-5", nil, false)
	if err != nil {
		t.Fatalf("FramesToAnthropicMessage() error = %v", err)
	}
	if strings.Contains(string(payload), `"type":"thinking"`) {
		t.Fatalf("thinking should not be emitted as a thinking block when disabled: %s", payload)
	}
	if strings.Contains(string(payload), "<thinking>") || strings.Contains(string(payload), "</thinking>") {
		t.Fatalf("thinking tags should be filtered when disabled: %s", payload)
	}
	if !strings.Contains(string(payload), `"text":"answer"`) {
		t.Fatalf("payload missing remaining text: %s", payload)
	}
}

func TestSSEConverterFiltersThinkingTagsWhenDisabled(t *testing.T) {
	converter := NewSSEConverter("claude-sonnet-4-5", nil, false)
	var chunks [][]byte
	chunks = append(chunks, mustProcessKiroFrame(t, converter, mustKiroTextFrame(t, "<thin"))...)
	chunks = append(chunks, mustProcessKiroFrame(t, converter, mustKiroTextFrame(t, "king>plan</thinking>\n\nanswer"))...)
	chunks = append(chunks, converter.FinalChunks()...)
	joined := strings.Join(bytesToStrings(chunks), "")
	if strings.Contains(joined, "<thinking>") || strings.Contains(joined, "</thinking>") || strings.Contains(joined, "plan") {
		t.Fatalf("SSE should filter thinking payload when disabled: %s", joined)
	}
	if !strings.Contains(joined, `"text":"answer"`) {
		t.Fatalf("SSE missing answer text: %s", joined)
	}
	if strings.Contains(joined, `"type":"thinking_delta"`) {
		t.Fatalf("SSE should not emit thinking deltas when disabled: %s", joined)
	}
}

func TestAnthropicMessageToSSE(t *testing.T) {
	payload := []byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude","content":[{"type":"text","text":"hello"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`)
	chunks := AnthropicMessageToSSE(payload)
	if len(chunks) == 0 {
		t.Fatalf("chunks length = 0")
	}
	joined := string([]byte(strings.Join(bytesToStrings(chunks), "")))
	if !strings.Contains(joined, "event: message_start") || !strings.Contains(joined, "event: message_stop") {
		t.Fatalf("SSE missing expected events: %s", joined)
	}
}

func TestAnthropicMessageToSSEEmitsThinkingDelta(t *testing.T) {
	payload := []byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude","content":[{"type":"thinking","thinking":"plan"},{"type":"text","text":"answer"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`)
	chunks := AnthropicMessageToSSE(payload)
	joined := string([]byte(strings.Join(bytesToStrings(chunks), "")))
	if !strings.Contains(joined, `"content_block":{"thinking":"","type":"thinking"}`) && !strings.Contains(joined, `"content_block":{"type":"thinking","thinking":""}`) {
		t.Fatalf("SSE missing thinking block start: %s", joined)
	}
	if !strings.Contains(joined, `"delta":{"thinking":"plan","type":"thinking_delta"}`) && !strings.Contains(joined, `"delta":{"type":"thinking_delta","thinking":"plan"}`) {
		t.Fatalf("SSE missing thinking delta: %s", joined)
	}
}

func TestAnthropicMessageToSSEEmitsToolUseInputDelta(t *testing.T) {
	payload := []byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"pwd"}}],"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":3}}`)
	chunks := AnthropicMessageToSSE(payload)
	joined := string([]byte(strings.Join(bytesToStrings(chunks), "")))
	if !strings.Contains(joined, `"content_block":{"id":"toolu_1","input":{},"name":"Bash","type":"tool_use"}`) && !strings.Contains(joined, `"content_block":{"type":"tool_use","id":"toolu_1","name":"Bash","input":{}}`) {
		t.Fatalf("SSE missing tool_use block start: %s", joined)
	}
	if !strings.Contains(joined, `"type":"input_json_delta"`) || !strings.Contains(joined, `\"command\":\"pwd\"`) {
		t.Fatalf("SSE missing tool input delta: %s", joined)
	}
	if strings.Contains(joined, `event: message_delta
data: {"delta":{"stop_reason":"tool_use","stop_sequence":null},"type":"message_delta","usage":{"input_tokens":1`) {
		t.Fatalf("message_delta usage should not repeat input_tokens: %s", joined)
	}
}

func bytesToStrings(chunks [][]byte) []string {
	out := make([]string, 0, len(chunks))
	for _, chunk := range chunks {
		out = append(out, string(chunk))
	}
	return out
}

func mustKiroTextFrame(t *testing.T, text string) EventFrame {
	t.Helper()
	payload, err := json.Marshal(map[string]string{"content": text})
	if err != nil {
		t.Fatalf("marshal text frame: %v", err)
	}
	return EventFrame{Headers: map[string]string{":message-type": "event", ":event-type": "assistantResponseEvent"}, Payload: payload}
}

func mustProcessKiroFrame(t *testing.T, converter *SSEConverter, frame EventFrame) [][]byte {
	t.Helper()
	chunks, err := converter.ProcessFrame(frame)
	if err != nil {
		t.Fatalf("ProcessFrame() error = %v", err)
	}
	return chunks
}
