package config

import (
	"strings"
	"testing"
)

// TestAdditionalInstructionsLayers: of two layers of requirements the higher
// one's are told, all of them and nothing of the lower one's; "" there takes
// back what the lower one says. Codex's the same
// (top_level_values_use_toml_priority, config/src/requirements_layers).
// Lesson 82.
func TestAdditionalInstructionsLayers(t *testing.T) {
	r := &Requirements{Layers: []Layer{
		{Kind: System, Path: "/etc/kcodex/requirements.toml", Values: map[string]any{"additional_developer_instructions": "不改生产库。"}},
		{Kind: Cloud, Path: "https://config.example/v1", Values: map[string]any{}},
	}}
	for _, tt := range []struct{ set, want any }{{nil, "不改生产库。"}, {"不连外网。", "不连外网。"}, {"", ""}} {
		if tt.set != nil {
			r.Layers[1].Values["additional_developer_instructions"] = tt.set
		}
		rules, err := r.Rules()
		if err != nil {
			t.Fatal(err)
		}
		if rules.AdditionalDeveloperInstructions != tt.want {
			t.Errorf("above says %v: %q, want %q", tt.set, rules.AdditionalDeveloperInstructions, tt.want)
		}
	}
	r.Layers[1].Values["additional_developer_instructions"] = strings.Repeat("a", 40_000)
	if _, err := r.Rules(); err == nil || !strings.Contains(err.Error(), "additional_developer_instructions ("+r.Layers[1].Name()+") exceeds") {
		t.Errorf("too long: %v", err)
	}
}
