package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestProfileLayer: a profile's file is a layer right on top of the
// user's: it wins over the user's config.toml, and loses to the command
// line; it holds only what differs.
func TestProfileLayer(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	write(t, home, FileName, "model = \"gpt-6.2-sol\"\nmodel_reasoning_effort = \"low\"\n")
	write(t, home, "deep"+ProfileSuffix, "model_reasoning_effort = \"high\"\nmodel = \"gpt-6.2-astra\"\n")
	ov, _ := ParseOverride("model=gpt-6-luna")
	s, err := Load(Options{Home: home, SystemFile: filepath.Join(tmp, "none.toml"), Profile: "deep", Overrides: []Override{ov}})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, l := range s.Layers {
		kinds = append(kinds, l.Kind.String())
	}
	if got, want := strings.Join(kinds, " "), "defaults system user profile flags"; got != want {
		t.Errorf("layers: %s, want %s", got, want)
	}
	if l := s.Layers[3]; l.Path != filepath.Join(home, "deep.config.toml") || l.Name() != "profile "+l.Path {
		t.Errorf("profile layer: %s", l.Name())
	}
	v, err := s.Values()
	if err != nil {
		t.Fatal(err)
	}
	if v.Model != "gpt-6-luna" || v.ReasoningEffort != "high" {
		t.Errorf("model %s, effort %s; want gpt-6-luna from -c, high from the profile", v.Model, v.ReasoningEffort)
	}
	origins := s.Origins()
	for key, want := range map[string]Kind{"model": Flags, "model_reasoning_effort": Profile} {
		if got := origins[key].Kind; got != want {
			t.Errorf("%s comes from %s, want %s", key, got, want)
		}
	}
}

// TestProfileNone: without -p, there is no profile layer, even if profile
// files are there.
func TestProfileNone(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	write(t, home, "deep"+ProfileSuffix, "model = \"gpt-6.2-astra\"\n")
	s, err := Load(Options{Home: home, SystemFile: filepath.Join(tmp, "none.toml")})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range s.Layers {
		if l.Kind == Profile {
			t.Errorf("a profile layer without -p: %s", l.Name())
		}
	}
}

// TestProfileBelowProject: a trusted project's layers win over the
// profile, as they do over the user's file: the profile is the user's.
func TestProfileBelowProject(t *testing.T) {
	r := newRepo(t)
	r.user(trusted)
	write(t, r.home, "deep"+ProfileSuffix, "model = \"gpt-6.2-astra\"\nmodel_reasoning_effort = \"high\"\n")
	write(t, r.root, ".kcodex/config.toml", "model = \"gpt-6.2-sol\"\n")
	s, err := Load(Options{Home: r.home, SystemFile: r.system, Cwd: r.sub, Profile: "deep"})
	if err != nil {
		t.Fatal(err)
	}
	v, _ := s.Values()
	if v.Model != "gpt-6.2-sol" || v.ReasoningEffort != "high" {
		t.Errorf("model %s, effort %s; want the project's model, the profile's effort", v.Model, v.ReasoningEffort)
	}
}

// TestProfileDecidesTrust: the profile is read with the layers that
// decide the project's root and trust: it is the user's own file, it may
// trust a project, as the user's config.toml may.
func TestProfileDecidesTrust(t *testing.T) {
	r := newRepo(t)
	write(t, r.home, "work"+ProfileSuffix, strings.ReplaceAll(trusted, "%ROOT%", quote(realOr(r.root))))
	write(t, r.root, ".kcodex/config.toml", "model = \"gpt-6.2-sol\"\n")
	for _, tt := range []struct {
		profile string
		model   string
	}{{"", "gpt-6-luna"}, {"work", "gpt-6.2-sol"}} {
		s, err := Load(Options{Home: r.home, SystemFile: r.system, Cwd: r.sub, Profile: tt.profile})
		if err != nil {
			t.Fatal(err)
		}
		if v, _ := s.Values(); v.Model != tt.model {
			t.Errorf("profile %q: model %s, want %s", tt.profile, v.Model, tt.model)
		}
	}
}

// TestProfileMissing: a profile asked for by name must have its file: a
// name mistyped is an error, not a profile that sets nothing.
func TestProfileMissing(t *testing.T) {
	home := t.TempDir()
	_, err := Load(Options{Home: home, SystemFile: filepath.Join(home, "none.toml"), Profile: "deeep"})
	if want := "profile deeep: there is no " + filepath.Join(home, "deeep.config.toml"); err == nil || err.Error() != want {
		t.Errorf("err = %v, want %s", err, want)
	}
}

// TestProfileNames: a profile's name is plain, so its file is in the
// kcodex home and nowhere else.
func TestProfileNames(t *testing.T) {
	for _, name := range []string{"work", "deep-review", "ci_2"} {
		if err := CheckProfile(name); err != nil {
			t.Errorf("CheckProfile(%q) = %v", name, err)
		}
	}
	for _, name := range []string{"", "../work", "a/b", "work.config", "~work", "工作"} {
		err := CheckProfile(name)
		if err == nil || !strings.HasPrefix(err.Error(), "invalid profile name") {
			t.Errorf("CheckProfile(%q) = %v, want an error", name, err)
		}
		if _, err := ProfileFile("/home/me/.kcodex", name); err == nil {
			t.Errorf("ProfileFile(%q) has no error", name)
		}
	}
}
