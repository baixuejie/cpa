package kiro

import (
	"encoding/json"
)

// EstimateAnthropicInputTokens mirrors kiro2api's local count_tokens fallback.
func EstimateAnthropicInputTokens(payload []byte) int64 {
	var req map[string]any
	if err := json.Unmarshal(payload, &req); err != nil {
		return maxInt64(1, int64((len(payload)+3)/4))
	}
	var total uint64
	total += countSystemTokens(req["system"])
	total += countMessagesTokens(req["messages"])
	total += countToolsTokens(req["tools"])
	return maxInt64(1, int64(total))
}

func countSystemTokens(value any) uint64 {
	switch v := value.(type) {
	case string:
		return countTextTokens(v)
	case []any:
		var total uint64
		for _, item := range v {
			if obj, ok := item.(map[string]any); ok {
				if text, _ := obj["text"].(string); text != "" {
					total += countTextTokens(text)
				}
			}
		}
		return total
	default:
		return 0
	}
}

func countMessagesTokens(value any) uint64 {
	messages, ok := value.([]any)
	if !ok {
		return 0
	}
	var total uint64
	for _, item := range messages {
		msg, ok := item.(map[string]any)
		if !ok {
			continue
		}
		switch content := msg["content"].(type) {
		case string:
			total += countTextTokens(content)
		case []any:
			for _, blockValue := range content {
				block, ok := blockValue.(map[string]any)
				if !ok {
					continue
				}
				if text, _ := block["text"].(string); text != "" {
					total += countTextTokens(text)
				}
			}
		}
	}
	return total
}

func countToolsTokens(value any) uint64 {
	tools, ok := value.([]any)
	if !ok {
		return 0
	}
	var total uint64
	for _, item := range tools {
		tool, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := tool["name"].(string); name != "" {
			total += countTextTokens(name)
		}
		if description, _ := tool["description"].(string); description != "" {
			total += countTextTokens(description)
		}
		if schema, ok := tool["input_schema"]; ok {
			if data, err := json.Marshal(schema); err == nil {
				total += countTextTokens(string(data))
			}
		}
	}
	return total
}

func countTextTokens(text string) uint64 {
	if text == "" {
		return 0
	}
	var units float64
	for _, r := range text {
		if isNonWesternChar(r) {
			units += 4
		} else {
			units++
		}
	}
	tokens := units / 4
	switch {
	case tokens < 100:
		return uint64(tokens * 1.5)
	case tokens < 200:
		return uint64(tokens * 1.3)
	case tokens < 300:
		return uint64(tokens * 1.25)
	case tokens < 800:
		return uint64(tokens * 1.2)
	default:
		return uint64(tokens)
	}
}

func isNonWesternChar(r rune) bool {
	return !((r >= '\u0000' && r <= '\u007F') ||
		(r >= '\u0080' && r <= '\u00FF') ||
		(r >= '\u0100' && r <= '\u024F') ||
		(r >= '\u1E00' && r <= '\u1EFF') ||
		(r >= '\u2C60' && r <= '\u2C7F') ||
		(r >= '\uA720' && r <= '\uA7FF') ||
		(r >= '\uAB30' && r <= '\uAB6F'))
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
