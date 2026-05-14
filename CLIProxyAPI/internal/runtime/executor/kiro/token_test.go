package kiro

import "testing"

func TestEstimateAnthropicInputTokensSimpleHi(t *testing.T) {
	payload := []byte(`{"model":"claude-sonnet-4-20250514","messages":[{"role":"user","content":"hi"}]}`)
	if got := EstimateAnthropicInputTokens(payload); got != 1 {
		t.Fatalf("EstimateAnthropicInputTokens() = %d, want 1", got)
	}
}

func TestEstimateAnthropicInputTokensCountsSystemMessagesAndTools(t *testing.T) {
	payload := []byte(`{
		"model":"claude-sonnet-4-20250514",
		"system":[{"type":"text","text":"` + repeat("system context ", 20) + `"}],
		"messages":[{"role":"user","content":[{"type":"text","text":"` + repeat("hello ", 20) + `"}]}],
		"tools":[{"name":"Read","description":"` + repeat("read files ", 10) + `","input_schema":{"type":"object","properties":{"file":{"type":"string"}}}}]
	}`)
	got := EstimateAnthropicInputTokens(payload)
	if got <= 1 {
		t.Fatalf("EstimateAnthropicInputTokens() = %d, want > 1", got)
	}
}

func TestEstimateAnthropicInputTokensCountsChineseMoreHeavily(t *testing.T) {
	en := EstimateAnthropicInputTokens([]byte(`{"messages":[{"role":"user","content":"hello"}]}`))
	zh := EstimateAnthropicInputTokens([]byte(`{"messages":[{"role":"user","content":"你好世界你好世界"}]}`))
	if zh <= en {
		t.Fatalf("Chinese estimate = %d, English estimate = %d, want Chinese larger", zh, en)
	}
}
