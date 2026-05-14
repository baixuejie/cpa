package kiro

import "testing"

func TestMapModel(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "sonnet 4.6 dash", in: "claude-sonnet-4-6-20260401", want: "claude-sonnet-4.6"},
		{name: "sonnet default", in: "claude-sonnet-4-20250514", want: "claude-sonnet-4.5"},
		{name: "opus 4.5", in: "claude-opus-4.5", want: "claude-opus-4.5"},
		{name: "opus 4.7", in: "claude-opus-4-7", want: "claude-opus-4.7"},
		{name: "opus default", in: "claude-opus-4-20250514", want: "claude-opus-4.6"},
		{name: "haiku", in: "claude-haiku-4-5-20251001", want: "claude-haiku-4.5"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := MapModel(tt.in)
			if !ok {
				t.Fatalf("MapModel(%q) ok = false, want true", tt.in)
			}
			if got != tt.want {
				t.Fatalf("MapModel(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestMapModelUnsupported(t *testing.T) {
	if got, ok := MapModel("gpt-5"); ok || got != "" {
		t.Fatalf("MapModel(gpt-5) = %q, %v; want unsupported", got, ok)
	}
}
