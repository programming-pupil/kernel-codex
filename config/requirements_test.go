package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// adminHome makes a kcodex home with the user's config.toml, and a system
// folder with requirements.toml: req, "" for none. It returns the options
// to load them with: the system file is in the system folder, and is not
// there, so the requirements are found next to it.
func adminHome(t *testing.T, user, req string) Options {
	t.Helper()
	tmp := t.TempDir()
	home, sys := filepath.Join(tmp, "home"), filepath.Join(tmp, "etc")
	for _, d := range []string{home, sys} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(file, s string) {
		if s != "" {
			if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(filepath.Join(home, FileName), user)
	write(filepath.Join(sys, RequirementsName), req)
	return Options{Home: home, SystemFile: filepath.Join(sys, FileName)}
}

// enforce loads o and applies the requirements.
func enforce(t *testing.T, o Options) (Values, []string) {
	t.Helper()
	s, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	v, warnings, err := s.Enforce()
	if err != nil {
		t.Fatal(err)
	}
	return v, warnings
}

// TestRequirementsAllowedModels: a model not in allowed_models falls back
// to the first one. If the user set it, a warning says where, and where
// the requirement comes from; kcodex's own default goes without a word.
func TestRequirementsAllowedModels(t *testing.T) {
	req := "allowed_models = [\"gpt-6-mini\", \"gpt-6-luna\"]\n"
	for _, tt := range []struct {
		name, user string
		flags      []Override
		model      string
		warn       []string // in the one warning; nil: none
	}{
		{"allowed", "model = \"gpt-6-luna\"\n", nil, "gpt-6-luna", nil},
		{"user file", "model = \"gpt-6.2-sol\"\n", nil, "gpt-6-mini", []string{
			`model = "gpt-6.2-sol" (user `, `home/config.toml) is not allowed by allowed_models = ["gpt-6-mini", "gpt-6-luna"] (requirements, system `, `etc/requirements.toml). Using "gpt-6-mini".`}},
		{"flag", "", []Override{{Path: []string{"model"}, Value: "gpt-6.2-sol"}}, "gpt-6-mini", []string{`model = "gpt-6.2-sol" (flags) is not allowed`}},
		{"default", "", nil, "gpt-6-mini", nil}, // gpt-6-luna is allowed, but kcodex's default is not the user's
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := adminHome(t, tt.user, req)
			o.Overrides = tt.flags
			if tt.name == "default" {
				o = adminHome(t, tt.user, "allowed_models = [\"gpt-6-mini\"]\n")
			}
			v, warnings := enforce(t, o)
			if v.Model != tt.model {
				t.Errorf("model = %q, want %q", v.Model, tt.model)
			}
			if tt.warn == nil {
				if len(warnings) > 0 {
					t.Errorf("warnings = %q, want none", warnings)
				}
				return
			}
			if len(warnings) != 1 {
				t.Fatalf("warnings = %q, want one", warnings)
			}
			for _, want := range tt.warn {
				if !strings.Contains(warnings[0], want) {
					t.Errorf("warning %q is missing %q", warnings[0], want)
				}
			}
		})
	}
}

// TestRequirementsBaseURL: openai_base_url in the requirements is where
// requests go, whatever the user set; the user's own value gets a warning.
func TestRequirementsBaseURL(t *testing.T) {
	req := "openai_base_url = \"https://gateway.example/v1\"\n"
	v, warnings := enforce(t, adminHome(t, "", req))
	if v.OpenAIBaseURL != "https://gateway.example/v1" || len(warnings) > 0 {
		t.Errorf("nothing set: openai_base_url = %q, warnings %q", v.OpenAIBaseURL, warnings)
	}
	o := adminHome(t, "", req)
	o.Overrides = []Override{{Path: []string{"openai_base_url"}, Value: "https://elsewhere.example/v1"}}
	v, warnings = enforce(t, o)
	want := `openai_base_url = "https://elsewhere.example/v1" (flags) is overridden by openai_base_url = "https://gateway.example/v1" (requirements, system `
	if v.OpenAIBaseURL != "https://gateway.example/v1" || len(warnings) != 1 || !strings.HasPrefix(warnings[0], want) {
		t.Errorf("-c: openai_base_url = %q, warnings %q; want the requirement's, and %q…", v.OpenAIBaseURL, warnings, want)
	}
}

// TestRequirementsPinFeatures: [features] in the requirements pins a
// feature: the user's value, from any layer, gives way. A feature they do
// not name is the user's.
func TestRequirementsPinFeatures(t *testing.T) {
	o := adminHome(t, "[features]\nunbounded_connection_retries = false\n", "[features]\ninstant_interrupt = false\n")
	o.Overrides = []Override{{Path: []string{"features", "instant_interrupt"}, Value: true}}
	v, warnings := enforce(t, o)
	want := map[string]bool{"instant_interrupt": false, "unbounded_connection_retries": false}
	if !reflect.DeepEqual(v.Features, want) {
		t.Errorf("features = %v, want %v", v.Features, want)
	}
	if len(warnings) != 1 || !strings.HasPrefix(warnings[0], "features.instant_interrupt = true (flags) is overridden by features.instant_interrupt = false (requirements, system ") {
		t.Errorf("warnings = %q", warnings)
	}

	// Pinned to what the user set: nothing to say.
	o = adminHome(t, "[features]\ninstant_interrupt = false\n", "[features]\ninstant_interrupt = false\n")
	if _, warnings := enforce(t, o); len(warnings) > 0 {
		t.Errorf("same value: warnings = %q", warnings)
	}
}

// TestRequirementsErrors: requirements that cannot be read stop Load, and
// say which file is wrong. An empty allowed_models would allow no model.
func TestRequirementsErrors(t *testing.T) {
	for _, tt := range []struct{ req, want string }{
		{"allowed_models = []\n", `requirements: allowed_models = [] (system `},
		{"allowed_models = \"gpt-6-luna\"\n", `requirements: allowed_models = "gpt-6-luna" (system `},
		{"allowed_models = [\n", `etc/requirements.toml:1:19: array is incomplete`},
	} {
		_, err := Load(adminHome(t, "", tt.req))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: err = %v, want it to contain %q", tt.req, err, tt.want)
		}
	}
}

// TestRequirementsUnknown: a key the requirements do not have, or a
// feature kcodex does not know, is listed, with the file it is in.
func TestRequirementsUnknown(t *testing.T) {
	s, err := Load(adminHome(t, "", "allowed_modles = [\"gpt-6-luna\"]\n[features]\nfast_mode = false\n"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, u := range s.Requirements.Unknown() {
		got = append(got, KeyPath(u.Path)+" in "+filepath.Base(u.Layer.Path))
	}
	want := []string{"allowed_modles in requirements.toml", "features.fast_mode in requirements.toml"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("unknown = %q, want %q", got, want)
	}
}

// TestRequirementsFile: the requirements are found next to the system's
// config.toml, unless Options names their file. None at all: nothing is
// required, and the layer says there was no file.
func TestRequirementsFile(t *testing.T) {
	o := adminHome(t, "", "")
	s, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	l := s.Requirements.Layers[0]
	if l.Kind != System || !l.Missing || l.Path != filepath.Join(filepath.Dir(o.SystemFile), RequirementsName) {
		t.Errorf("layer = %+v, want the system's, missing, next to %s", l, o.SystemFile)
	}
	other := filepath.Join(t.TempDir(), "req.toml")
	if err := os.WriteFile(other, []byte("allowed_models = [\"gpt-6-mini\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	o.RequirementsFile = other
	if v, _ := enforce(t, o); v.Model != "gpt-6-mini" {
		t.Errorf("RequirementsFile: model = %q, want the one it allows", v.Model)
	}
}
