package models

import (
	"slices"
	"testing"
)

// TestParams pins what a request sends for models of the built-in
// catalog, from what the user set: the model's default for what is not
// set, aliases resolved, what the model does not take left out.
func TestParams(t *testing.T) {
	c := BundledCatalog()
	tests := []struct {
		name  string
		model string
		r     Requested
		want  Params
	}{
		{"nothing set: the model's defaults, no summary",
			"gpt-6-luna", Requested{}, Params{Effort: "medium", Verbosity: "low"}},
		{"another model, other defaults",
			"gpt-6.2-sol", Requested{}, Params{Effort: "low", Verbosity: "low"}},
		{"what is set wins",
			"gpt-6-luna", Requested{Effort: "high", Summary: "auto", Verbosity: "high", ServiceTier: "priority"},
			Params{Effort: "high", Summary: "auto", Verbosity: "high", ServiceTier: "priority"}},
		{"summary none: not sent", "gpt-6-luna", Requested{Summary: "none"}, Params{Effort: "medium", Verbosity: "low"}},
		{"fast is priority", "gpt-6-luna", Requested{ServiceTier: "fast"}, Params{Effort: "medium", Verbosity: "low", ServiceTier: "priority"}},
		{"default is no tier", "gpt-6-luna", Requested{ServiceTier: "default"}, Params{Effort: "medium", Verbosity: "low"}},
		{"flex goes, listed or not", "gpt-daybreak-blue-latest", Requested{ServiceTier: "flex"}, Params{Effort: "low", Verbosity: "low", ServiceTier: "flex"}},
		{"a tier not listed: left out", "gpt-daybreak-blue-latest", Requested{ServiceTier: "priority"}, Params{Effort: "low", Verbosity: "low"}},
		{"ultra: the multi-agent effort", "gpt-6.2-sol", Requested{Effort: "ultra"}, Params{Effort: "xhigh", Verbosity: "low"}},
		{"ultra: max, with no multi-agent effort", "gpt-6-luna", Requested{Effort: "ultra"}, Params{Effort: "max", Verbosity: "low"}},
		{"ultra: the highest, with no max", "gpt-5.5", Requested{Effort: "ultra"}, Params{Effort: "xhigh", Verbosity: "low"}},
		{"persistent is disabled", "gpt-6-luna", Requested{Effort: "persistent"}, Params{Effort: "disabled", Verbosity: "low"}},
		{"an effort not listed goes as it is", "gpt-5.5", Requested{Effort: "max"}, Params{Effort: "max", Verbosity: "low"}},
		{"a model no catalog knows: a summary, no effort",
			"my-model", Requested{}, Params{Summary: "auto"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := c.Lookup(tt.model, Bundled)
			if got := m.Params(tt.r); got != tt.want {
				t.Errorf("%s %+v:\n got %+v\nwant %+v", tt.model, tt.r, got, tt.want)
			}
		})
	}
}

// TestParamsNoVerbosity: a model that does not take a verbosity gets none,
// the user's included, and Warnings says it was left out.
func TestParamsNoVerbosity(t *testing.T) {
	m := Fallback("my-model")
	r := Requested{Verbosity: "high", ServiceTier: "priority"}
	if p := m.Params(r); p.Verbosity != "" || p.ServiceTier != "" {
		t.Errorf("Params %+v: want no verbosity and no tier", p)
	}
	want := []string{
		"model_verbosity is set but ignored as the model does not support verbosity: my-model",
		"Configured service tier `priority` is not advertised as supported for model `my-model` and will be omitted from requests.",
	}
	if got := m.Warnings(r); !slices.Equal(got, want) {
		t.Errorf("Warnings:\n got %q\nwant %q", got, want)
	}
	if got := m.Warnings(Requested{ServiceTier: "default"}); got != nil {
		t.Errorf("default is no tier, nothing to warn of: %q", got)
	}
}

// TestCatalogParamsFields: the built-in catalog has what Params reads.
func TestCatalogParamsFields(t *testing.T) {
	c := BundledCatalog()
	luna, sol := c.Lookup("gpt-6-luna", Bundled), c.Lookup("gpt-6.2-sol", Bundled)
	if luna.SupportsReasoningEffortUpdates || !sol.SupportsReasoningEffortUpdates {
		t.Errorf("effort updates: gpt-6-luna %v, gpt-6.2-sol %v; want false, true",
			luna.SupportsReasoningEffortUpdates, sol.SupportsReasoningEffortUpdates)
	}
	if len(luna.ServiceTiers) != 1 || luna.ServiceTiers[0].ID != "priority" || luna.ServiceTiers[0].Name != "Fast" {
		t.Errorf("gpt-6-luna's tiers: %+v", luna.ServiceTiers)
	}
	if sol.MultiAgentReasoningEffort != "xhigh" {
		t.Errorf("gpt-6.2-sol's multi-agent effort %q, want xhigh", sol.MultiAgentReasoningEffort)
	}
}
