package cage_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/door"
)

// TestRules: what there is to read of them, with why, for each kind. The paths are not in it, and no line says more than
// one thing.
func TestRules(t *testing.T) {
	dir := shop(t)
	d := shopTable(t, dir)
	for kind, has := range map[cage.Kind][]string{
		cage.Look:   {"(deny default)", "(allow file-read-data file-read-xattr (subpath (param \"P0\")))"},
		cage.Agreed: {"(allow default)", "; :workspace_roots/config/secrets.yaml = deny (config.toml:9)\n(deny file-read-data file-read-xattr file-write* (subpath (param ", "; :workspace_roots/**/*.env = deny\n", "(deny file-write-unlink "},
		cage.Whole:  {"(deny default)", "; :workspace_roots = write\n(allow ", "; but not in one of these, at any depth, there or not\n", "; :workspace_roots/docs = read\n", "(deny file-write-unlink "},
	} {
		p := cage.Of(d, kind)
		rules, paths, err := p.Rules(true)
		must(t, err)
		for _, want := range has {
			if !strings.Contains(rules, want) {
				t.Errorf("%s: no %q in\n%s", kind, want, rules)
			}
		}
		if strings.Contains(rules, dir) || kind != cage.Agreed && paths[0] != "/" {
			t.Errorf("%s: a path in the rules, or not the top first: %q\n%s", kind, paths, rules)
		}
		bare, same, err := p.Rules(false)
		must(t, err)
		if said := regexp.MustCompile(`(?m)^; .*\n`).ReplaceAllString(rules, ""); said != bare || len(same) != len(paths) {
			t.Errorf("%s: other rules with why:\n%s\n%s", kind, said, bare)
		}
		if kind != cage.Whole && strings.Contains(rules, "(allow network") || kind == cage.Look && strings.Contains(rules, "unlink") {
			t.Errorf("%s: %s", kind, rules)
		}
		// What Codex has too. That they do what they are for is tried nowhere here, for that would be to show how it is done.
		if strings.Contains(rules, "(deny system-fcntl (fcntl-command 80 110))") != (kind != cage.Agreed) || strings.Contains(rules, "ioctl-command") {
			t.Errorf("%s: a file that is open to be read, or a terminal that is not the user's: %s", kind, rules)
		}
		p.Terminal = true
		if rules, _, _ := p.Rules(false); !strings.Contains(rules, "(deny file-ioctl (ioctl-command 2147578994))") {
			t.Errorf("%s: it can type into the user's terminal: %s", kind, rules)
		}
	}
	if p := cage.Of(nil, cage.Look); p != nil {
		t.Error("a cage without a table")
	}
	open, err := door.New(access.Profile{Files: []access.Line{{At: access.Root, Mode: access.Read}, {At: access.Workspace, Mode: access.Write}}}, door.Setting{Roots: []string{dir}})
	must(t, err)
	if p := cage.Of(open, cage.Agreed); p != nil {
		t.Errorf("nothing is shut for good, and there is a cage: %+v", p)
	}
}

// TestOddNames: what somebody calls a folder, or writes into a line, is nothing that the rules are made of.
func TestOddNames(t *testing.T) {
	here(t)
	top, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	for _, name := range []string{`a"b`, `a\b`, "a)(allow default)", "; a", "a\nb", "$(a) 'b'", "[a]{2}.*", "é", strings.Repeat("long", 60)} {
		dir := filepath.Join(top, name)
		must(t, os.MkdirAll(dir+"/in", 0o700))
		for _, f := range []string{"/key", "/in/x.env", "/a.txt"} {
			must(t, os.WriteFile(dir+f, []byte("made-up\n"), 0o600))
		}
		d, err := door.New(access.Profile{Files: []access.Line{{At: access.Root, Mode: access.Read}, {At: access.Workspace, Mode: access.Write, From: name}, {At: access.Workspace, Sub: "key", Mode: access.Deny}, {At: access.Workspace, Sub: "**/*.env", Mode: access.Deny, From: name}}},
			door.Setting{Roots: []string{dir}})
		must(t, err)
		for _, kind := range []cage.Kind{cage.Look, cage.Agreed, cage.Whole} {
			out, code := run(t, cage.Of(d, kind), dir, "cat a.txt; cat key; cat in/x.env")
			if code != 1 || strings.Count(out, "made-up") != 1 || strings.Count(out, "Operation not permitted") != 2 {
				t.Errorf("%s in %q: exit %d, %s", kind, name, code, out)
			}
			rules, _, err := cage.Of(d, kind).Rules(true)
			must(t, err)
			for line := range strings.Lines(rules) {
				if !strings.HasPrefix(line, "(") && !strings.HasPrefix(line, "; ") {
					t.Errorf("%s in %q: a line that is neither a rule nor says why: %q", kind, name, line)
				}
			}
		}
	}
}

// TestInAnother: a kcodex that runs in a sandbox hears that it can make none, and why. TestMain has this program say so.
func TestInAnother(t *testing.T) {
	dir := shop(t)
	self, err := os.Executable()
	must(t, err)
	args := append(before(t, cage.Of(shopTable(t, dir), cage.Agreed)), self)
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir, cmd.Env = dir, []string{"TMPDIR=" + dir, "CAGE_TEST_HERE=1"}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "macOS lets nobody make one inside another") {
		t.Errorf("%v: %s", err, out)
	}
}
