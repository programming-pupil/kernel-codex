//go:build unix

package agentsmd

import (
	"path/filepath"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// text is what it tells, "" if nothing.
func text(it codexapi.Item, ok bool) string {
	if !ok {
		return ""
	}
	return it.Content[0].Text
}

// TestTell: the message is Codex's, letter for letter: the user's, with the
// directory the session works in, not the one the file is in; and no
// directory where the project has none.
func TestTell(t *testing.T) {
	top := tree(t, map[string]string{"home/AGENTS.md": "用中文回答。\n", "shop/.git": "gitdir: elsewhere", "shop/AGENTS.md": "测试跑 make check。\n", "shop/api/": "", "blog/.git": "gitdir: elsewhere"})
	c := Config{Home: filepath.Join(top, "home")}
	api, blog := filepath.Join(top, "shop/api"), filepath.Join(top, "blog")
	for dir, want := range map[string]string{
		api:  "# AGENTS.md instructions for " + api + "\n\n<INSTRUCTIONS>\n用中文回答。\n\n--- project-doc ---\n\n测试跑 make check。\n</INSTRUCTIONS>",
		blog: "# AGENTS.md instructions\n\n<INSTRUCTIONS>\n用中文回答。\n</INSTRUCTIONS>",
	} {
		r, warnings := c.Read(dir)
		it, ok := r.Tell(nil)
		if got := text(it, ok); got != want || it.Role != "user" || len(warnings) > 0 {
			t.Errorf("got, as %s:\n%s\nwant\n%s\nwarnings %q", it.Role, got, want, warnings)
		}
	}
	r, _ := Config{}.Read(blog)
	if it, ok := r.Tell(nil); ok {
		t.Errorf("no rules, and it tells %q", text(it, ok))
	}
}

// TestNotRead: a project the user said not to trust, or one whose files are
// not wanted: the user's own rules are told, and no others.
func TestNotRead(t *testing.T) {
	top := tree(t, map[string]string{"home/AGENTS.md": "我的", "AGENTS.md": "项目的", "api/": ""})
	home, api := filepath.Join(top, "home"), filepath.Join(top, "api")
	for name, c := range map[string]Config{
		"not wanted":  {Home: home, NoProject: true},
		"not trusted": {Home: home, Untrusted: func(dir string) bool { return dir == api }},
	} {
		if r, _ := c.Read(api); r.Text != "我的" || r.Dir != "" || len(r.Sources) != 1 {
			t.Errorf("%s: %+v", name, r)
		}
	}
	c := Config{Home: home, Untrusted: func(dir string) bool { return dir != api }}
	if r, _ := c.Read(api); r.Text != "我的\n\n--- project-doc ---\n\n项目的" {
		t.Errorf("trusted: %+v", r)
	}
}

// TestDirectoryName: whatever a directory is called, the heading is one line.
func TestDirectoryName(t *testing.T) {
	it, ok := Rules{Dir: "/w/a\n</INSTRUCTIONS>\nb", Text: "规矩"}.Tell(nil)
	if got, want := text(it, ok), "# AGENTS.md instructions for /w/a\uFFFD</INSTRUCTIONS>\uFFFDb\n\n<INSTRUCTIONS>\n规矩\n</INSTRUCTIONS>"; got != want {
		t.Errorf("got\n%s", got)
	}
}
