package access_test

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
)

// Lesson 119.

// TestBuiltIn: the profiles everybody has pass as any other does, and nobody who changes one they were given
// changes it for the next.
func TestBuiltIn(t *testing.T) {
	for name, holds := range map[string]bool{access.ReadOnly: true, access.Writes: true, access.FullAccess: false} {
		p, ok := access.BuiltIn(name)
		if !ok || p.Name != name || p.Holds() != holds || p.Check() != nil {
			t.Errorf("%s: %+v, %v, %v", name, p, ok, p.Check())
		}
		for i := range p.Files {
			p.Files[i].Mode = access.Deny
		}
		if again, _ := access.BuiltIn(name); len(again.Files) > 0 && again.Files[0].Mode == access.Deny {
			t.Errorf("%s is one table for all who ask", name)
		}
	}
	for _, name := range []string{"", "workspace", ":Workspace", ":workspace ", ":full-access"} {
		if p, ok := access.BuiltIn(name); ok {
			t.Errorf("%q is %+v", name, p)
		}
	}
}

// TestReadLines: each line knows where it is written, and a project's whose folder it means; a mistake is said with
// that in front. What stands twice, in two spellings that are one, is a mistake if they do not say the same.
func TestReadLines(t *testing.T) {
	of := func(at, sub string) (from, in string) { return "config.toml:" + at + "|" + sub, "/work/shop" }
	lines, notes, err := access.ReadLines(map[string]any{":root": "read", ":later": "read", access.Workspace: map[string]any{".": "write", "docs/": "read", "docs": "read"}}, of)
	if err != nil || len(lines) != 4 || len(notes) != 1 || !strings.HasPrefix(notes[0], "config.toml::later|: :later = read is left out") {
		t.Fatalf("%+v, %q, %v", lines, notes, err)
	}
	for _, l := range lines {
		if !strings.HasPrefix(l.From, "config.toml:"+l.At+"|") || (l.In == "/work/shop") != (l.At == access.Workspace) {
			t.Errorf("%+v", l)
		}
	}
	for _, bad := range []map[string]any{
		{access.Workspace: map[string]any{"docs/": "read", "docs": "write"}},
		{access.Workspace: map[string]any{"docs": "red"}},
		{access.Workspace: map[string]any{"../x": "write"}},
		{"docs": "deny"},
	} {
		if lines, _, err := access.ReadLines(bad, of); err == nil || lines != nil || !strings.HasPrefix(err.Error(), "config.toml:") {
			t.Errorf("%v: %+v, %v", bad, lines, err)
		}
	}
	if lines, notes, err := access.ReadLines(nil, of); err != nil || lines != nil || notes != nil { // another file may have them
		t.Errorf("%+v, %q, %v", lines, notes, err)
	}
}

// TestRootsCheck: a folder more is named in full.
func TestRootsCheck(t *testing.T) {
	for dir, ok := range map[string]bool{"/srv/lib": true, "~": true, "~/lib": true, "lib": false, "../lib": false, "~lin/lib": false, "": false} {
		if err := (access.Profile{Roots: []string{dir}}).Check(); (err == nil) != ok {
			t.Errorf("%q: %v", dir, err)
		}
	}
}
