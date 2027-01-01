package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAgentsMD: the keys, and the projects the user does not trust: by the
// directory the session is in by then, not the one it started in; and not by
// what a project says of itself, or of another. One that nobody said anything of is neither
// (Lesson 114).
func TestAgentsMD(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"home", "shop/.hg", "shop/api", "shop/.kcodex", "theirs/.hg", "theirs/src", "new/.hg"} {
		if err := os.MkdirAll(filepath.Join(top, dir), 0o777); err != nil {
			t.Fatal(err)
		}
	}
	put := func(path, text string) {
		if err := os.WriteFile(filepath.Join(top, path), []byte(strings.ReplaceAll(text, "TOP", top)), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	const trust = "[projects.\"TOP/shop\"]\ntrust_level = \"trusted\"\n[projects.\"TOP/theirs\"]\ntrust_level = \"untrusted\"\n"
	home := filepath.Join(top, "home")
	load := func(keys string) (*Stack, Values, error) {
		put("home/config.toml", keys+trust)
		s, err := Load(Options{Home: home, SystemFile: filepath.Join(top, "none"), Cwd: filepath.Join(top, "shop/api")})
		if err != nil {
			return nil, Values{}, err
		}
		v, err := s.Values()
		return s, v, err
	}
	put("shop/.kcodex/config.toml", "project_root_markers = []\n[projects.\"TOP/theirs\"]\ntrust_level = \"trusted\"\n")

	s, v, err := load("project_root_markers = [\".hg\"]\nproject_doc_fallback_filenames = [\"CLAUDE.md\"]\nproject_doc_max_bytes = 100\n")
	if err != nil {
		t.Fatal(err)
	}
	c := s.AgentsMD(v, home)
	if c.Home != home || c.MaxBytes != 100 || c.NoProject || strings.Join(c.Fallbacks, " ") != "CLAUDE.md" || strings.Join(c.RootMarkers, " ") != ".hg" {
		t.Errorf("the keys make %+v", c)
	}
	for dir, want := range map[string]bool{"shop/api": false, "theirs": true, "theirs/src": true, "new": false} {
		if got := c.Untrusted(filepath.Join(top, dir)); got != want {
			t.Errorf("%s is one not to trust: %t", dir, got)
		}
		if got := c.Trusted(filepath.Join(top, dir)); got != (dir == "shop/api") {
			t.Errorf("%s is one they said they trust: %t", dir, got)
		}
	}

	for keys, check := range map[string]func() bool{
		"":                            func() bool { return c.MaxBytes == 0 && !c.NoProject && strings.Join(c.RootMarkers, " ") == ".git" },
		"project_doc_max_bytes = 0\n": func() bool { return c.NoProject },
		"project_root_markers = []\n": func() bool { return c.RootMarkers != nil && len(c.RootMarkers) == 0 },
	} {
		if s, v, err = load(keys); err != nil {
			t.Fatal(err)
		}
		if c = s.AgentsMD(v, home); !check() {
			t.Errorf("%q makes %+v", keys, c)
		}
	}
	if _, _, err = load("project_doc_max_bytes = -1\n"); err == nil || !strings.Contains(err.Error(), "project_doc_max_bytes = -1 (") || !strings.HasSuffix(err.Error(), "want 0 or more") {
		t.Errorf("less than none: %v", err)
	}
}
