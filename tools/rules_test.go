package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 115: what becomes of a command that a rule is about.

func rulesOf(t *testing.T, text string) *execpolicy.Policy {
	t.Helper()
	p, err := execpolicy.Read("shop.rules", text)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

const shopRules = `
prefix_rule(["make", "test"])
prefix_rule(["git", ["add", "commit"]])
prefix_rule(["git", "push"], "forbidden", justification = "the user pushes")
prefix_rule(["curl"], "prompt")
prefix_rule(["cat", "notes.md"], "prompt")
prefix_rule(["cat", ".env"])
prefix_rule(["ship", "--dry-run"])
prefix_rule(["ship"], "prompt")
`

// became is what becomes of a call of exec_command: "runs", "asked" or "never", and the rules
// because of which.
func became(r approval.Request) string {
	s := map[approval.Need]string{approval.Free: "runs", approval.Must: "asked", approval.Forbidden: "never"}[r.Need]
	for _, h := range r.Rules {
		s += ", " + h.Rule
		if h.Doubt != "" {
			s += "?"
		}
	}
	return s
}

func TestRulesDecide(t *testing.T) {
	turn := snapped(t, looker(t, usershell.Bash, nil))
	turn.Rules = rulesOf(t, shopRules)
	away := t.TempDir()
	for _, c := range []struct {
		line, want string
		args       map[string]any
	}{
		{"make test", "runs, make test", nil},
		{"make test >/dev/null 2>&1", "runs, make test", nil},
		{"make ship", "asked", nil},
		{"cat a.txt", "runs", nil},
		{"make test && make ship", "asked", nil},
		{"git add a.txt && git commit -m 'a b'", "runs, git add|commit, git add|commit", nil},
		{"make test | tail -n 1", "runs, make test", nil},
		{"make test 2>&1 | grep -c ok", "runs, make test", nil},
		{"make test && echo done", "runs, make test", nil},
		{"cat a.txt && make test", "runs, make test", nil},
		{"make test && cat a.txt", "asked", nil}, // it may be a link by then
		{"make test | tail -n 1 a.txt", "asked", nil},
		{"make test && git status", "asked", nil},
		{"make test; ls", "asked", nil},
		{"cat a.txt | make test && cat a.txt", "asked", nil},
		{"make test > out.txt", "asked", nil},
		{"CC=evil make test", "asked", nil},
		{"make test $(touch x)", "asked", nil},
		{"make test", "asked", map[string]any{"workdir": away}},
		{"make test", "runs, make test", map[string]any{"workdir": "web"}},
		{"cd web && make test", "runs, make test", nil},
		{"cd " + away + " && make test", "asked", nil},
		{"make test | sort | uniq -c", "runs, make test", nil},
		{"make test 2>&1 | rg -n ok", "runs, make test", nil},
		{"make test | rg ok .", "asked", nil},
		{"make test && rg ok", "asked", nil},
		{"make test | head -n 3 -", "runs, make test", nil},
		{"make test", "asked", map[string]any{"shell": "sh"}},
		{"cat a.txt", "runs", map[string]any{"shell": "sh"}}, // that is readonly's to say
		{"cat .env", "runs, cat .env", nil},                  // the user wrote it: a name for secrets or not
		{"cat deep/.ssh/id_ed25519", "asked", nil},

		{"git push", "never, git push", nil},
		{"make test && git push", "never, git push", nil},
		{"sh -c 'git push'", "never, git push", nil},
		{"git push", "never, git push", map[string]any{"workdir": away, "tty": true, "justification": "the user said so"}},
		{"git -C web push", "asked, git push?", nil},
		{"git $x", "asked, git push?", nil},
		{"curl https://shop.test", "asked, curl", nil},
		{"curl https://shop.test && git push", "never, git push", nil},
		{"cat notes.md", "asked, cat notes.md", nil}, // it only looks, and is to be asked about
		{"ship --dry-run", "asked, ship", nil},       // the strictest
	} {
		args := map[string]any{"cmd": c.line}
		for k, v := range c.args {
			args[k] = v
		}
		r := needOf(t, tools.ExecCommand(), input(t, args), turn)
		if got := became(r); got != c.want {
			t.Errorf("%q %v:\n got %s\nwant %s", c.line, c.args, got, c.want)
		}
		if r.Text != c.line || r.Kind != approval.Command || r.Dir == "" || r.Shell == "" {
			t.Errorf("%q: what would run, where, is not said: %+v", c.line, r)
		}
		if len(r.Rules) > 0 && r.Need == approval.Must && r.Keys() != nil {
			t.Errorf("%q: a yes to it holds from now on, though a rule has it asked about each time", c.line)
		}
	}
	// A git that only looks gets what keeps it calm when it is alone, and not with a commit.
	for line, calm := range map[string]bool{"git status": true, "git status && git commit -m a": false} {
		if r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": line}), inRepo(t, turn)); r.Need != approval.Free || (r.With != nil) != calm {
			t.Errorf("%q: %+v", line, r)
		}
	}
}

// TestRulesElsewhere: what a rule allows runs where the session works, though another rule
// allows to go somewhere else.
func TestRulesElsewhere(t *testing.T) {
	turn := snapped(t, looker(t, usershell.Zsh, nil))
	turn.Rules = rulesOf(t, `prefix_rule(["make", "test"]); prefix_rule(["cd"]); prefix_rule(["chdir"]); prefix_rule(["pushd"]); prefix_rule(["popd"])`)
	away := t.TempDir()
	for line, want := range map[string]string{
		"cd web && make test":                         "runs, make test",
		"cd web && cat b.txt | tail -n 1 | make test": "runs, make test",
		"make test; cd " + away:                       "runs, make test, cd", // and nothing behind it
		"cd " + away + " && make test":                "asked",
		"make test && cd " + away + " && make test":   "asked",
		"cd " + away + "; make test":                  "asked",
		"cd; make test":                               "asked",
		"cd - && make test":                           "asked",
		"cd web && cd .. && make test":                "asked", // it is known to us, and not worth a shell of our own
		"chdir / && make test":                        "asked",
		"pushd / && make test":                        "asked",
		"popd && make test":                           "asked",
		"cd / && cat a.txt":                           "asked",
	} {
		r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": line}), turn)
		if got := became(r); got != want {
			t.Errorf("%q: %s, want %s", line, got, want)
		}
	}
	r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": "make test; pushd / && make test"}), turn)
	if len(r.Parts) != 3 || r.Parts[0].Rule == "" || r.Parts[1].Rule != "" || !strings.Contains(r.Parts[1].Why, "not sure where") || r.Parts[2].Rule == "" {
		t.Errorf("for which it is asked: %+v", r.Parts)
	}
}

// TestRulesLeave: of a line that is asked about, it is said for which of its commands: not for
// one that a rule allows.
func TestRulesLeave(t *testing.T) {
	turn := snapped(t, looker(t, usershell.Bash, nil))
	turn.Rules = rulesOf(t, shopRules)
	const no, behind = " is not known to only look", "what comes before it may put another file there"
	for line, want := range map[string]string{
		"make test && make ship":                "make test: shop.rules:2 | make ship: make" + no,
		"make test && cat a.txt && tail -n 1":   "make test: shop.rules:2 | cat a.txt: " + behind + " | tail -n 1: ",
		"cat a.txt; git add a.txt; git stash":   "cat a.txt:  | git add a.txt: shop.rules:3 | git stash: git stash" + no,
		"make test; ship --dry-run":             "make test: shop.rules:2 | ship --dry-run: ship" + no, // another rule has it asked about
		"make test; curl https://shop.test":     "make test: shop.rules:2 | curl https://shop.test: curl" + no,
		"make test; CC=evil make test; git add": "make test: shop.rules:2 | CC=evil make test; git add: name=… sets a variable",
		"make ship":                             "make ship: make" + no,
	} {
		r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": line}), turn)
		var parts []string
		for _, p := range r.Parts {
			parts = append(parts, p.Text+": "+p.Rule+p.Why)
		}
		if got := strings.Join(parts, " | "); r.Need != approval.Must || got != want || !r.Ruled {
			t.Errorf("%s:\n got %s\nwant %s", line, got, want)
		}
	}
	// Somewhere else, and with another shell, the rule says nothing, and it is not said that it does.
	for name, arg := range map[string]any{"workdir": t.TempDir(), "shell": "sh"} {
		r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": "make test; make ship", name: arg}), turn)
		if r.Need != approval.Must || len(r.Parts) != 2 || r.Parts[0].Rule != "" || r.Parts[0].Why == "" {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

// inRepo is turn in a repository.
func inRepo(t *testing.T, turn tools.Turn) tools.Turn {
	t.Helper()
	repo := filepath.Join(turn.Cwd, ".git")
	for _, d := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(repo, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{"HEAD": "ref: refs/heads/main\n", "config": "[core]\n\trepositoryformatversion = 0\n\tbare = false\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return turn
}

// TestRulesBeforeThePatch: what is forbidden is, though there is a patch in the line, which
// has a door of its own.
func TestRulesBeforeThePatch(t *testing.T) {
	turn := looker(t, usershell.Bash, nil)
	turn.Rules = rulesOf(t, `prefix_rule(["apply_patch"], "forbidden")`)
	line := "apply_patch <<'EOF'\n*** Begin Patch\n*** Add File: n.txt\n+n\n*** End Patch\nEOF"
	if r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": line}), turn); r.Need != approval.Forbidden || r.Kind != approval.Command {
		t.Errorf("%+v", r)
	}
	turn.Rules = rulesOf(t, `prefix_rule(["git"], "forbidden")`)
	if r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": line}), turn); r.Need != approval.Must || r.Kind != approval.Patch {
		t.Errorf("%+v", r)
	}
}

// TestRulesWithoutAList: with no list of commands that only look, a rule is all there is.
func TestRulesWithoutAList(t *testing.T) {
	turn := looker(t, usershell.Bash, nil)
	turn.Rules, turn.Looks = rulesOf(t, shopRules), nil
	for line, want := range map[string]string{"make test": "runs, make test", "cat a.txt": "asked", "make test | tail": "asked", "git push": "never, git push", "cat notes.md": "asked, cat notes.md"} {
		if got := became(needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": line}), turn)); got != want {
			t.Errorf("%q: %s, want %s", line, got, want)
		}
	}
}

// TestRulesForKeys: what a rule forbids is not typed at a shell that runs either; at another
// program it is nobody's command.
func TestRulesForKeys(t *testing.T) {
	turn := looker(t, usershell.Bash, nil)
	turn.Rules = rulesOf(t, shopRules)
	t.Cleanup(func() { turn.Terminals.Close() })
	id := map[string]int{}
	for _, cmd := range []string{"sh", "cat", "env A=1 sh -i", "X=sh; $X"} {
		o, err := turn.Terminals.ExecTTY(t.Context(), cmd, turn.Cwd, 10*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		id[cmd] = o.SessionID
	}
	for _, c := range []struct{ into, keys, want string }{
		{"sh", "git push\n", "never, git push"},
		{"env A=1 sh -i", "ls; git push\n", "never, git push"},
		{"X=sh; $X", "git push\n", "never, git push"}, // it may be one
		{"sh", "git $x\n", "asked, git push?"},
		{"sh", "make test\n", "asked"}, // what it does there, its past decides
		{"sh", "\x03", "runs"},
		{"cat", "git push\n", "asked"},
	} {
		r := needOf(t, tools.WriteStdin(), input(t, map[string]any{"session_id": id[c.into], "chars": c.keys}), turn)
		if got := became(r); got != c.want {
			t.Errorf("%q to %s: %s, want %s", c.keys, c.into, got, c.want)
		}
		if c.want != "runs" && (r.Kind != approval.Keys || r.Text != c.keys || !strings.Contains(r.Into, c.into) || !r.Once) {
			t.Errorf("%+v", r)
		}
	}
}
