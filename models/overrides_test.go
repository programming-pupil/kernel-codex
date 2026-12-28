package models

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOverrides: the window is held to the entry's max; the truncation
// limit keeps the entry's mode, 4 bytes a token where it counts bytes.
// Codex's model_context_window_override_clamps_to_max_context_window,
// get_model_info_applies_long_context_override_to_bundled_gpt_5_6_models,
// offline_model_info_with_tool_output_override.
func TestOverrides(t *testing.T) {
	luna := BundledCatalog().Lookup("gpt-6-luna", Bundled)
	if got := (Overrides{}).Apply(luna); got.ContextWindow != 272_000 || got.TruncationPolicy.Limit != 10_000 {
		t.Errorf("no overrides changed the entry: %+v", got)
	}
	m := Overrides{ContextWindow: 1_000_000}.Apply(luna)
	if m.ContextWindow != 872_000 {
		t.Errorf("window %d, want 872000: held to the max", m.ContextWindow)
	}
	m = Overrides{ContextWindow: 128_000, AutoCompactTokenLimit: 200_000, ToolOutputTokenLimit: 123}.Apply(luna)
	if m.ContextWindow != 128_000 || m.UsableContextWindow() != 121_600 {
		t.Errorf("window %d, usable %d", m.ContextWindow, m.UsableContextWindow())
	}
	if m.AutoCompactTokenLimit != 200_000 || m.AutoCompactThreshold() != 115_200 {
		t.Errorf("auto compact %d, at %d; want 200000, held to 115200 (90%% of 128000)", m.AutoCompactTokenLimit, m.AutoCompactThreshold())
	}
	if m.TruncationPolicy != (TruncationPolicy{Tokens, 123}) {
		t.Errorf("truncation %+v", m.TruncationPolicy)
	}

	// A model with no max: the window asked for, whatever it is. A model
	// that counts bytes: 4 a token.
	unknown := Overrides{ContextWindow: 1_000_000, ToolOutputTokenLimit: 123}.Apply(Fallback("x"))
	if unknown.ContextWindow != 272_000 {
		t.Errorf("fallback window %d: its max is 272000", unknown.ContextWindow)
	}
	nomax := Overrides{ContextWindow: 1_000_000}.Apply(Info{ContextWindow: 8000})
	if nomax.ContextWindow != 1_000_000 {
		t.Errorf("window %d with no max", nomax.ContextWindow)
	}
	if unknown.TruncationPolicy != (TruncationPolicy{Bytes, 492}) {
		t.Errorf("fallback truncation %+v, want 492 bytes", unknown.TruncationPolicy)
	}
}

// TestReadCatalog: the file the config names must be there, be a catalog
// and hold one model at least.
func TestReadCatalog(t *testing.T) {
	dir := t.TempDir()
	file := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := file("good.json", `{"models": [`+strings.Replace(entryJSON(`, "context_window": 32000, "base_instructions": "你是本机的编程助手。"`),
		`"slug": "m"`, `"slug": "local"`, 1)+`]}`)
	c, err := ReadCatalog(good)
	if err != nil || len(c.Models) != 1 || c.Lookup("local", ExplicitConfig).Origin != ExplicitConfig {
		t.Fatalf("%v, %+v", err, c)
	}
	// Nothing of the built-in catalog is left.
	if m := c.Lookup("gpt-6-luna", ExplicitConfig); m.Origin != Synthetic {
		t.Errorf("gpt-6-luna from a catalog without it: %v", m.Origin)
	}
	for _, tc := range []struct{ file, want string }{
		{filepath.Join(dir, "none.json"), "no such file"},
		{file("empty.json", `{"models": []}`), "one model at least"},
		{file("bad.json", `{"models": [`), "unexpected end of JSON"},
		{file("old.json", `[{"slug": "m"}]`), "cannot unmarshal array"},
		{file("mute.json", `{"models": [`+entryJSON(`, "base_instructions": ""`)+`, `+strings.Replace(entryJSON(""), `"m"`, `"n"`, 1)+`]}`),
			"model `n` is missing both `base_instructions` and `model_messages.instructions_template`"}, // Lesson 78
	} {
		if _, err := ReadCatalog(tc.file); err == nil || !strings.Contains(err.Error(), tc.want) ||
			!strings.HasPrefix(err.Error(), "model_catalog_json") {
			t.Errorf("%s: %v, want %q", filepath.Base(tc.file), err, tc.want)
		}
	}
}
