package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// write writes a file under dir, making the folders on the way.
func write(t *testing.T, dir, name, text string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestLoadLayers: defaults, system, user, flags, each winning over the
// one below it, key by key.
func TestLoadLayers(t *testing.T) {
	tmp := t.TempDir()
	sys := write(t, tmp, "etc/config.toml", "model = \"system\"\nmodel_reasoning_effort = \"low\"\nopenai_base_url = \"https://proxy.example/v1\"\n")
	home := filepath.Join(tmp, "home")
	write(t, home, FileName, "model = \"user\"\nmodel_reasoning_effort = \"high\"\n")
	ov, _ := ParseOverride("model=gpt-6.2-sol")
	s, err := Load(Options{Home: home, SystemFile: sys, Overrides: []Override{ov}})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, l := range s.Layers {
		kinds = append(kinds, l.Kind.String())
	}
	if got, want := strings.Join(kinds, " "), "defaults system user flags"; got != want {
		t.Errorf("layers: %s, want %s", got, want)
	}
	v, err := s.Values()
	if err != nil {
		t.Fatal(err)
	}
	if v.Model != "gpt-6.2-sol" || v.ReasoningEffort != "high" || v.OpenAIBaseURL != "https://proxy.example/v1" ||
		len(v.ProjectRootMarkers) != 1 || v.ProjectRootMarkers[0] != ".git" {
		t.Errorf("Values() = %+v", v)
	}
	origins := s.Origins()
	for key, want := range map[string]Kind{"model": Flags, "model_reasoning_effort": User, "openai_base_url": System, "project_root_markers": Defaults} {
		if got := origins[key].Kind; got != want {
			t.Errorf("%s comes from %s, want %s", key, got, want)
		}
	}
}

// TestLoadNoFiles: no file at all is the defaults; the layers are there,
// empty, marked missing.
func TestLoadNoFiles(t *testing.T) {
	tmp := t.TempDir()
	s, err := Load(Options{Home: filepath.Join(tmp, "nowhere"), SystemFile: filepath.Join(tmp, "none.toml")})
	if err != nil {
		t.Fatal(err)
	}
	if !s.Layers[1].Missing || !s.Layers[2].Missing {
		t.Errorf("system and user layers should be missing: %+v", s.Layers)
	}
	// No effort: the model's catalog entry has the default (Lesson 24).
	if v, _ := s.Values(); v.Model != "gpt-6-luna" || v.ReasoningEffort != "" {
		t.Errorf("Values() = %+v, want the defaults", v)
	}
}

// TestLoadBadFile: a file that is not TOML is an error that says where.
func TestLoadBadFile(t *testing.T) {
	home := t.TempDir()
	file := write(t, home, FileName, "model = \"x\"\nmodel_reasoning_effort = high\n")
	_, err := Load(Options{Home: home, SystemFile: filepath.Join(home, "none")})
	if err == nil || !strings.HasPrefix(err.Error(), file+":2:26: unexpected character") {
		t.Errorf("err = %v", err)
	}
}

// TestValuesBlame: a value of the wrong type says which layer set it.
func TestValuesBlame(t *testing.T) {
	home := t.TempDir()
	file := write(t, home, FileName, "model = 5\n")
	s, err := Load(Options{Home: home, SystemFile: filepath.Join(home, "none")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Values()
	if want := "config: model = 5 (user " + file + "): cannot decode TOML integer"; err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("err = %v, want %s…", err, want)
	}
	s.Layers[2].Values = map[string]any{}
	s.Layers = append(s.Layers, FlagsLayer([]Override{{Path: []string{"projects", "/src", "trust_level"}, Value: "yes"}}))
	_, err = s.Values()
	if want := `config: projects."/src".trust_level = "yes" (flags): want "trusted" or "untrusted"`; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %s", err, want)
	}
}

// TestHome: $KCODEX_HOME must be a folder that is there; its real path is
// the home. Without it, ~/.kcodex, there or not.
func TestHome(t *testing.T) {
	tmp := t.TempDir()
	real := filepath.Join(tmp, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(tmp, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks:", err)
	}
	want, _ := filepath.EvalSymlinks(real)
	if got, err := Home(link); err != nil || got != want {
		t.Errorf("Home(link) = %q, %v; want %q", got, err, want)
	}
	if _, err := Home(filepath.Join(tmp, "none")); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("Home(none): %v", err)
	}
	file := write(t, tmp, "file", "")
	if _, err := Home(file); err == nil || !strings.Contains(err.Error(), "not a folder") {
		t.Errorf("Home(file): %v", err)
	}
	t.Setenv("HOME", tmp)
	if got, err := Home(""); err != nil || got != filepath.Join(tmp, ".kcodex") {
		t.Errorf(`Home("") = %q, %v`, got, err)
	}
}
