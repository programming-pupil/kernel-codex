package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 120: what a command opens once it runs.

// caged is a turn in a project with a test that reads a key that nobody is to read, and what the user is told.
func caged(t *testing.T, lines map[string]any) (tools.Turn, *[]string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"config/secrets.yaml": "pay_key: made-up\n", "docs/prices.md": "prices\n",
		"test.sh": "echo running\ncat config/secrets.yaml\necho \"in [$KCODEX_SANDBOX] [$KCODEX_SANDBOX_NETWORK_DISABLED]\"\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := unifiedexec.NewManager()
	t.Cleanup(m.Close)
	told := &[]string{}
	turn := tools.Turn{Cwd: dir, Terminals: m, Tell: func(s string) { *told = append(*told, s) }}
	if lines != nil {
		turn.Door = doorFor(t, dir, lines)
	}
	return turn, told
}

// launch runs line as a command that was let run as r says.
func launch(t *testing.T, turn tools.Turn, r approval.Request, line string, more ...any) (out string, ok bool) {
	t.Helper()
	args := map[string]any{"cmd": line}
	for i := 0; i < len(more); i += 2 {
		args[more[i].(string)] = more[i+1]
	}
	b, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	ctx := approval.Let(tools.WithTurn(context.Background(), turn), r)
	reg, err := tools.NewRegistry(tools.ExecCommand())
	if err != nil {
		t.Fatal(err)
	}
	return reg.RunCall(ctx, codexapi.Item{Type: "function_call", Name: "exec_command", CallID: "c", Arguments: string(b)})
}

var (
	agreed = approval.Request{Need: approval.Must, Kind: approval.Command}
	looks  = approval.Request{Need: approval.Free, Kind: approval.Command}
	ruled  = approval.Request{Need: approval.Free, Kind: approval.Command, Rules: []execpolicy.Hit{{Text: "sh"}}}
)

// seatbelt skips the test where there is no cage to try.
func seatbelt(t *testing.T) {
	t.Helper()
	if s := cage.Here(); s.Err != nil {
		t.Skip(s.Err)
	}
}

var shutKey = map[string]any{".": "write", "docs": "read", "config/secrets.yaml": "deny"}

// TestCagedCommand: whoever let it run, the test does not get the key; the model hears why, and the user, which line it
// was.
func TestCagedCommand(t *testing.T) {
	seatbelt(t)
	for name, r := range map[string]approval.Request{"agreed": agreed, "a rule": ruled, "it looks": looks, "nobody was asked": {}} {
		for _, tty := range []bool{false, true} {
			turn, told := caged(t, shutKey)
			out, ok := launch(t, turn, r, "sh test.sh", "tty", tty)
			if !ok || strings.Contains(out, "made-up") || !strings.Contains(out, "running") {
				t.Errorf("%s, tty %v:\n%s", name, tty, out)
			}
			for _, want := range []string{"\n[kcodex: It was the sandbox that said no", "config/secrets.yaml = deny", "Nobody can be asked"} {
				if !strings.Contains(out, want) {
					t.Errorf("%s, tty %v: no %q in\n%s", name, tty, want, out)
				}
			}
			want := "in [seatbelt] []"
			if r.Need == approval.Free && r.Rules == nil {
				want = "in [seatbelt] [1]"
			}
			if !strings.Contains(out, want) {
				t.Errorf("%s: no %s in\n%s", name, want, out)
			}
			if len(*told) != 1 || !strings.Contains((*told)[0], `the sandbox kept "sh test.sh" from reading `) || !strings.Contains((*told)[0], "config/secrets.yaml = deny") {
				t.Errorf("%s: %q", name, *told)
			}
		}
	}
}

// TestCagedHere: a turn that works where kcodex was started need not say where that is.
func TestCagedHere(t *testing.T) {
	seatbelt(t)
	turn, told := caged(t, shutKey)
	t.Chdir(turn.Cwd)
	turn.Cwd = ""
	if out, ok := launch(t, turn, agreed, "sh test.sh"); !ok || !strings.Contains(out, "config/secrets.yaml = deny") || len(*told) != 1 || !strings.Contains((*told)[0], "secrets.yaml = deny") {
		t.Errorf("%s, %q", out, *told)
	}
}

// TestAgreedCage: what somebody said yes to, or would be asked about, goes on as before there were cages.
func TestAgreedCage(t *testing.T) {
	seatbelt(t)
	turn, told := caged(t, shutKey)
	line := "echo more >> docs/prices.md && mkdir .git && echo x > .git/config && cat docs/prices.md"
	if out, ok := launch(t, turn, agreed, line); !ok || !strings.Contains(out, "code 0") || !strings.HasSuffix(out, "prices\nmore\n") || len(*told) > 0 {
		t.Errorf("%s, %v, %q", out, ok, *told)
	}
	// In the same words, and nothing of it is the cage's: no note.
	if out, ok := launch(t, turn, agreed, "echo 'chflags: docs/prices.md: Operation not permitted'; exit 1"); !ok || strings.Contains(out, "[kcodex") {
		t.Errorf("%s, %v", out, ok)
	}
}

// TestLookCage: were the list wrong about what only looks, nothing would come of it. With everything agreed to
// beforehand, nobody goes by the list.
func TestLookCage(t *testing.T) {
	seatbelt(t)
	turn, told := caged(t, map[string]any{".": "write"})
	out, ok := launch(t, turn, looks, "cat docs/prices.md; echo more >> docs/prices.md")
	if !ok || !strings.Contains(out, "prices\n") || !strings.Contains(out, "without anybody being asked") || len(*told) != 1 {
		t.Errorf("%s, %v, %q", out, ok, *told)
	}
	if b, _ := os.ReadFile(filepath.Join(turn.Cwd, "docs/prices.md")); string(b) != "prices\n" {
		t.Errorf("it was written: %s", b)
	}
	turn.Unasked = true
	if out, ok := launch(t, turn, looks, "echo more >> docs/prices.md; echo [$KCODEX_SANDBOX]"); !ok || !strings.HasSuffix(out, "\n[]\n") {
		t.Errorf("%s, %v", out, ok)
	}
}

// TestLookedAtLog: a log that says what a cage says is a log, for a command that did what it was asked; if it failed, that
// may be why.
func TestLookedAtLog(t *testing.T) {
	seatbelt(t)
	turn, told := caged(t, shutKey)
	if err := os.WriteFile(filepath.Join(turn.Cwd, "app.log"), []byte("dial tcp 10.0.0.1:80: connect: connection refused\nchmod: docs/prices.md: Operation not permitted\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, ok := launch(t, turn, looks, "cat app.log"); !ok || !strings.Contains(out, "refused") || strings.Contains(out, "[kcodex") || len(*told) > 0 {
		t.Errorf("%s, %v, %q", out, ok, *told)
	}
	if out, ok := launch(t, turn, looks, "cat app.log; exit 1"); !ok || !strings.Contains(out, "nothing reached over the network") || len(*told) != 2 {
		t.Errorf("%s, %v, %q", out, ok, *told)
	}
	// What is denied is denied, however the line ends.
	if out, ok := launch(t, turn, looks, "cat config/secrets.yaml 2>&1 | head -n 1"); !ok || !strings.Contains(out, "code 0") || !strings.Contains(out, "config/secrets.yaml = deny") {
		t.Errorf("%s, %v, %q", out, ok, *told)
	}
}

// TestTooMuchToTell: where the permissions come to more than the system is given, no command runs, and it says why. None
// of it gets as far as the system: that is what Args is for.
func TestTooMuchToTell(t *testing.T) {
	lines := map[string]any{".": "write"}
	for i := range 3000 {
		lines[fmt.Sprintf("k%d", i)] = "deny"
	}
	turn, told := caged(t, lines)
	started := false
	turn.Cages = func() cage.System {
		return cage.System{Name: "made-up", Args: func(p *cage.Plan) ([]string, error) {
			_, _, err := p.Rules(false)
			started = err == nil
			return []string{"/usr/bin/env"}, err
		}}
	}
	for name, r := range map[string]approval.Request{"agreed": agreed, "it looks": looks} {
		if out, ok := launch(t, turn, r, "sh test.sh"); ok || started || strings.Contains(out, "running") || !strings.Contains(out, "so no command runs: what the permissions say comes to") || len(*told) > 0 {
			t.Errorf("%s: %.600s, %v, %q", name, out, ok, *told)
		}
	}
}

// TestOtherTerminals: a command has its own terminal, and one that only looks does not write into another: who can, can
// clear it, and have it show what they like.
func TestOtherTerminals(t *testing.T) {
	seatbelt(t)
	other, _ := caged(t, nil)
	out, ok := launch(t, other, agreed, "tty; sleep 30", "tty", true, "yield_time_ms", 2000)
	name := regexp.MustCompile(`/dev/ttys[0-9]+`).FindString(out)
	if !ok || name == "" {
		t.Fatalf("no terminal: %s", out)
	}
	turn, _ := caged(t, shutKey)
	if out, ok := launch(t, turn, looks, "echo HI > "+name); !ok || !strings.Contains(strings.ToLower(out), "operation not permitted") {
		t.Errorf("it writes to %s: %s, %v", name, out, ok)
	}
	// In a sandbox that lets what nobody shut, it can: whoever agreed to the command agreed to that.
	if out, ok := launch(t, turn, agreed, "echo HI > "+name); !ok || !strings.Contains(out, "code 0") {
		t.Errorf("%s, %v", out, ok)
	}
	if out, ok := launch(t, turn, looks, "test -t 0 && test -t 1 && stty size && echo one of its own && echo x >/dev/tty; head -n 1 docs/prices.md | TERM=xterm less -FX", "tty", true); !ok || !strings.Contains(out, "one of its own") || !strings.Contains(out, "prices") || strings.Contains(strings.ToLower(out), "not permitted") {
		t.Errorf("its own: %s, %v", out, ok)
	}
}

// TestNoCage: where nothing is shut for good there is none, and a command starts as it always did; nor is there for who
// has one of their own around all of kcodex.
func TestNoCage(t *testing.T) {
	never := func() cage.System { t.Error("somebody asked what there is"); return cage.System{} }
	external, err := door.New(access.Profile{Name: "ci", Kind: access.External}, door.Setting{Roots: []string{"/"}}, access.Profile{Name: "deny_read", Partial: true, Files: []access.Line{{At: "/nowhere", Mode: access.Deny}}})
	if err != nil {
		t.Fatal(err)
	}
	plain, told := caged(t, nil)
	plain.Cages = never
	for name, tt := range map[string]struct {
		door *door.Door
		r    approval.Request
	}{
		"nobody gave any": {nil, looks}, "nobody gave any, agreed": {nil, agreed}, "external": {external, agreed},
		"nothing is shut": {doorFor(t, plain.Cwd, map[string]any{".": "write"}), agreed},
	} {
		plain.Door = tt.door
		if out, ok := launch(t, plain, tt.r, "sh test.sh"); !ok || !strings.HasSuffix(out, "Output:\nrunning\npay_key: made-up\nin [] []\n") || len(*told) > 0 {
			t.Errorf("%s: %s, %v, %q", name, out, ok, *told)
		}
	}
}

// TestNoCageToBeHad: a command that would have to be held to something does not run; one that would not, does. Where
// kcodex has no cage at all it is as before, and the user knows.
func TestNoCageToBeHad(t *testing.T) {
	broken := func() cage.System { return cage.System{Err: errors.New("one in another")} }
	none := func() cage.System { return cage.System{Err: cage.ErrNone} }
	open := map[string]any{".": "write"}
	for name, tt := range map[string]struct {
		lines map[string]any
		cages func() cage.System
		r     approval.Request
		runs  bool
		told  string
	}{
		"broken":                             {shutKey, broken, agreed, false, ""},
		"broken, a look":                     {shutKey, broken, looks, false, ""},
		"broken, and none needed":            {open, broken, agreed, true, ""},
		"broken, a look at what is not shut": {open, broken, looks, true, ""},
		"none":                               {shutKey, none, agreed, true, "kcodex has no sandbox on " + runtime.GOOS},
		"none, a look":                       {shutKey, none, looks, true, "kcodex has no sandbox on " + runtime.GOOS},
		"none, and none needed":              {open, none, looks, true, ""},
	} {
		turn, told := caged(t, tt.lines)
		turn.Cages = tt.cages
		out, ok := launch(t, turn, tt.r, "sh test.sh")
		if ran := strings.Contains(out, "running"); ran != tt.runs || ran != ok {
			t.Errorf("%s: %s, %v", name, out, ok)
		}
		if !ok && (!strings.Contains(out, "one in another") || !strings.Contains(out, `type = "external"`)) {
			t.Errorf("%s: %s", name, out)
		}
		if s := strings.Join(*told, "\n"); tt.told == "" && s != "" || !strings.HasPrefix(s, tt.told) {
			t.Errorf("%s: the user is told %q", name, s)
		}
	}
}

// TestCagedStart: where not even the user's home is to be read, their shell starts as it does without a cage, with what
// its startup files set up, and says nothing of what it may not read.
func TestCagedStart(t *testing.T) {
	seatbelt(t)
	turn := looker(t, usershell.Zsh, map[string]string{".zshrc": "greet() { echo \"hello from $1\" }\n"})
	turn = snapped(t, turn)
	d, err := door.New(access.Profile{Name: "little", Files: []access.Line{{At: access.Workspace, Mode: access.Write}, {At: access.Minimal, Mode: access.Read}}}, door.Setting{Roots: []string{turn.Cwd}})
	if err != nil {
		t.Fatal(err)
	}
	turn.Door = d
	for until := time.Now().Add(time.Minute); turn.Shell.Snapshots.Ready(turn.Cwd) == nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("there is no snapshot")
		}
	}
	for name, r := range map[string]approval.Request{"agreed": agreed, "it looks": looks} {
		if out, ok := launch(t, turn, r, "greet web; cat a.txt"); !ok || !strings.HasSuffix(out, "Output:\nhello from web\na\n") {
			t.Errorf("%s: %s", name, out)
		}
	}
}
