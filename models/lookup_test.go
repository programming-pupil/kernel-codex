package models

import (
	"testing"
)

func entry(slug string, window int64) Info {
	return Info{Slug: slug, DisplayName: slug, ContextWindow: window, EffectiveContextWindowPercent: 95,
		TruncationPolicy: TruncationPolicy{Tokens, 10_000}}
}

// TestFind: a name finds the entry whose slug is its longest prefix, or,
// with one namespace in front, the entry for the rest; the entry keeps the
// name asked for. Codex's tests get_model_info_* (manager_tests.rs).
func TestFind(t *testing.T) {
	c := Catalog{Models: []Info{entry("gpt-x", 100), entry("gpt-x-mini", 50), entry("other", 10)}}
	for _, tc := range []struct {
		name   string
		window int64 // of the entry found; 0: none
	}{
		{"gpt-x", 100},
		{"gpt-x-2026-11-01", 100},     // a dated snapshot
		{"gpt-x-mini", 50},            // the longest prefix, not the first
		{"gpt-x-mini-2026-11-01", 50}, //
		{"custom/gpt-x-mini", 50},     // a namespace in front
		{"openai-codex/gpt-x", 100},   // a namespace with a -
		{"ns1/ns2/gpt-x", 0},          // two namespaces: no
		{"my gateway/gpt-x", 0},       // a space: not a namespace
		{"/gpt-x", 0},                 // an empty one
		{"gpt", 0},                    // a prefix of a slug is not enough
		{"GPT-X", 0},                  // case counts
		{"custom/gpt-x/extra", 0},     //
		{"unknown", 0},                //
		{"gpt-x-mini/2026-11-01", 50}, // a / after the slug is the rest of the name
		{"custom/gpt-x-2026-11-01", 100},
	} {
		m, ok := c.Find(tc.name)
		if ok != (tc.window > 0) || m.ContextWindow != tc.window {
			t.Errorf("Find(%q) = window %d, %v; want %d", tc.name, m.ContextWindow, ok, tc.window)
			continue
		}
		if ok && m.Slug != tc.name {
			t.Errorf("Find(%q).Slug = %q", tc.name, m.Slug)
		}
	}
	if c.Models[0].Slug != "gpt-x" {
		t.Errorf("Find changed the catalog: %q", c.Models[0].Slug)
	}
}

// TestLookupBundled: the built-in catalog, with the names a user may give.
func TestLookupBundled(t *testing.T) {
	c := BundledCatalog()
	for _, tc := range []struct {
		name   string
		origin Origin
		window int64
	}{
		{"gpt-6-luna", Bundled, 272_000},
		{"gpt-6-luna-2026-11-01", Bundled, 272_000},
		{"openai/gpt-6.2-sol", Bundled, 500_000},
		{"llama3.1:8b", Synthetic, 272_000},
	} {
		m := c.Lookup(tc.name, Bundled)
		if m.Slug != tc.name || m.Origin != tc.origin || m.ContextWindow != tc.window {
			t.Errorf("Lookup(%q) = %q, %v, window %d; want %v, %d", tc.name, m.Slug, m.Origin, m.ContextWindow,
				tc.origin, tc.window)
		}
	}
}

// TestFallback: a model no catalog knows gets Codex's fallback metadata,
// marked Synthetic.
func TestFallback(t *testing.T) {
	m := Catalog{}.Lookup("my-local-model", ExplicitConfig)
	if m.Origin != Synthetic || m.Slug != "my-local-model" {
		t.Fatalf("origin %v, slug %q", m.Origin, m.Slug)
	}
	if m.ResolvedContextWindow() != 272_000 || m.UsableContextWindow() != 258_400 || m.AutoCompactThreshold() != 244_800 {
		t.Errorf("window %d, usable %d, compact at %d", m.ResolvedContextWindow(), m.UsableContextWindow(), m.AutoCompactThreshold())
	}
	if m.TruncationPolicy != (TruncationPolicy{Bytes, 10_000}) {
		t.Errorf("truncation %+v, want 10000 bytes", m.TruncationPolicy)
	}
	if len(m.SupportedReasoningLevels) != 0 || m.DefaultReasoningLevel != "" {
		t.Errorf("efforts %v, default %q: want none", m.SupportedReasoningLevels, m.DefaultReasoningLevel)
	}
}
