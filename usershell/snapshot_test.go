//go:build unix

package usershell_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/usershell/shelltest"
)

// Real shells, bash and zsh, each in a home of the test's (shelltest).

// rc is the startup file a terminal's shell of each kind reads.
var rc = map[usershell.Kind]string{usershell.Bash: ".bashrc", usershell.Zsh: ".zshrc"}

// both runs f for bash and for zsh.
func both(t *testing.T, f func(t *testing.T, sh usershell.Shell)) {
	for _, k := range []usershell.Kind{usershell.Bash, usershell.Zsh} {
		t.Run(string(k), func(t *testing.T) { f(t, shelltest.Need(t, k)) })
	}
}

// snapshots are the snapshots of a session whose user has text as the
// startup file of sh, and more in the environment.
type snapshots struct {
	*usershell.Snapshots
	sh       usershell.Shell
	dir, cwd string // the snapshots', the session's
	env      shellenv.Env
	reported chan error
	home     string
}

func take(t *testing.T, sh usershell.Shell, text string, policy shellenv.Policy, more ...string) *snapshots {
	t.Helper()
	home := shelltest.Home(t, map[string]string{rc[sh.Kind]: text})
	s := &snapshots{sh: sh, home: home, cwd: t.TempDir(), dir: filepath.Join(t.TempDir(), "shell_snapshots"),
		env: shellenv.Env{Policy: policy, Base: shelltest.Env(t, home, more...)}, reported: make(chan error, 9)}
	s.Snapshots = usershell.NewSnapshots(usershell.SnapshotOptions{Shell: sh, Dir: s.dir, ID: "s-1", Env: s.env,
		Report: func(err error) { s.reported <- err }})
	t.Cleanup(s.Close)
	s.Prepare(s.cwd)
	return s
}

// ready waits for the snapshot.
func (s *snapshots) ready(t *testing.T) *usershell.Snapshot {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if n := s.Ready(s.cwd); n != nil {
			return n
		}
		select {
		case err := <-s.reported:
			t.Fatal("no snapshot:", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("no snapshot")
		}
	}
}

// text is what the one file there is says.
func (s *snapshots) text(t *testing.T) string {
	t.Helper()
	s.ready(t)
	files, _ := filepath.Glob(filepath.Join(s.dir, "*"))
	if len(files) != 1 {
		t.Fatalf("files: %q", files)
	}
	b, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// run runs args as a command of the session, and returns what it writes.
func (s *snapshots) run(t *testing.T, args []string) string {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = s.cwd
	s.env.Set(cmd, shellenv.Command{Defaults: [][2]string{{"TERM", "dumb"}}})
	shelltest.Guard(t, cmd.Env)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return out.String() + "exit " + strconv.Itoa(exit.ExitCode())
	}
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

const setUp = `echo "welcome back"
export DEMO_TOOLS=/demo/bin
export PATH="/demo/bin:$PATH"
export TERM=xterm-kitty
export DEMO_QUOTED="it's
two lines"
alias hi='echo alias says hi'
greet() { echo "function says hi, $1"; }
`

// TestSnapshot: a command has what the startup file set up, its line read
// after the aliases are there, and what kcodex sets stands.
func TestSnapshot(t *testing.T) {
	both(t, func(t *testing.T, sh usershell.Shell) {
		s := take(t, sh, setUp, shellenv.Policy{})
		n := s.ready(t)
		for _, tt := range []struct{ line, want string }{
			{"hi", "alias says hi\n"},
			{"greet you", "function says hi, you\n"},
			{"hi\ngreet you | tr a-z A-Z", "alias says hi\nFUNCTION SAYS HI, YOU\n"},
			{`echo "$DEMO_TOOLS $TERM"`, "/demo/bin dumb\n"},
			{`echo "$DEMO_QUOTED"`, "it's\ntwo lines\n"},
			{`echo "${PATH%%:*} $#"`, "/demo/bin 0\n"},
			{"echo 'it'\\''s'; exit 3", "it's\nexit 3"},
		} {
			if got := s.run(t, n.Args(sh, tt.line, [][2]string{{"TERM", "dumb"}})); got != tt.want {
				t.Errorf("%s: got %q, want %q", tt.line, got, tt.want)
			}
		}
		if got := s.run(t, n.Args(sh, "echo $TERM", nil)); got != "xterm-kitty\n" {
			t.Errorf("TERM not set again: %q", got)
		}
	})
}

// TestSnapshotOtherShell: a command in another shell has the variables;
// a function of zsh's is nothing sh can read.
func TestSnapshotOtherShell(t *testing.T) {
	both(t, func(t *testing.T, sh usershell.Shell) {
		s := take(t, sh, setUp, shellenv.Policy{})
		n, other := s.ready(t), sh.Named("sh")
		if got := s.run(t, n.Args(other, `echo "$DEMO_TOOLS $TERM"`, [][2]string{{"TERM", "dumb"}})); got != "/demo/bin dumb\n" {
			t.Errorf("got %q", got)
		}
		if got := s.run(t, n.Args(other, "greet you 2>/dev/null; exit 4", nil)); got != "exit 4" {
			t.Errorf("got %q", got)
		}
	})
}

// TestSnapshotPersonOnly: a file that stops at once unless a person is at
// the shell, as Debian's ~/.bashrc does, is read all the same.
func TestSnapshotPersonOnly(t *testing.T) {
	both(t, func(t *testing.T, sh usershell.Shell) {
		s := take(t, sh, "case $- in *i*) ;; *) return;; esac\n"+setUp, shellenv.Policy{})
		if got := s.run(t, s.ready(t).Args(sh, "hi", nil)); got != "alias says hi\n" {
			t.Errorf("got %q", got)
		}
	})
}

// TestSnapshotOptions: a function written with an option on is read back,
// and works; the options that make a shell stop, or show what it runs, do
// not reach a command.
func TestSnapshotOptions(t *testing.T) {
	on := map[usershell.Kind]string{
		usershell.Bash: "shopt -s extglob\nset -o noclobber\nset -o nounset\n",
		usershell.Zsh:  "setopt extendedglob ksh_glob noclobber nounset\n",
	}
	both(t, func(t *testing.T, sh usershell.Shell) {
		s := take(t, sh, on[sh.Kind]+"digits() { case $1 in +([0-9])) echo yes;; *) echo no;; esac; }\n", shellenv.Policy{})
		n := s.ready(t)
		if got := s.run(t, n.Args(sh, "digits 123; digits x1; echo \"[$DEMO_NOT_SET]\"", nil)); got != "yes\nno\n[]\n" {
			t.Errorf("got %q", got)
		}
		if got := s.run(t, n.Args(sh, "echo 1 > f; echo 2 > f; cat f", nil)); !strings.HasSuffix(got, "\n1\n") {
			t.Errorf("noclobber did not come along: %q", got)
		}
	})
}

// TestSnapshotNamesake: an alias with the name of a function, which a
// shell that has both runs in place of it, does not get in the way of
// reading the function back.
func TestSnapshotNamesake(t *testing.T) {
	both(t, func(t *testing.T, sh usershell.Shell) {
		s := take(t, sh, "pick() { echo function; }\nalias pick='echo alias'\n", shellenv.Policy{})
		if got := s.run(t, s.ready(t).Args(sh, "pick; \\pick", nil)); got != "alias\nfunction\n" {
			t.Errorf("got %q", got)
		}
	})
}

// TestSnapshotFile: what is written down, and what not.
func TestSnapshotFile(t *testing.T) {
	both(t, func(t *testing.T, sh usershell.Shell) {
		s := take(t, sh, `export DEMO_API_KEY=made-up-by-the-file
export DEMO_REGION=eu-1
export DEMO_CHANGED=after
export DEMO_LOCALE=file
export DEMO_COPY="copy of $DEMO_HIDDEN."
unset DEMO_GONE
export UID
hello() { echo made-up-in-a-function; }
cd /
`, shellenv.Policy{Exclude: []string{"*API_KEY", "DEMO_HIDDEN"}, Set: map[string]string{"DEMO_LOCALE": "policy"}},
			"DEMO_INHERITED=made-up-inherited", "DEMO_CHANGED=before", "DEMO_GONE=1", "DEMO_HIDDEN=made-up-hidden", "TERM_SESSION_ID=window")
		text := s.text(t)
		for _, want := range []string{`export DEMO_REGION='eu-1'`, `export DEMO_CHANGED='after'`, "unset DEMO_GONE\n",
			`export DEMO_COPY='copy of .'`, "made-up-in-a-function"} {
			if !strings.Contains(text, want) {
				t.Errorf("not in the file: %s", want)
			}
		}
		// The system's files may define functions that speak of HOME and PWD.
		for _, not := range []string{"made-up-by-the-file", "made-up-inherited", "made-up-hidden", "DEMO_LOCALE",
			"export HOME=", "export PWD", "export OLDPWD", "export TERM_SESSION_ID"} {
			if strings.Contains(text, not) {
				t.Errorf("in the file: %s", not)
			}
		}
		got := s.run(t, s.ready(t).Args(sh, `echo "$DEMO_INHERITED $DEMO_LOCALE ${DEMO_GONE-gone} ${DEMO_API_KEY-none}"; pwd -P`, nil))
		cwd, _ := filepath.EvalSymlinks(s.cwd)
		if want := "made-up-inherited policy gone none\n" + cwd + "\n"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

// TestSnapshotMode: only the user can read the file.
func TestSnapshotMode(t *testing.T) {
	both(t, func(t *testing.T, sh usershell.Shell) {
		s := take(t, sh, setUp, shellenv.Policy{})
		s.ready(t)
		files, _ := filepath.Glob(filepath.Join(s.dir, "s-1.*.sh"))
		if len(files) != 1 {
			t.Fatalf("files: %q", files)
		}
		for path, want := range map[string]os.FileMode{s.dir: 0o700, files[0]: 0o600} {
			if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != want {
				t.Errorf("%v, %v, want %v", fi.Mode().Perm(), err, want)
			}
		}
		s.Close()
		if _, err := os.Stat(files[0]); !os.IsNotExist(err) {
			t.Error("still there after Close:", err)
		}
		s.Prepare(s.cwd)
		if s.Ready(s.cwd) != nil {
			t.Error("a snapshot after Close")
		}
	})
}

// TestSnapshotPerDirectory: a snapshot is for the directory it was taken
// in, and none below it.
func TestSnapshotPerDirectory(t *testing.T) {
	sh := shelltest.Need(t, usershell.Bash)
	s := take(t, sh, `export DEMO_WHERE="${PWD##*/}"`, shellenv.Policy{})
	first := s.ready(t)
	below := filepath.Join(s.cwd, "below")
	if err := os.Mkdir(below, 0o755); err != nil {
		t.Fatal(err)
	}
	if s.Ready(below) != nil {
		t.Error("the session's snapshot for a directory below it")
	}
	was := filepath.Base(s.cwd)
	s.cwd = below
	s.Prepare(below) // the session moved there
	if got := s.run(t, s.ready(t).Args(sh, "echo $DEMO_WHERE", nil)); got != "below\n" {
		t.Errorf("got %q", got)
	}
	s.cwd = filepath.Dir(below)
	if n := s.ready(t); n != first {
		t.Errorf("back in %s: another snapshot", was)
	}
}

// TestSnapshotGone: a snapshot another session took for a left one is
// not used, and the next turn takes it again.
func TestSnapshotGone(t *testing.T) {
	sh := shelltest.Need(t, usershell.Bash)
	s := take(t, sh, setUp, shellenv.Policy{})
	s.ready(t)
	files, _ := filepath.Glob(filepath.Join(s.dir, "*.sh"))
	if err := os.Remove(files[0]); err != nil {
		t.Fatal(err)
	}
	if s.Ready(s.cwd) != nil {
		t.Error("a snapshot whose file is gone")
	}
	s.Prepare(s.cwd)
	if got := s.run(t, s.ready(t).Args(sh, "hi", nil)); got != "alias says hi\n" {
		t.Errorf("got %q", got)
	}
}

// TestSnapshotLeavesNothingRunning: what a startup file left running in
// the background is killed once the snapshot is taken, and does not hold
// it up; Close kills a shell whose files never end.
func TestSnapshotLeavesNothingRunning(t *testing.T) {
	both(t, func(t *testing.T, sh usershell.Shell) {
		s := take(t, sh, "sleep 60 &\necho $! > ~/pid\n", shellenv.Policy{})
		start := time.Now()
		s.ready(t)
		if d := time.Since(start); d > 15*time.Second {
			t.Errorf("took %v", d)
		}
		gone(t, filepath.Join(s.home, "pid"))

		s = take(t, sh, "echo $$ > ~/pid\nsleep 60\n", shellenv.Policy{})
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if b, _ := os.ReadFile(filepath.Join(s.home, "pid")); bytes.HasSuffix(b, []byte("\n")) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the shell did not start")
			}
		}
		s.Close()
		gone(t, filepath.Join(s.home, "pid"))
		if files, _ := filepath.Glob(filepath.Join(s.dir, "*")); len(files) > 0 {
			t.Errorf("left: %q", files)
		}
		select {
		case err := <-s.reported:
			t.Error("reported, for a session that is over:", err)
		default:
		}
	})
}

// gone waits, 2 s at most, for the process whose id is in the file at path
// to be gone: a killed one is there until it is reaped.
func gone(t *testing.T, path string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(2 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("still running")
		}
	}
}

// TestNoSnapshot: startup files that end the shell, or turn it into
// another program, leave no snapshot, no file, and a reason.
func TestNoSnapshot(t *testing.T) {
	both(t, func(t *testing.T, sh usershell.Shell) {
		for _, text := range []string{"exit 0\n", "exec cat\n"} {
			s := take(t, sh, text, shellenv.Policy{})
			select {
			case err := <-s.reported:
				if !strings.Contains(err.Error(), "ended before") {
					t.Errorf("%q: %v", text, err)
				}
			case <-time.After(20 * time.Second):
				t.Fatalf("%q: nothing reported", text)
			}
			if s.Ready(s.cwd) != nil {
				t.Errorf("%q: a snapshot", text)
			}
			if files, _ := filepath.Glob(filepath.Join(s.dir, "*")); len(files) > 0 {
				t.Errorf("%q: left %q", text, files)
			}
		}
	})
}

// TestSnapshotNoTerminal: the files do not hear which window of
// Terminal.app kcodex runs in: /etc/zshrc would restore that window's
// session, and write down another as the shell ends.
func TestSnapshotNoTerminal(t *testing.T) {
	both(t, func(t *testing.T, sh usershell.Shell) {
		s := take(t, sh, "export WINDOW=${TERM_SESSION_ID-none}\n", shellenv.Policy{}, "TERM_SESSION_ID=w0t0p0")
		if got := s.text(t); !strings.Contains(got, "export WINDOW='none'\n") || strings.Contains(got, "export TERM_SESSION_ID") {
			t.Errorf("got\n%s", got)
		}
	})
}

// TestNoSnapshotUnreadable: a snapshot no shell can read back is none: a
// variable zsh lets nobody set, exported.
func TestNoSnapshotUnreadable(t *testing.T) {
	s := take(t, shelltest.Need(t, usershell.Zsh), "export ZSH_SUBSHELL\n", shellenv.Policy{})
	select {
	case err := <-s.reported:
		if !strings.Contains(err.Error(), "cannot read back") {
			t.Error(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("nothing reported")
	}
	if files, _ := filepath.Glob(filepath.Join(s.dir, "*")); s.Ready(s.cwd) != nil || len(files) > 0 {
		t.Errorf("a snapshot, or its file: %q", files)
	}
}

// TestNoSnapshotsForSh: sh has none, and a nil Snapshots does nothing.
func TestNoSnapshotsForSh(t *testing.T) {
	s := usershell.NewSnapshots(usershell.SnapshotOptions{Shell: usershell.Shell{Kind: usershell.Sh, Path: "/bin/sh"}, Dir: t.TempDir(), ID: "s-1"})
	if s != nil {
		t.Error("snapshots for sh")
	}
	s.Prepare("")
	if s.Ready("") != nil {
		t.Error("a snapshot of nothing")
	}
	s.Close()
}
