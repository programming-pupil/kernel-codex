package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/tools"
)

// TestOwn: a change to what kcodex goes by is named, and asked about each time, whether it is a
// patch or a command, and whatever the user said yes to from now on. Lesson 116.
func TestOwn(t *testing.T) {
	turn := keeper(t, `prefix_rule(["mkdir"])`)
	p := rulesOf(t, `prefix_rule(["touch"])`)
	turn.Kept = func() *execpolicy.Policy { return p }
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	turn.Home = home
	if err := os.MkdirAll(filepath.Join(turn.Cwd, ".kcodex", "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	for line, want := range map[string]string{
		"touch b.txt":                                   "runs",
		"touch .kcodex/rules/a.rules":                   "asked: .kcodex/rules/a.rules",
		"touch web/.kcodex/config.toml b.txt":           "asked: web/.kcodex/config.toml",
		"echo 'prefix_rule([\"rm\"])'>.kcodex/a.rules":  "asked: .kcodex/a.rules",
		"rm -r .kcodex":                                 "asked: .kcodex",
		"cp a.txt " + home + "/rules/b.rules":           "asked: " + home + "/rules/b.rules",
		"rm --file=" + home + "/rules/b.rules .kcodex/": "asked: .kcodex/ " + home + "/rules/b.rules",
		"touch .KCODEX/config.toml":                     "asked: .KCODEX/config.toml",
		"touch .kco''dex/config.toml && touch a.txt":    "asked: .kcodex/config.toml",
		"rm a.kcodex kcodex/a x.rules":                  "asked",
		"cd .kcodex/rules && touch a.rules":             "asked: .kcodex/rules",
		"cat .kcodex/config.toml":                       "runs",
		"mkdir .kcodex":                                 "runs", // the user wrote a rule for that, and not for kcodex to know better
	} {
		r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": line}), turn)
		got, _, _ := strings.Cut(became(r), ",")
		if len(r.Own) > 0 {
			got += ": " + strings.Join(r.Own, " ")
		}
		if got != want || (len(r.Own) > 0) != (r.Once && r.Keys() == nil) || len(r.Own) > 0 && kept(r) != "" {
			t.Errorf("%q: %s, once %v, %s; want %s", line, got, r.Once, kept(r), want)
		}
	}

	for _, dir := range []string{".kcodex/rules", home} { // and nothing in the line says so
		if r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": "touch a.rules", "workdir": dir}), turn); len(r.Own) != 1 || !r.Once {
			t.Errorf("in %s: %+v", dir, r)
		}
	}

	if err := os.Symlink(home, filepath.Join(turn.Cwd, "settings.d")); err != nil {
		t.Fatal(err)
	}
	for file, own := range map[string]string{"b.txt": "", "rules/a.rules": "", ".kcodex/rules/a.rules": turn.Cwd + "/.kcodex/rules/a.rules", "settings.d/config.toml": home + "/config.toml"} {
		patch := "*** Begin Patch\n*** Add File: " + file + "\n+x\n*** End Patch"
		for name, r := range map[string]approval.Request{
			"apply_patch": needOf(t, tools.ApplyPatch(), input(t, map[string]any{"input": patch}), turn),
			"in a shell":  needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": "apply_patch <<'EOF'\n" + patch + "\nEOF"}), turn),
		} {
			if r.Kind != approval.Patch || strings.Join(r.Own, " ") != own || r.Once != (own != "") || (r.Keys() == nil) != (own != "") {
				t.Errorf("%s, %s: %+v", name, file, r)
			}
		}
	}

	// A project that lies in a folder of that name is a project like any other.
	turn.Cwd = filepath.Join(turn.Cwd, ".kcodex", "worktrees", "shop")
	if err := os.MkdirAll(turn.Cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	if r := needOf(t, tools.ApplyPatch(), input(t, map[string]any{"input": "*** Begin Patch\n*** Add File: b.txt\n+x\n*** End Patch"}), turn); r.Own != nil {
		t.Errorf("%q", r.Own)
	}
}
