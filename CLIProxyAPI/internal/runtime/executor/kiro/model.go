package kiro

import "strings"

func MapModel(model string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(lower, "sonnet"):
		if strings.Contains(lower, "4-6") || strings.Contains(lower, "4.6") {
			return "claude-sonnet-4.6", true
		}
		return "claude-sonnet-4.5", true
	case strings.Contains(lower, "opus"):
		if strings.Contains(lower, "4-5") || strings.Contains(lower, "4.5") {
			return "claude-opus-4.5", true
		}
		if strings.Contains(lower, "4-7") || strings.Contains(lower, "4.7") {
			return "claude-opus-4.7", true
		}
		return "claude-opus-4.6", true
	case strings.Contains(lower, "haiku"):
		return "claude-haiku-4.5", true
	default:
		return "", false
	}
}
