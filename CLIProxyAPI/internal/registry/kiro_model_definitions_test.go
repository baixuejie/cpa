package registry

import "testing"

func TestGetKiroModelsIncludesExpectedClaudeFamily(t *testing.T) {
	models := GetKiroModels()
	want := []string{
		"claude-sonnet-4.5",
		"claude-sonnet-4.6",
		"claude-opus-4.5",
		"claude-opus-4.6",
		"claude-opus-4.7",
		"claude-haiku-4.5",
	}

	seen := make(map[string]*ModelInfo, len(models))
	for _, model := range models {
		seen[model.ID] = model
	}

	for _, id := range want {
		model := seen[id]
		if model == nil {
			t.Fatalf("GetKiroModels() missing %s", id)
		}
		if model.Type != "claude" {
			t.Fatalf("model %s Type = %q, want claude", id, model.Type)
		}
		if model.OwnedBy != "kiro" {
			t.Fatalf("model %s OwnedBy = %q, want kiro", id, model.OwnedBy)
		}
	}
}

func TestGetStaticModelDefinitionsByChannelKiro(t *testing.T) {
	models := GetStaticModelDefinitionsByChannel("kiro")
	if len(models) == 0 {
		t.Fatalf("GetStaticModelDefinitionsByChannel(kiro) returned no models")
	}
	if models[0].OwnedBy != "kiro" {
		t.Fatalf("first Kiro model OwnedBy = %q, want kiro", models[0].OwnedBy)
	}
}
