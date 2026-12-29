//go:build unix

package agentsmd

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestSession: the program's own rules come after the user's, before the
// project's, with Codex's divider only before the latter; one that has no file
// to read is told by itself. They are no file's: their Source says whose they
// are. Lesson 82.
func TestSession(t *testing.T) {
	top := tree(t, map[string]string{"home/AGENTS.md": "我的", "shop/AGENTS.md": "店里的", "empty/": ""})
	home, shop, empty := filepath.Join(top, "home"), filepath.Join(top, "shop"), filepath.Join(top, "empty")
	const divider = "\n\n--- project-doc ---\n\n"
	host := Source{Size: 12, Kept: 12, Host: true}
	for _, tt := range []struct {
		c        Config
		dir      string
		want     string
		at, dirs int // where the host's is among the sources, and how many there are
	}{
		{Config{Home: home, Session: "\n程序的\xff\n"}, shop, "我的\n\n程序的\uFFFD" + divider + "店里的", 1, 3},
		{Config{Session: "程序的\xff"}, shop, "程序的\uFFFD" + divider + "店里的", 0, 2},
		{Config{Session: "程序的\xff", NoProject: true}, shop, "程序的\uFFFD", 0, 1},
		{Config{Home: home, Session: "程序的\xff"}, empty, "我的\n\n程序的\uFFFD", 1, 2},
		{Config{Home: home, Session: " \n"}, shop, "我的" + divider + "店里的", -1, 2},
	} {
		tt.c.RootMarkers = []string{}
		r, warnings := NewReader(tt.c).Read(tt.dir)
		if r.Text != tt.want || len(warnings) > 0 {
			t.Errorf("%+v:\n%s\nwant\n%s\nwarnings %q", tt.c, r.Text, tt.want, warnings)
		}
		if at := slices.Index(r.Sources, host); at != tt.at || len(r.Sources) != tt.dirs {
			t.Errorf("%+v: the sources are %+v", tt.c, r.Sources)
		}
		if (r.Dir == tt.dir) != strings.Contains(r.Text, "店里的") {
			t.Errorf("%+v: for %q", tt.c, r.Dir)
		}
	}
}

// TestSessionTooLong: 10,000 tokens, and no byte more.
func TestSessionTooLong(t *testing.T) {
	if err := (Config{Session: "\n" + strings.Repeat("a", 40_000) + "\n"}).Check(); err != nil {
		t.Error(err)
	}
	const want = "the session's instructions exceed the limit of 10000 estimated tokens (10001 estimated tokens provided)"
	if err := (Config{Session: strings.Repeat("a", 40_001)}).Check(); err == nil || err.Error() != want {
		t.Errorf("%v, want %s", err, want)
	}
}
