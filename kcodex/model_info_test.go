package kcodex

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// TestModelInfo: the Agent finds its model in the built-in catalog, or in
// the one Config.Catalog gives, and nowhere else; Config.ModelOverrides
// change what it finds; a model no catalog knows runs, with the fallback
// entry.
func TestModelInfo(t *testing.T) {
	local := models.Catalog{Models: []models.Info{{Slug: "local", ContextWindow: 32_000,
		EffectiveContextWindowPercent: 95, TruncationPolicy: models.TruncationPolicy{Mode: models.Bytes, Limit: 10_000}}}}
	for _, tc := range []struct {
		name    string
		cfg     Config
		origin  models.Origin
		window  int64
		display string
	}{
		{"bundled", Config{ModelName: "gpt-6-luna"}, models.Bundled, 272_000, "GPT-6-Luna"},
		{"a dated name", Config{ModelName: "gpt-6-luna-2026-11-01"}, models.Bundled, 272_000, "GPT-6-Luna"},
		{"overrides", Config{ModelName: "gpt-6-luna", ModelOverrides: models.Overrides{ContextWindow: 1_000_000}},
			models.Bundled, 872_000, "GPT-6-Luna"},
		{"unknown", Config{ModelName: "llama3.1:8b"}, models.Synthetic, 272_000, "llama3.1:8b"},
		{"its catalog", Config{ModelName: "local", Catalog: &local}, models.ExplicitConfig, 32_000, ""},
		{"not in its catalog", Config{ModelName: "gpt-6-luna", Catalog: &local}, models.Synthetic, 272_000, "gpt-6-luna"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.cfg.Model = modeltest.New(t)
			a, err := New(tc.cfg)
			if err != nil {
				t.Fatal(err)
			}
			m := a.Model()
			if m.Slug != tc.cfg.ModelName || m.Origin != tc.origin || m.ContextWindow != tc.window || m.DisplayName != tc.display {
				t.Errorf("%q from %v, window %d, %q; want from %v, window %d, %q", m.Slug, m.Origin, m.ContextWindow,
					m.DisplayName, tc.origin, tc.window, tc.display)
			}
		})
	}
}
