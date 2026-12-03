package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVersion: the version is of what the file says, not of how: comments,
// blank lines, the order of keys change none; a value does, and so does
// its type.
func TestVersion(t *testing.T) {
	v := func(text string) string {
		l := Layer{Values: parse(t, text)}
		return l.Version()
	}
	same := v("model = \"m\"\n[features]\ninstant_interrupt = false\n")
	for _, text := range []string{
		"# mine\nmodel   =   \"m\"   # cheap\n\n[features]\ninstant_interrupt = false\n",
		"features.instant_interrupt = false\nmodel = \"m\"\n",
		"model = 'm'\nfeatures = { instant_interrupt = false }\n",
	} {
		if got := v(text); got != same {
			t.Errorf("%q: version %s, want %s", text, got, same)
		}
	}
	for _, text := range []string{
		"model = \"n\"\n[features]\ninstant_interrupt = false\n",
		"model = \"m\"\n",
	} {
		if v(text) == same {
			t.Errorf("%q: same version", text)
		}
	}
	if v("x = 1\n") == v("x = 1.0\n") {
		t.Error("x = 1 and x = 1.0: same version")
	}
	if !strings.HasPrefix(same, "sha256:") || len(same) != len("sha256:")+64 {
		t.Errorf("version %q", same)
	}
}

// TestWrite: Write edits the user's file in place, says its new version,
// and the stack holds what it says now.
func TestWrite(t *testing.T) {
	o := adminHome(t, "# mine\nmodel = \"gpt-6-mini\" # cheap\n", "")
	s, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	before := s.UserLayer().Version()
	w, err := s.Write(before, Edit{[]string{"model"}, "gpt-6-luna"}, Edit{[]string{"features", "instant_interrupt"}, false})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(o.Home, FileName)
	if w.File != file || !w.Changed || w.Version == before || len(w.Warnings) > 0 {
		t.Errorf("written %+v", w)
	}
	b, _ := os.ReadFile(file)
	if want := "# mine\nmodel = \"gpt-6-luna\" # cheap\n\n[features]\ninstant_interrupt = false\n"; string(b) != want {
		t.Errorf("the file is\n%s\nwant\n%s", b, want)
	}
	if got := s.UserLayer().Version(); got != w.Version {
		t.Errorf("the stack's version %s, want %s", got, w.Version)
	}
	if v, _ := s.Values(); v.Model != "gpt-6-luna" || v.Features["instant_interrupt"] {
		t.Errorf("the stack says %+v", v)
	}
	// The same again: nothing to write, the version stays.
	again, err := s.Write(w.Version, Edit{[]string{"model"}, "gpt-6-luna"})
	if err != nil || again.Changed || again.Version != w.Version {
		t.Errorf("again: %+v, %v", again, err)
	}
}

// TestWriteVersionConflict: someone changed the file since it was read:
// a writer that says which version it read is refused, and the file is
// left as the other one wrote it. A writer that says none writes on top.
func TestWriteVersionConflict(t *testing.T) {
	o := adminHome(t, "model = \"gpt-6-mini\"\n", "")
	s, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	read := s.UserLayer().Version()
	file := filepath.Join(o.Home, FileName)
	other := "model = \"gpt-6-mini\"\nmodel_reasoning_effort = \"high\" # the other one\n"
	if err := os.WriteFile(file, []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = s.Write(read, Edit{[]string{"model"}, "gpt-6-luna"})
	if !errors.Is(err, ErrVersionConflict) || !strings.Contains(err.Error(), file) {
		t.Errorf("err = %v", err)
	}
	if b, _ := os.ReadFile(file); string(b) != other {
		t.Errorf("the file is %q", b)
	}
	// A comment changes no version: that is no conflict.
	s, _ = Load(o)
	read = s.UserLayer().Version()
	if err := os.WriteFile(file, []byte("# hi\n"+other), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write(read, Edit{[]string{"model"}, "gpt-6-luna"}); err != nil {
		t.Errorf("a comment added: err = %v", err)
	}
	if _, err := s.Write("", Edit{[]string{"model"}, "gpt-6-nano"}); err != nil {
		t.Errorf("no version: err = %v", err)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), "# the other one") || !strings.Contains(string(b), "gpt-6-nano") {
		t.Errorf("the file is %q", b)
	}
}

// TestWriteProfile: with a profile picked, the profile's file is written,
// not config.toml.
func TestWriteProfile(t *testing.T) {
	o := adminHome(t, "model = \"gpt-6-mini\"\n", "")
	work := write(t, o.Home, "work"+ProfileSuffix, "model = \"gpt-6-luna\"\n")
	o.Profile = "work"
	s, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	w, err := s.Write("", Edit{[]string{"model_reasoning_effort"}, "high"})
	if err != nil || w.File != work {
		t.Fatalf("written %+v, %v", w, err)
	}
	if b, _ := os.ReadFile(filepath.Join(o.Home, FileName)); string(b) != "model = \"gpt-6-mini\"\n" {
		t.Errorf("config.toml is %q", b)
	}
}

// TestWriteRequirements: a key the requirements set, or a feature they pin
// to the other value, is refused, and the file stays. The pinned value
// itself may be written; a model allowed_models does not have is written,
// with a warning.
func TestWriteRequirements(t *testing.T) {
	req := "allowed_models = [\"gpt-6-mini\"]\nopenai_base_url = \"https://llm.corp.example/v1\"\n[features]\ninstant_interrupt = true\n"
	for _, c := range []struct {
		edit Edit
		want string // the error; "" for none
		warn string // in the one warning; "" for none
	}{
		{Edit{[]string{"openai_base_url"}, "https://other.example/v1"}, "openai_base_url is set by requirements", ""},
		{Edit{[]string{"openai_base_url"}, nil}, "openai_base_url is set by requirements", ""},
		{Edit{[]string{"features", "instant_interrupt"}, false}, "features.instant_interrupt = false: the feature is pinned to true", ""},
		{Edit{[]string{"features"}, map[string]any{"instant_interrupt": false}}, "pinned to true", ""},
		{Edit{[]string{"features", "instant_interrupt"}, true}, "", ""},
		{Edit{[]string{"model"}, "gpt-6-luna"}, "", `model = "gpt-6-luna" is written to `},
	} {
		o := adminHome(t, "# mine\n", req)
		s, err := Load(o)
		if err != nil {
			t.Fatal(err)
		}
		w, err := s.Write("", c.edit)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: err = %v", c.edit, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want) || !errors.Is(err, ErrRequired)):
			t.Errorf("%s: err = %v, want %q", c.edit, err, c.want)
		}
		if c.want != "" {
			if b, _ := os.ReadFile(filepath.Join(o.Home, FileName)); string(b) != "# mine\n" {
				t.Errorf("%s: the file is %q", c.edit, b)
			}
		}
		if c.warn == "" && len(w.Warnings) > 0 || c.warn != "" && (len(w.Warnings) != 1 || !strings.Contains(w.Warnings[0], c.warn)) {
			t.Errorf("%s: warnings %q", c.edit, w.Warnings)
		}
	}
}

// TestWriteOverridden: a value written that a layer above the user's
// overrides is written, with a warning that says which layer is in force.
func TestWriteOverridden(t *testing.T) {
	r := newRepo(t)
	r.user("[projects.%ROOT%]\ntrust_level = \"trusted\"\n")
	write(t, filepath.Join(r.root, ProjectDir), FileName, "model = \"gpt-6-luna\"\n")
	s := r.load(r.root, Override{Path: []string{"model_reasoning_effort"}, Value: "low"})
	w, err := s.Write("", Edit{[]string{"model"}, "gpt-6-mini"}, Edit{[]string{"model_reasoning_effort"}, "high"},
		Edit{[]string{"project_root_markers"}, []any{".git"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Warnings) != 2 {
		t.Fatalf("warnings %q", w.Warnings)
	}
	for i, want := range []string{
		`model = "gpt-6-mini" is written to ` + filepath.Join(r.home, FileName) + `, but project ` + filepath.Join(r.root, ProjectDir) + ` sets model = "gpt-6-luna": that is in force.`,
		`model_reasoning_effort = "high" is written to ` + filepath.Join(r.home, FileName) + `, but flags sets model_reasoning_effort = "low": that is in force.`,
	} {
		if w.Warnings[i] != want {
			t.Errorf("warning %d:\n%s\nwant\n%s", i, w.Warnings[i], want)
		}
	}
}

// TestWriteInvalid: what would not load is not written: the file stays.
// A key kcodex does not read is written, with a warning.
func TestWriteInvalid(t *testing.T) {
	o := adminHome(t, "model = \"m\"\n", "")
	s, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []Edit{
		{[]string{"model"}, int64(5)},
		{[]string{"responses", "process_mode"}, "sometimes"},
	} {
		if _, err := s.Write("", e); err == nil || !strings.Contains(err.Error(), "cannot write "+KeyPath(e.Path)+": config: ") {
			t.Errorf("%s: err = %v", e, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(o.Home, FileName)); string(b) != "model = \"m\"\n" {
		t.Errorf("the file is %q", b)
	}
	w, err := s.Write("", Edit{[]string{"model_effort"}, "n"})
	if err != nil || len(w.Warnings) != 1 || !strings.Contains(w.Warnings[0], "kcodex does not read model_effort") {
		t.Errorf("a typo: %+v, %v", w, err)
	}
}
