package config

import (
	"flag"
	"io"
	"reflect"
	"strings"
	"testing"
)

// TestParseOverride: the value is TOML when it can be, a string when not;
// only the first "=" cuts; the key is cut at every dot.
func TestParseOverride(t *testing.T) {
	for _, tt := range []struct {
		in   string
		path []string
		want any
	}{
		{`model="gpt-6.2-sol"`, []string{"model"}, "gpt-6.2-sol"},
		{`model=gpt-6.2-sol`, []string{"model"}, "gpt-6.2-sol"}, // not TOML: a string
		{`model='o3'`, []string{"model"}, "o3"},
		{`model_reasoning_effort = high`, []string{"model_reasoning_effort"}, "high"},
		{`project_root_markers=[".git", ".hg"]`, []string{"project_root_markers"}, []any{".git", ".hg"}},
		{`tui.notifications.sound=false`, []string{"tui", "notifications", "sound"}, false},
		{`n=3`, []string{"n"}, int64(3)},
		{`url=https://example.com/v1?a=b`, []string{"url"}, "https://example.com/v1?a=b"},
		{`projects."/src/v1.2".trust_level=trusted`, []string{"projects", `"/src/v1`, `2"`, "trust_level"}, "trusted"},
	} {
		got, err := ParseOverride(tt.in)
		if err != nil {
			t.Errorf("ParseOverride(%q): %v", tt.in, err)
			continue
		}
		if !reflect.DeepEqual(got.Path, tt.path) || !reflect.DeepEqual(got.Value, tt.want) {
			t.Errorf("ParseOverride(%q) = %q %#v, want %q %#v", tt.in, got.Path, got.Value, tt.path, tt.want)
		}
	}
	for _, in := range []string{"model", "=x", "a..b=1", ".a=1"} {
		if _, err := ParseOverride(in); err == nil {
			t.Errorf("ParseOverride(%q): no error", in)
		}
	}
}

// TestFlagsLayer: one -c after another, a later one wins; a value on the
// way to a deeper key becomes a table.
func TestFlagsLayer(t *testing.T) {
	var ovs Overrides
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Var(&ovs, "c", "")
	if err := fs.Parse([]string{"-c", "model=a", "-c", "a=1", "-c", "model=b", "-c", "a.b=2"}); err != nil {
		t.Fatal(err)
	}
	got := FlagsLayer(ovs)
	want := parse(t, "model = \"b\"\n[a]\nb = 2\n")
	if got.Kind != Flags || !reflect.DeepEqual(got.Values, want) {
		t.Errorf("FlagsLayer = %+v, want %v", got, want)
	}
	if s, want := ovs.String(), `model="a" a=1 model="b" a.b=2`; s != want {
		t.Errorf("String() = %s, want %s", s, want)
	}
	err := fs.Parse([]string{"-c", "model"})
	if err == nil || !strings.Contains(err.Error(), `invalid value "model" for flag -c: want key=value`) {
		t.Errorf("-c model: %v", err)
	}
}
