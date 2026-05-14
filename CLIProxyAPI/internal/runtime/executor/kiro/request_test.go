package kiro

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestConvertAnthropicRequestToKiro(t *testing.T) {
	raw := []byte(`{
		"model":"claude-sonnet-4-20250514",
		"max_tokens":1024,
		"system":[{"type":"text","text":"You are concise."}],
		"messages":[
			{"role":"user","content":"Hello"},
			{"role":"assistant","content":[{"type":"text","text":"Hi"},{"type":"tool_use","id":"toolu_123","name":"Read","input":{"path":"README.md"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_123","content":"file contents"},{"type":"text","text":"Summarize it"}]}
		],
		"tools":[{"name":"Read","description":"Read a file","input_schema":{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}}],
		"metadata":{"user_id":"{\"session_id\":\"11111111-2222-3333-4444-555555555555\"}"}
	}`)

	result, err := ConvertAnthropicRequest(raw)
	if err != nil {
		t.Fatalf("ConvertAnthropicRequest() error = %v", err)
	}

	if result.Request.ConversationState.ConversationID != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("ConversationID = %q", result.Request.ConversationState.ConversationID)
	}
	current := result.Request.ConversationState.CurrentMessage.UserInputMessage
	if current.ModelID != "claude-sonnet-4.5" {
		t.Fatalf("current model = %q, want claude-sonnet-4.5", current.ModelID)
	}
	if !strings.Contains(current.Content, "Summarize it") {
		t.Fatalf("current content = %q, want final user text", current.Content)
	}
	if len(current.UserInputMessageContext.ToolResults) != 1 {
		t.Fatalf("tool results len = %d, want 1", len(current.UserInputMessageContext.ToolResults))
	}
	if got := current.UserInputMessageContext.ToolResults[0].Content; len(got) != 1 || got[0]["text"] != "file contents" {
		t.Fatalf("tool result content = %#v, want text block", got)
	}
	if len(current.UserInputMessageContext.Tools) != 1 {
		t.Fatalf("tools len = %d, want 1", len(current.UserInputMessageContext.Tools))
	}
	if len(result.Request.ConversationState.History) != 4 {
		t.Fatalf("history len = %d, want 4", len(result.Request.ConversationState.History))
	}
}

func TestInjectProfileARN(t *testing.T) {
	body := []byte(`{"conversationState":{"conversationId":"c1"}}`)
	out, err := InjectProfileARN(body, "arn:aws:test")
	if err != nil {
		t.Fatalf("InjectProfileARN() error = %v", err)
	}
	var value map[string]any
	if err := json.Unmarshal(out, &value); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if value["profileArn"] != "arn:aws:test" {
		t.Fatalf("profileArn = %v, want arn:aws:test", value["profileArn"])
	}
}

func TestLongToolNameShortening(t *testing.T) {
	longName := strings.Repeat("a", 80)
	raw := []byte(`{
		"model":"claude-sonnet-4-20250514",
		"messages":[{"role":"user","content":"hi"}],
		"tools":[{"name":"` + longName + `","description":"Long tool","input_schema":{"type":"object"}}]
	}`)

	result, err := ConvertAnthropicRequest(raw)
	if err != nil {
		t.Fatalf("ConvertAnthropicRequest() error = %v", err)
	}
	tool := result.Request.ConversationState.CurrentMessage.UserInputMessage.UserInputMessageContext.Tools[0]
	if len(tool.ToolSpecification.Name) > 63 {
		t.Fatalf("short tool name len = %d, want <= 63", len(tool.ToolSpecification.Name))
	}
	if result.ToolNameMap[tool.ToolSpecification.Name] != longName {
		t.Fatalf("tool map missing original long name")
	}
}

func TestToolResultSerializesAsKiroContentBlocks(t *testing.T) {
	raw := []byte(`{
		"model":"claude-sonnet-4-20250514",
		"messages":[
			{"role":"user","content":"Read it"},
			{"role":"assistant","content":[{"type":"tool_use","id":"toolu_123","name":"Read","input":{"path":"README.md"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_123","content":"file contents","is_error":true}]}
		],
		"tools":[{"name":"Read","description":"Read a file","input_schema":{"type":"object"}}]
	}`)

	result, err := ConvertAnthropicRequest(raw)
	if err != nil {
		t.Fatalf("ConvertAnthropicRequest() error = %v", err)
	}
	body, err := json.Marshal(result.Request)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	jsonBody := string(body)
	if !strings.Contains(jsonBody, `"content":[{"text":"file contents"}]`) {
		t.Fatalf("tool result content should serialize as Kiro blocks, got %s", jsonBody)
	}
	if !strings.Contains(jsonBody, `"isError":true`) {
		t.Fatalf("error tool result should include isError=true, got %s", jsonBody)
	}
}

func TestRemoveAllOrphanedToolUsesOmitsToolUsesField(t *testing.T) {
	raw := []byte(`{
		"model":"claude-sonnet-4-20250514",
		"messages":[
			{"role":"user","content":"Read it"},
			{"role":"assistant","content":[{"type":"tool_use","id":"toolu_orphan","name":"Read","input":{"path":"README.md"}}]},
			{"role":"user","content":"Never mind"}
		],
		"tools":[{"name":"Read","description":"Read a file","input_schema":{"type":"object"}}]
	}`)

	result, err := ConvertAnthropicRequest(raw)
	if err != nil {
		t.Fatalf("ConvertAnthropicRequest() error = %v", err)
	}
	body, err := json.Marshal(result.Request)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	if strings.Contains(string(body), `"toolUses"`) {
		t.Fatalf("orphaned toolUses should be omitted after removal, got %s", body)
	}
}

func TestDuplicateCurrentToolResultIsFiltered(t *testing.T) {
	raw := []byte(`{
		"model":"claude-sonnet-4-20250514",
		"messages":[
			{"role":"user","content":"Read it"},
			{"role":"assistant","content":[{"type":"tool_use","id":"toolu_123","name":"Read","input":{"path":"README.md"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_123","content":"first result"}]},
			{"role":"assistant","content":"Done"},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_123","content":"duplicate result"},{"type":"text","text":"continue"}]}
		],
		"tools":[{"name":"Read","description":"Read a file","input_schema":{"type":"object"}}]
	}`)

	result, err := ConvertAnthropicRequest(raw)
	if err != nil {
		t.Fatalf("ConvertAnthropicRequest() error = %v", err)
	}
	current := result.Request.ConversationState.CurrentMessage.UserInputMessage
	if got := len(current.UserInputMessageContext.ToolResults); got != 0 {
		t.Fatalf("current duplicate tool results len = %d, want 0", got)
	}
	body, err := json.Marshal(result.Request)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	if strings.Contains(string(body), "duplicate result") {
		t.Fatalf("duplicate current tool result should be filtered, got %s", body)
	}
}

func TestHistoryConsecutiveUsersAreMergedAndClosed(t *testing.T) {
	raw := []byte(`{
		"model":"claude-sonnet-4-20250514",
		"messages":[
			{"role":"user","content":"first"},
			{"role":"user","content":"second"},
			{"role":"user","content":"current"}
		]
	}`)

	result, err := ConvertAnthropicRequest(raw)
	if err != nil {
		t.Fatalf("ConvertAnthropicRequest() error = %v", err)
	}
	history := result.Request.ConversationState.History
	if len(history) != 2 {
		t.Fatalf("history len = %d, want merged user plus OK assistant", len(history))
	}
	if history[0].UserInputMessage == nil || history[0].UserInputMessage.Content != "first\nsecond" {
		t.Fatalf("merged user history = %#v", history[0].UserInputMessage)
	}
	if history[1].AssistantResponseMessage == nil || history[1].AssistantResponseMessage.Content != "OK" {
		t.Fatalf("closing assistant history = %#v", history[1].AssistantResponseMessage)
	}
}

func TestHistoryConsecutiveAssistantsAreMerged(t *testing.T) {
	raw := []byte(`{
		"model":"claude-sonnet-4-20250514",
		"messages":[
			{"role":"user","content":"first"},
			{"role":"assistant","content":"one"},
			{"role":"assistant","content":"two"},
			{"role":"user","content":"current"}
		]
	}`)

	result, err := ConvertAnthropicRequest(raw)
	if err != nil {
		t.Fatalf("ConvertAnthropicRequest() error = %v", err)
	}
	history := result.Request.ConversationState.History
	if len(history) != 2 {
		t.Fatalf("history len = %d, want user plus merged assistant", len(history))
	}
	if history[1].AssistantResponseMessage == nil || history[1].AssistantResponseMessage.Content != "one\n\ntwo" {
		t.Fatalf("merged assistant history = %#v", history[1].AssistantResponseMessage)
	}
	body, err := json.Marshal(result.Request)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	if strings.Contains(string(body), `"toolUses"`) {
		t.Fatalf("assistant without tools should omit toolUses, got %s", body)
	}
}

func TestThinkingModelInjectsThinkingPrefix(t *testing.T) {
	raw := []byte(`{
		"model":"claude-sonnet-4-5-thinking",
		"messages":[{"role":"user","content":"think"}]
	}`)

	result, err := ConvertAnthropicRequest(raw)
	if err != nil {
		t.Fatalf("ConvertAnthropicRequest() error = %v", err)
	}
	if !result.ThinkingEnabled {
		t.Fatalf("ThinkingEnabled = false, want true")
	}
	history := result.Request.ConversationState.History
	if len(history) < 2 || history[0].UserInputMessage == nil {
		t.Fatalf("thinking prefix history missing: %#v", history)
	}
	if !strings.Contains(history[0].UserInputMessage.Content, "<thinking_mode>enabled</thinking_mode>") {
		t.Fatalf("thinking prefix missing from system history: %q", history[0].UserInputMessage.Content)
	}
}

func TestThinkingHintInjectsThinkingPrefixWhenPayloadModelWasResolved(t *testing.T) {
	raw := []byte(`{
		"model":"claude-sonnet-4.5",
		"messages":[{"role":"user","content":"think"}]
	}`)

	result, err := ConvertAnthropicRequestWithThinkingHint(raw, true)
	if err != nil {
		t.Fatalf("ConvertAnthropicRequestWithThinkingHint() error = %v", err)
	}
	if !result.ThinkingEnabled {
		t.Fatalf("ThinkingEnabled = false, want true")
	}
	history := result.Request.ConversationState.History
	if len(history) < 2 || history[0].UserInputMessage == nil {
		t.Fatalf("thinking prefix history missing: %#v", history)
	}
	if !strings.Contains(history[0].UserInputMessage.Content, "<thinking_mode>enabled</thinking_mode>") {
		t.Fatalf("thinking prefix missing from system history: %q", history[0].UserInputMessage.Content)
	}
}

func TestThinkingDisabledDoesNotInjectThinkingPrefix(t *testing.T) {
	raw := []byte(`{
		"model":"claude-sonnet-4.5",
		"thinking":{"type":"disabled"},
		"messages":[{"role":"user","content":"plain"}]
	}`)

	result, err := ConvertAnthropicRequest(raw)
	if err != nil {
		t.Fatalf("ConvertAnthropicRequest() error = %v", err)
	}
	if result.ThinkingEnabled {
		t.Fatalf("ThinkingEnabled = true, want false")
	}
	if len(result.Request.ConversationState.History) != 0 {
		t.Fatalf("history should not include thinking system injection: %#v", result.Request.ConversationState.History)
	}
}

func TestAssistantThinkingHistoryIsEncodedForKiro(t *testing.T) {
	raw := []byte(`{
		"model":"claude-sonnet-4-5-thinking",
		"messages":[
			{"role":"user","content":"first"},
			{"role":"assistant","content":[{"type":"thinking","thinking":"plan"},{"type":"text","text":"answer"}]},
			{"role":"user","content":"next"}
		]
	}`)

	result, err := ConvertAnthropicRequest(raw)
	if err != nil {
		t.Fatalf("ConvertAnthropicRequest() error = %v", err)
	}
	body, err := json.Marshal(result.Request)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	if !strings.Contains(string(body), `\u003cthinking\u003eplan\u003c/thinking\u003e\n\nanswer`) {
		t.Fatalf("assistant thinking history should be encoded for Kiro, got %s", body)
	}
}
