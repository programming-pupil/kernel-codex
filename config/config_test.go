package config

import (
	"reflect"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

// parse is a layer's values, from TOML.
func parse(t *testing.T, s string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := toml.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// TestMerge: tables merge key by key at any depth; any other value, an
// array too, replaces the one below it.
func TestMerge(t *testing.T) {
	user := parse(t, `
model = "gpt-6-luna"
model_reasoning_effort = "medium"
project_root_markers = [".git", ".hg"]

[tui]
theme = "dark"
[tui.notifications]
sound = true
`)
	project := parse(t, `
model_reasoning_effort = "high"
project_root_markers = [".sl"]

[tui.notifications]
sound = false
`)
	stack := &Stack{Layers: []Layer{{Kind: User, Values: user}, {Kind: Project, Values: project}}}
	want := parse(t, `
model = "gpt-6-luna"
model_reasoning_effort = "high"
project_root_markers = [".sl"]

[tui]
theme = "dark"
[tui.notifications]
sound = false
`)
	if got := stack.Effective(); !reflect.DeepEqual(got, want) {
		t.Errorf("Effective() =\n%v\nwant\n%v", got, want)
	}
	// The layers are as they were: merging copies tables.
	if got := user["tui"].(map[string]any)["notifications"].(map[string]any)["sound"]; got != true {
		t.Errorf("the user layer changed: sound = %v", got)
	}
}

// TestMergeReplacesKind: a table over a value replaces it, and the other
// way round.
func TestMergeReplacesKind(t *testing.T) {
	base := parse(t, "a = 1\n[b]\nc = 2\n")
	Merge(base, parse(t, "b = 3\n[a]\nd = 4\n"))
	if want := parse(t, "b = 3\n[a]\nd = 4\n"); !reflect.DeepEqual(base, want) {
		t.Errorf("got %v, want %v", base, want)
	}
}

// TestEffectiveSkipsDisabled: a disabled layer is kept, and left out.
func TestEffectiveSkipsDisabled(t *testing.T) {
	stack := &Stack{Layers: []Layer{
		{Kind: User, Values: parse(t, `model = "user"`)},
		{Kind: Project, Values: parse(t, `model = "project"`), Disabled: "not trusted"},
	}}
	if got := stack.Effective()["model"]; got != "user" {
		t.Errorf("model = %v, want user", got)
	}
	if got := stack.Origins()["model"]; got != &stack.Layers[0] {
		t.Errorf("model comes from %+v, want the user layer", got)
	}
}

// TestOrigins: each value in force has the layer that set it; an array
// has one origin; a table that a value replaced leaves nothing behind.
func TestOrigins(t *testing.T) {
	stack := &Stack{Layers: []Layer{
		DefaultsLayer(),
		{Kind: User, Path: "/home/config.toml", Values: parse(t, `
model_reasoning_effort = "high"
project_root_markers = [".git", ".hg"]
[a]
b = 1
[projects."/src/app"]
trust_level = "trusted"
`)},
		{Kind: Project, Path: "/src/app/.kcodex", Values: parse(t, `project_root_markers = [".sl"]`)},
		{Kind: Flags, Values: parse(t, "a = 5\nmodel = \"gpt-6.2-sol\"\n")},
	}}
	got := map[string]Kind{}
	for k, l := range stack.Origins() {
		got[k] = l.Kind
	}
	want := map[string]Kind{
		"model":                           Flags,
		"model_reasoning_effort":          User,
		"project_root_markers":            Project,
		"a":                               Flags,
		`projects."/src/app".trust_level`: User,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Origins() = %v, want %v", got, want)
	}
}

func TestKeyPathFormat(t *testing.T) {
	if got, want := KeyPath([]string{"projects", "/src/my app", "trust_level"}), `projects."/src/my app".trust_level`; got != want {
		t.Errorf("KeyPath = %s, want %s", got, want)
	}
	for v, want := range map[any]string{
		"a\"b":   `"a\"b"`,
		int64(3): "3",
		true:     "true",
		1.5:      "1.5",
	} {
		if got := Format(v); got != want {
			t.Errorf("Format(%#v) = %s, want %s", v, got, want)
		}
	}
	if got, want := Format([]any{".git", int64(1)}), `[".git", 1]`; got != want {
		t.Errorf("Format(array) = %s, want %s", got, want)
	}
	if got, want := Format(map[string]any{"b": int64(1), "a": "x"}), `{a = "x", b = 1}`; got != want {
		t.Errorf("Format(table) = %s, want %s", got, want)
	}
}

func TestDefaultsLayer(t *testing.T) {
	l := DefaultsLayer()
	if l.Kind != Defaults || l.Values["model"] != "gpt-6-luna" {
		t.Errorf("DefaultsLayer() = %+v", l)
	}
	// Each call is a new table: a caller may change it.
	l.Values["model"] = "x"
	if DefaultsLayer().Values["model"] != "gpt-6-luna" {
		t.Error("DefaultsLayer shares its table")
	}
}
