package models

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestBundled holds the built-in catalog to Codex's (v0.172): the models,
// in order, and what gpt-6-luna says.
func TestBundled(t *testing.T) {
	c := BundledCatalog()
	var slugs []string
	for _, m := range c.Models {
		slugs = append(slugs, m.Slug)
	}
	want := []string{"gpt-6.2-sol", "gpt-6.2-astra", "gpt-6-astra", "gpt-6.1-sol", "gpt-6.1-terra",
		"gpt-6-sol", "gpt-6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna",
		"gpt-daybreak-blue-latest", "gpt-daybreak-red-latest", "gpt-5.5", "codex-auto-review"}
	if !slices.Equal(slugs, want) {
		t.Fatalf("models = %q\nwant     %q", slugs, want)
	}
	i := slices.Index(slugs, "gpt-6-luna")
	luna := c.Models[i]
	if luna.ContextWindow != 272_000 || luna.MaxContextWindow != 872_000 {
		t.Errorf("window = %d, max %d; want 272000, 872000", luna.ContextWindow, luna.MaxContextWindow)
	}
	if luna.TruncationPolicy != (TruncationPolicy{Tokens, 10_000}) {
		t.Errorf("truncation = %+v", luna.TruncationPolicy)
	}
	var efforts []string
	for _, l := range luna.SupportedReasoningLevels {
		efforts = append(efforts, l.Effort)
	}
	if luna.DefaultReasoningLevel != "medium" || !slices.Equal(efforts, []string{"low", "medium", "high", "xhigh", "max"}) {
		t.Errorf("effort = %q of %q", luna.DefaultReasoningLevel, efforts)
	}
	if luna.ShellType != ShellUnifiedExec || luna.ApplyPatchToolType != "freeform" || !luna.UseResponsesLite {
		t.Errorf("shell %q, apply_patch %q, lite %v", luna.ShellType, luna.ApplyPatchToolType, luna.UseResponsesLite)
	}
	// Codex's catalog leaves these out: they take their defaults.
	if luna.EffectiveContextWindowPercent != 95 || luna.AutoCompactTokenLimit != 0 {
		t.Errorf("percent %d, auto compact %d; want 95, 0", luna.EffectiveContextWindowPercent, luna.AutoCompactTokenLimit)
	}
	if got := luna.UsableContextWindow(); got != 258_400 {
		t.Errorf("usable window = %d, want 258400 (95%% of 272000)", got)
	}
	if got := luna.AutoCompactThreshold(); got != 244_800 {
		t.Errorf("auto compact at %d, want 244800 (90%% of 272000)", got)
	}
}

// TestBundledIsACopy: what a caller does to its catalog does not reach the
// next caller's.
func TestBundledIsACopy(t *testing.T) {
	c := BundledCatalog()
	c.Models[0].Slug = "changed"
	c.Models[0].InputModalities[0] = "changed"
	if d := BundledCatalog(); d.Models[0].Slug == "changed" || d.Models[0].InputModalities[0] == "changed" {
		t.Fatal("BundledCatalog returned the catalog itself")
	}
}

// TestBundledHasOnlyWhatKcodexReads: models.json has no field Info does
// not read. gen.go keeps the rest out; a field added to Info shows up
// once models.json is made again (go generate).
func TestBundledHasOnlyWhatKcodexReads(t *testing.T) {
	var f struct {
		Models []map[string]json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(bundledJSON, &f); err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	typ := reflect.TypeOf(Info{})
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		known[name] = true
	}
	for _, m := range f.Models {
		for k := range m {
			if !known[k] {
				t.Errorf("models.json has %s, which Info does not read", k)
			}
		}
	}
}

// TestParseDefaults: a field an entry leaves out has Codex's default, not
// Go's zero value; a field kcodex does not read is let through; the older
// names of the shell type are read as the new one.
func TestParseDefaults(t *testing.T) {
	c, err := ParseCatalog([]byte(`{"models": [{
		"slug": "local-model",
		"display_name": "Local Model",
		"visibility": "list",
		"priority": 1,
		"supported_in_api": true,
		"supported_reasoning_levels": [],
		"support_verbosity": false,
		"shell_type": "shell_command",
		"truncation_policy": {"mode": "bytes", "limit": 10000},
		"context_window": 32000,
		"some_field_of_a_later_release": {"x": 1}
	}]}`))
	if err != nil {
		t.Fatal(err)
	}
	m := c.Models[0]
	if m.EffectiveContextWindowPercent != 95 || !m.SupportsReasoningSummaryParameter ||
		!slices.Equal(m.InputModalities, []string{"text", "image"}) {
		t.Errorf("defaults: percent %d, summary parameter %v, input %q", m.EffectiveContextWindowPercent,
			m.SupportsReasoningSummaryParameter, m.InputModalities)
	}
	if m.ShellType != ShellUnifiedExec {
		t.Errorf("shell type %q", m.ShellType)
	}
	if got := m.UsableContextWindow(); got != 30_400 {
		t.Errorf("usable window = %d, want 30400", got)
	}

	// What an entry says wins over the defaults: none of the input, none
	// of the window kept back.
	c, err = ParseCatalog([]byte(`{"models": [` + entryJSON(`, "input_modalities": ["text"],
		"effective_context_window_percent": 100, "max_context_window": 1000`) + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	m = c.Models[0]
	if !slices.Equal(m.InputModalities, []string{"text"}) || m.UsableContextWindow() != 1000 {
		t.Errorf("input %q, usable window %d; want [text], 1000 (no context_window: the max)", m.InputModalities, m.UsableContextWindow())
	}
}

// entryJSON is an entry with each field an entry must have, and more
// after them.
func entryJSON(more string) string {
	return `{"slug": "m", "display_name": "M", "visibility": "list", "priority": 1, "supported_in_api": true,
		"supported_reasoning_levels": [], "support_verbosity": false, "shell_type": "shell_command",
		"truncation_policy": {"mode": "tokens", "limit": 1}` + more + `}`
}

// TestParseErrors: an entry must have the fields with no default, and say
// how to truncate in a way kcodex knows.
func TestParseErrors(t *testing.T) {
	edit := func(old, new string) string {
		return `{"models": [` + strings.Replace(entryJSON(""), old, new, 1) + `]}`
	}
	without := func(field string) string {
		e := entryJSON("")
		i := strings.Index(e, `"`+field+`"`)
		j := i + strings.Index(e[i:], ",") + 1
		return `{"models": [` + e[:i] + strings.TrimLeft(e[j:], " \n\t") + `]}`
	}
	for _, tc := range []struct{ json, want string }{
		{without("slug"), "models[0]: no slug"},
		{without("display_name"), "m: no display_name"},
		{without("shell_type"), "m: no shell_type"},
		{edit(`"slug": "m"`, `"slug": ""`), "models[0]: no slug"},
		{edit(`"mode": "tokens", "limit": 1`, `"mode": "lines", "limit": 1`), `mode is "lines"`},
		{edit(`"mode": "tokens", "limit": 1`, `"mode": "bytes"`), "m: truncation_policy: no limit"},
		{`{"models": [{"slug": 1}]}`, "cannot unmarshal number"},
	} {
		if _, err := ParseCatalog([]byte(tc.json)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.json, err, tc.want)
		}
	}
}

// TestAutoCompactThreshold: the entry's limit, but 90% of the window at
// most.
func TestAutoCompactThreshold(t *testing.T) {
	for _, tc := range []struct {
		window, limit, want int64
	}{
		{100_000, 0, 90_000},      // no limit: 90% of the window
		{100_000, 50_000, 50_000}, // a limit under 90%
		{100_000, 95_000, 90_000}, // one over it
		{0, 50_000, 50_000},       // no window: the limit
		{0, 0, 0},                 // neither: never
	} {
		m := Info{ContextWindow: tc.window, AutoCompactTokenLimit: tc.limit, EffectiveContextWindowPercent: 95}
		if got := m.AutoCompactThreshold(); got != tc.want {
			t.Errorf("window %d, limit %d: %d, want %d", tc.window, tc.limit, got, tc.want)
		}
	}
}

// TestToolMode: an entry says how its model gets its tools; one that does
// not, or says it in a way this kcodex does not know, says nothing. All of
// Codex's own but one say exec alone. Lesson 71.
func TestToolMode(t *testing.T) {
	for more, want := range map[string]string{
		``: "", `, "tool_mode": null`: "", `, "tool_mode": "direct"`: ToolModeDirect, `, "tool_mode": "code_mode"`: ToolModeCodeMode,
		`, "tool_mode": "code_mode_only"`: ToolModeCodeModeOnly, `, "tool_mode": "of a later release"`: "",
	} {
		c, err := ParseCatalog([]byte(`{"models": [` + entryJSON(more) + `]}`))
		if err != nil {
			t.Fatal(err)
		}
		if got := c.Models[0].ToolMode; got != want {
			t.Errorf("%s: %q, want %q", more, got, want)
		}
	}
	var not []string
	for _, m := range BundledCatalog().Models {
		if m.ToolMode != ToolModeCodeModeOnly {
			not = append(not, m.Slug+" "+m.ToolMode)
		}
	}
	if !slices.Equal(not, []string{"gpt-5.5 "}) {
		t.Errorf("not code_mode_only: %q", not)
	}
}
