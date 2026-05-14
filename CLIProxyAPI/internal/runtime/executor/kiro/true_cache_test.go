package kiro

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestTrueCacheKeyIgnoresVolatileIDs(t *testing.T) {
	left := []byte(`{"conversationState":{"conversationId":"a","agentContinuationId":"x","currentMessage":{"userInputMessage":{"content":"hello","modelId":"claude-sonnet-4.6","userInputMessageContext":{"toolResults":[{"toolUseId":"random-a","content":"same"}]}}},"history":[{"assistantResponseMessage":{"toolUses":[{"toolUseId":"random-a","name":"Read","input":{"path":"README.md"}}]}}]}}`)
	right := []byte(`{"conversationState":{"conversationId":"b","agentContinuationId":"y","currentMessage":{"userInputMessage":{"content":"hello","modelId":"claude-sonnet-4.6","userInputMessageContext":{"toolResults":[{"toolUseId":"random-b","content":"same"}]}}},"history":[{"assistantResponseMessage":{"toolUses":[{"toolUseId":"random-b","name":"Read","input":{"path":"README.md"}}]}}]}}`)

	leftKey, err := TrueCacheKey(left)
	if err != nil {
		t.Fatalf("TrueCacheKey(left) error = %v", err)
	}
	rightKey, err := TrueCacheKey(right)
	if err != nil {
		t.Fatalf("TrueCacheKey(right) error = %v", err)
	}
	if leftKey != rightKey {
		t.Fatalf("keys differ: %s != %s", leftKey, rightKey)
	}
}

func TestTrueCacheRoundTrip(t *testing.T) {
	cache := NewTrueCache(filepath.Join(t.TempDir(), "cache"), time.Hour, 1024*1024)
	value := json.RawMessage(`{"id":"msg_old","content":[{"type":"tool_use","id":"toolu_old","name":"Read","input":{}}],"usage":{"input_tokens":10}}`)

	if err := cache.Put("abc", value); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	got, ok := cache.Get("abc")
	if !ok {
		t.Fatalf("Get() ok = false, want true")
	}
	if string(got) != string(value) {
		t.Fatalf("Get() = %s, want %s", got, value)
	}
}

func TestRefreshCachedAnthropicIDs(t *testing.T) {
	in := []byte(`{"id":"msg_old","content":[{"type":"tool_use","id":"toolu_old","name":"Read","input":{}}]}`)
	out := RefreshCachedAnthropicIDs(in)
	if string(out) == string(in) {
		t.Fatalf("RefreshCachedAnthropicIDs() did not change IDs")
	}
	var value map[string]any
	if err := json.Unmarshal(out, &value); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if value["id"] == "msg_old" {
		t.Fatalf("message id was not refreshed")
	}
}

func TestTrueCacheEligibleToolChoice(t *testing.T) {
	if !TrueCacheEligible([]byte(`{"tool_choice":{"type":"auto"}}`)) {
		t.Fatalf("auto tool_choice should be eligible")
	}
	if TrueCacheEligible([]byte(`{"tool_choice":{"type":"tool","name":"Read"}}`)) {
		t.Fatalf("forced tool_choice should bypass")
	}
}
