package kiro

import (
	"path/filepath"
	"testing"
)

func TestInputCacheRepeatedPrefixCountsSavings(t *testing.T) {
	cache := NewInputCache(filepath.Join(t.TempDir(), "input"), 300, 3600)
	raw := []byte(`{
		"model":"claude-sonnet-4-20250514",
		"system":[{"type":"text","text":"` + repeat("system context ", 80) + `"}],
		"messages":[
			{"role":"user","content":"` + repeat("shared project context ", 120) + `"},
			{"role":"user","content":"current question"}
		],
		"tools":[{"name":"Read","description":"` + repeat("read files ", 50) + `","input_schema":{"type":"object"}}]
	}`)

	first := cache.AnalyzeAndStoreAt(raw, 10_000, 1_000)
	if first.SavedInputTokens != 0 {
		t.Fatalf("first SavedInputTokens = %d, want 0", first.SavedInputTokens)
	}
	second := cache.AnalyzeAndStoreAt(raw, 10_000, 1_060)
	if second.SavedInputTokens <= 0 {
		t.Fatalf("second SavedInputTokens = %d, want > 0", second.SavedInputTokens)
	}
	if second.EstimatedBillableInputTokens != 10_000-second.SavedInputTokens {
		t.Fatalf("EstimatedBillableInputTokens = %d", second.EstimatedBillableInputTokens)
	}
}

func TestInputCacheSavingsCap(t *testing.T) {
	cache := NewInputCache(filepath.Join(t.TempDir(), "input"), 300, 3600)
	raw := []byte(`{"messages":[{"role":"user","content":"` + repeat("very long reusable context ", 5000) + `"}]}`)

	_ = cache.AnalyzeAndStoreAt(raw, 100_000, 2_000)
	report := cache.AnalyzeAndStoreAt(raw, 100_000, 2_010)
	if report.SavedInputTokens > 90_000 {
		t.Fatalf("SavedInputTokens = %d, want <= 90000", report.SavedInputTokens)
	}
}

func repeat(s string, n int) string {
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}
