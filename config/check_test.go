package config

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestDefaultsKnown: every key of the defaults built in is one kcodex
// reads: a default that is no key's would warn on every run.
func TestDefaultsKnown(t *testing.T) {
	if paths := unknownKeys(DefaultsLayer().Values, valuesType, nil); len(paths) > 0 {
		t.Errorf("defaults.toml has keys kcodex does not read: %v", paths)
	}
}

// TestUnknown: the keys kcodex does not read, in every layer in force that
// sets one; the layers lowest first, the keys sorted in each. A key of
// [features] that is no feature's is one of them; a project not trusted
// is not in force: its keys are not.
func TestUnknown(t *testing.T) {
	r := newRepo(t)
	r.user("model_reasoning_efort = \"high\"\n[tui]\ntheme = \"dark\"\n")
	write(t, r.home, "deep"+ProfileSuffix, "[features]\ninstant_interrupt = false\nfast_mode = true\n")
	write(t, r.root, ".kcodex/config.toml", "mdoel = \"gpt-6.2-sol\"\n")
	foo, _ := ParseOverride("foo=1")
	tui, _ := ParseOverride("tui.theme=\"light\"")
	s, err := Load(Options{Home: r.home, SystemFile: r.system, Cwd: r.sub, Profile: "deep", Overrides: []Override{foo, tui}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, u := range s.Unknown() {
		got = append(got, u.Layer.Kind.String()+" "+KeyPath(u.Path))
	}
	want := "user model_reasoning_efort, user tui, profile features.fast_mode, flags foo, flags tui"
	if strings.Join(got, ", ") != want {
		t.Errorf("unknown:\n  %s\nwant\n  %s", strings.Join(got, ", "), want)
	}
}

// TestUnknownWarning: one warning for all the keys: how many, the first
// three with their layers, and how many more.
func TestUnknownWarning(t *testing.T) {
	user := &Layer{Kind: User, Path: "/home/me/.kcodex/config.toml"}
	flags := &Layer{Kind: Flags}
	if got := UnknownWarning(nil); got != "" {
		t.Errorf("no keys: %q", got)
	}
	one := []Unknown{{user, []string{"model_reasoning_efort"}}}
	want := "kcodex is ignoring 1 unrecognized configuration setting. Check for typos or deprecated settings.\n" +
		"  user /home/me/.kcodex/config.toml: `model_reasoning_efort` is ignored."
	if got := UnknownWarning(one); got != want {
		t.Errorf("one key:\n%s\nwant\n%s", got, want)
	}
	five := append(one,
		Unknown{user, []string{"projects", "/src", "trust"}},
		Unknown{user, []string{"tui"}},
		Unknown{flags, []string{"foo"}},
		Unknown{flags, []string{"features", "fast_mode"}})
	got := UnknownWarning(five)
	for _, want := range []string{
		"kcodex is ignoring 5 unrecognized configuration settings.",
		"\n  user /home/me/.kcodex/config.toml: `projects.\"/src\".trust` is ignored.",
		"\n  user /home/me/.kcodex/config.toml: `tui` is ignored.\n  ... and 2 more ignored settings.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("five keys: missing %q in\n%s", want, got)
		}
	}
}

// TestStrict: with Strict, a key kcodex does not read is an error that
// says the file, the line and the column of the key, however the TOML
// writes it: a [table], a dotted key, an inline table.
func TestStrict(t *testing.T) {
	for _, tt := range []struct {
		name, text, want string // want: line:column: key
	}{
		{"top", "model = \"gpt-6.2-sol\"\nmodel_reasoning_efort = \"high\"\n", "2:1: unknown configuration field `model_reasoning_efort`"},
		{"table", "model = \"gpt-6.2-sol\"\n\n[tui]\ntheme = \"dark\"\n", "3:2: unknown configuration field `tui`"},
		{"in a table", "[responses]\nprocess = \"streaming\"\n", "2:1: unknown configuration field `responses.process`"},
		{"dotted", "responses.prosess_mode = \"streaming\"\n", "1:11: unknown configuration field `responses.prosess_mode`"},
		{"inline", "responses = { process_mode = \"streaming\", mode = 1 }\n", "1:43: unknown configuration field `responses.mode`"},
		{"feature", "[features]\ninstant_interrupt = false\nfast_mode = true\n", "3:1: unknown configuration field `features.fast_mode`"},
		{"feature, dotted", "features . fast_mode = true\n", "1:12: unknown configuration field `features.fast_mode`"},
		{"project", "[projects.\"/src\"]\ntrust = \"trusted\"\n", "2:1: unknown configuration field `projects.\"/src\".trust`"},
		{"header names the key", "[projects.\"/src\".trust]\nlevel = 1\n", "1:18: unknown configuration field `projects.\"/src\".trust`"},
		{"first in the file", "model_reasoning_efort = \"high\"\n[features]\nfast_mode = true\n", "1:1: unknown configuration field `model_reasoning_efort`"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			file := write(t, home, FileName, tt.text)
			_, err := Load(Options{Home: home, SystemFile: filepath.Join(home, "none.toml"), Strict: true})
			if want := file + ":" + tt.want; err == nil || err.Error() != want {
				t.Errorf("err = %v\nwant %s", err, want)
			}
			if _, err := Load(Options{Home: home, SystemFile: filepath.Join(home, "none.toml")}); err != nil {
				t.Errorf("not strict: %v", err)
			}
		})
	}
}

// TestStrictLayers: Strict checks the profile's file, a trusted project's
// files and -c too; not the files of a project the user does not trust,
// which are not used.
func TestStrictLayers(t *testing.T) {
	r := newRepo(t)
	write(t, r.home, "deep"+ProfileSuffix, "efort = \"high\"\n")
	write(t, r.root, ".kcodex/config.toml", "mdoel = \"gpt-6.2-sol\"\n")
	foo, _ := ParseOverride("foo=1")
	load := func(o Options) error {
		o.Home, o.SystemFile, o.Strict = r.home, r.system, true
		_, err := Load(o)
		return err
	}
	if err := load(Options{Cwd: r.sub}); err != nil {
		t.Errorf("a project not trusted: %v", err)
	}
	if err := load(Options{Profile: "deep"}); err == nil || !strings.HasSuffix(err.Error(), "deep.config.toml:1:1: unknown configuration field `efort`") {
		t.Errorf("profile: %v", err)
	}
	if err := load(Options{Overrides: []Override{foo}}); err == nil || err.Error() != "unknown configuration field `foo` in -c" {
		t.Errorf("-c: %v", err)
	}
	r.user(trusted)
	want := filepath.Join(r.root, ".kcodex", FileName) + ":1:1: unknown configuration field `mdoel`"
	if err := load(Options{Cwd: r.sub}); err == nil || err.Error() != want {
		t.Errorf("a trusted project: %v\nwant %s", err, want)
	}
}

// TestStrictDenied: a key a project may not set is dropped with its own
// warning, not taken for a key kcodex does not read.
func TestStrictDenied(t *testing.T) {
	r := newRepo(t)
	r.user(trusted)
	write(t, r.root, ".kcodex/config.toml", "model_provider = \"other\"\n")
	s, err := Load(Options{Home: r.home, SystemFile: r.system, Cwd: r.sub, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], "model_provider") {
		t.Errorf("warnings: %q", s.Warnings)
	}
}

// TestEnum: a key that takes a few values only, given another, is an
// error that says the key, the value, the layer, and what it takes.
func TestEnum(t *testing.T) {
	home := t.TempDir()
	file := write(t, home, FileName, "[responses]\nprocess_mode = \"stream\"\n")
	s, err := Load(Options{Home: home, SystemFile: filepath.Join(home, "none.toml")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Values()
	want := `config: responses.process_mode = "stream" (user ` + file + `): want "streaming" or "after_complete_response"`
	if err == nil || err.Error() != want {
		t.Errorf("err = %v\nwant %s", err, want)
	}
	if got := oneOf([]string{"a", "b", "c"}); got != `"a", "b" or "c"` {
		t.Errorf("oneOf: %s", got)
	}
}

// TestCannotRead: what a provider's server does not read, each kind by its name; and none at
// all is not the same as nothing said. Lesson 108.
func TestCannotRead(t *testing.T) {
	r := newRepo(t)
	of := func(value string) ([]string, error) {
		r.user("[model_providers.gw.capabilities]\n" + value + "\n")
		v, err := r.load("").Values()
		return v.ModelProviders["gw"].Capabilities.CannotRead, err
	}
	if got, err := of(`cannot_read = ["custom_tools", "web_searches"]`); err != nil || !slices.Equal(got, []string{"custom_tools", "web_searches"}) {
		t.Errorf("%q, %v", got, err)
	}
	if got, err := of("cannot_read = []"); err != nil || got == nil || len(got) > 0 {
		t.Errorf("an empty list is %#v, %v", got, err)
	}
	if got, err := of(`web_search = false`); err != nil || got != nil {
		t.Errorf("nothing said is %#v, %v", got, err)
	}
	if _, err := of(`cannot_read = ["custom_tools", "mail"]`); err == nil || !strings.Contains(err.Error(), `config: model_providers.gw.capabilities.cannot_read = "mail" (user `) ||
		!strings.HasSuffix(err.Error(), `"call_ids_over_9" or "results_apart"`) {
		t.Errorf("mail: %v", err)
	}
}
