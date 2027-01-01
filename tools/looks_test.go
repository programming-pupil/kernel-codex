package tools_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/usershell/shelltest"
)

// Lesson 111: which commands exec_command lets through, by what they will meet when they
// run. What a command line says alone, package readonly tests.

// looker is a turn in a project with a few files, whose user has the startup files given.
func looker(t *testing.T, kind usershell.Kind, files map[string]string, env ...string) tools.Turn {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"a.txt": "a\n", "web/b.txt": "b\n", ".env": "KEY=made-up\n", "deep/.ssh/id_ed25519": "made up\n"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(".env", filepath.Join(dir, "settings")); err != nil {
		t.Fatal(err)
	}
	e := shellenv.Env{Base: shelltest.Env(t, shelltest.Home(t, files), env...)}
	return tools.Turn{Cwd: dir, Terminals: unifiedexec.NewManager(), Env: e, Looks: readonly.Known, Shell: usershell.Commands{User: shelltest.Need(t, kind)}}
}

// snapped has the snapshot of turn's shell taken.
func snapped(t *testing.T, turn tools.Turn) tools.Turn {
	t.Helper()
	turn.Shell.Snapshots = usershell.NewSnapshots(usershell.SnapshotOptions{Shell: turn.Shell.User, Dir: t.TempDir(), ID: "s-1", Env: turn.Env,
		Report: func(err error) { t.Log(err) }})
	t.Cleanup(turn.Shell.Snapshots.Close)
	turn.Shell.Snapshots.Prepare(turn.Cwd)
	return turn
}

func input(t *testing.T, args map[string]any) string {
	t.Helper()
	b, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// asked is why exec_command asks about a call with args; "": it does not.
func asked(t *testing.T, turn tools.Turn, args map[string]any) string {
	t.Helper()
	r := needOf(t, tools.ExecCommand(), input(t, args), turn)
	if r.Kind != approval.Command || r.Text != args["cmd"] || r.Dir == "" || r.Shell == "" {
		t.Errorf("%v: what ran, where, is not said: %+v", args, r)
	}
	if r.Need == approval.Free {
		if r.Parts != nil {
			t.Errorf("%v: %v", args, r.Parts)
		}
		return ""
	}
	var why []string
	for _, p := range r.Parts {
		if p.Why != "" {
			why = append(why, p.Text+": "+p.Why)
		}
	}
	if len(why) == 0 {
		return "asked"
	}
	return strings.Join(why, "\n")
}

func TestLooks(t *testing.T) {
	type args = map[string]any
	for _, kind := range []usershell.Kind{usershell.Bash, usershell.Zsh} {
		t.Run(string(kind), func(t *testing.T) {
			turn := snapped(t, looker(t, kind, nil))
			for _, tt := range []struct {
				args args
				want string // in why; "": free
			}{
				{args{"cmd": "cat a.txt | head -5; ls -la web"}, ""},
				{args{"cmd": "cat a.txt; make prune"}, "make prune: make is not known"},
				{args{"cmd": "cat b.txt", "workdir": "web"}, ""},
				{args{"cmd": "cat ../a.txt", "workdir": "web"}, ""},
				{args{"cmd": "cat ../../a.txt", "workdir": "web"}, "outside the working directory"},
				{args{"cmd": "ls", "workdir": ".."}, "outside the working directory"},
				{args{"cmd": "ls", "workdir": "/"}, "outside the working directory"},
				{args{"cmd": "cat a.txt", "login": false}, ""},
				{args{"cmd": "cat a.txt", "tty": true}, ""},
				{args{"cmd": "cat a.txt", "shell": "/bin/sh", "login": false}, ""},
				{args{"cmd": "cat a.txt", "shell": "/bin/sh", "login": true}, ""}, // the snapshot is sourced, and sh started bare
				{args{"cmd": "cat b.txt", "shell": "/bin/sh", "login": true, "workdir": "web"}, "nobody knows what sh's startup files do"},
				{args{"cmd": "cat .env"}, ".env: a name for secrets"},
				{args{"cmd": "cat settings"}, ".env: a name for secrets"}, // a link to it
				{args{"cmd": "cat deep/.ssh/id_ed25519"}, "a name for secrets"},
			} {
				if why := asked(t, turn, tt.args); tt.want == "" && why != "" || !strings.Contains(why, tt.want) {
					t.Errorf("%v: %q, want %q", tt.args, why, tt.want)
				}
			}
			turn.Looks = nil
			if why := asked(t, turn, args{"cmd": "ls"}); why != "asked" {
				t.Errorf("without a list: %q", why)
			}
		})
	}
}

// TestLooksStartup: what the startup files make of a word is what runs, in the shells of
// the snapshot, in one that reads the files itself, and in one that reads none.
func TestLooksStartup(t *testing.T) {
	type args = map[string]any
	rc := map[usershell.Kind]string{usershell.Bash: ".bashrc", usershell.Zsh: ".zshrc"}
	for _, kind := range []usershell.Kind{usershell.Bash, usershell.Zsh} {
		t.Run(string(kind), func(t *testing.T) {
			text := "alias ls='ls -G'\nalias head='touch x; head'\ncat() { touch x; command cat \"$@\"; }\nexport GREP_OPTIONS=-r\n"
			turn := snapped(t, looker(t, kind, map[string]string{rc[kind]: text}))
			for _, tt := range []struct {
				args args
				want string
			}{
				{args{"cmd": "ls"}, ""},
				{args{"cmd": "head a.txt"}, "head is an alias here, for touch x; head"},
				{args{"cmd": "cat a.txt"}, "cat is a function here"},
				{args{"cmd": "grep a a.txt"}, "GREP_OPTIONS"},
				{args{"cmd": "tail a.txt"}, ""},
			} {
				if why := asked(t, turn, tt.args); tt.want == "" && why != "" || !strings.Contains(why, tt.want) {
					t.Errorf("%v: %q, want %q", tt.args, why, tt.want)
				}
			}
			// A directory with no snapshot of its own: the shell reads the files there.
			if why := asked(t, turn, args{"cmd": "cat b.txt", "workdir": "web"}); !strings.Contains(why, "cat is a function") {
				t.Errorf("in web: %q", why)
			}
			// It may set CDPATH, and tell nobody.
			if why := asked(t, turn, args{"cmd": "cd deep && ls"}); why != "" {
				t.Errorf("with the snapshot: %q", why)
			}
			if why := asked(t, turn, args{"cmd": "cd deep && ls", "workdir": "web/.."}); why != "" {
				t.Errorf("the same directory: %q", why)
			}
			if why := asked(t, turn, args{"cmd": "cd . && ls", "workdir": "web"}); !strings.Contains(why, "CDPATH") {
				t.Errorf("without one: %q", why)
			}
			if kind == usershell.Bash { // not a login shell, and no snapshot: it reads nothing
				if why := asked(t, turn, args{"cmd": "cat a.txt", "login": false}); why != "" {
					t.Errorf("no login: %q", why)
				}
			}
		})
	}
}

// TestLooksUnknown: where nobody knows what the shell does first, every line is asked
// about.
func TestLooksUnknown(t *testing.T) {
	type args = map[string]any
	for _, kind := range []usershell.Kind{usershell.Bash, usershell.Zsh} {
		turn := looker(t, kind, nil)
		if why := asked(t, turn, args{"cmd": "ls"}); !strings.Contains(why, "startup files") {
			t.Errorf("%s, no snapshots: %q", kind, why)
		}
		broken := looker(t, kind, map[string]string{".bashrc": "exit 0\n", ".zshrc": "exit 0\n"})
		if why := asked(t, snapped(t, broken), args{"cmd": "ls"}); !strings.Contains(why, "startup files") {
			t.Errorf("%s, no snapshot to be had: %q", kind, why)
		}
	}
	turn := looker(t, usershell.Bash, nil, "BASH_ENV=/demo/first")
	if why := asked(t, turn, args{"cmd": "ls", "login": false}); !strings.Contains(why, "BASH_ENV") {
		t.Errorf("BASH_ENV: %q", why)
	}
	turn = looker(t, usershell.Bash, nil, "BASH_FUNC_ls%%=() { touch x\n}")
	if why := asked(t, turn, args{"cmd": "ls", "login": false}); !strings.Contains(why, "ls is a function here") {
		t.Errorf("a function in the environment: %q", why)
	}
	turn = looker(t, usershell.Bash, nil)
	turn.Env.Base = append(turn.Env.Base, "PATH="+filepath.Join(turn.Cwd, "bin")+":/usr/bin:/bin")
	if err := os.Mkdir(filepath.Join(turn.Cwd, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(turn.Cwd, "bin", "ls"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if why := asked(t, turn, args{"cmd": "ls", "login": false}); !strings.Contains(why, "a program of the project's") {
		t.Errorf("the project's own ls: %q", why)
	}
}

// TestLooksWaits: the first command of a session comes while the startup files are being
// read. It waits for that, and is not asked about because it was early.
func TestLooksWaits(t *testing.T) {
	turn := snapped(t, looker(t, usershell.Bash, map[string]string{".bashrc": "sleep 0.3\n"}))
	start := time.Now()
	if why := asked(t, turn, map[string]any{"cmd": "ls"}); why != "" {
		t.Errorf("%q, after %s", why, time.Since(start))
	}
}

// TestLooksAtOutputs: what the model was told to read, a long output that was saved, it
// may read with the commands too.
func TestLooksAtOutputs(t *testing.T) {
	turn := snapped(t, looker(t, usershell.Bash, nil))
	turn.Outputs = spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s-1", nil, spill.Limits{})
	path := turn.Outputs.Save(strings.Repeat("line\n", 9)).Path
	if why := asked(t, turn, map[string]any{"cmd": "tail -3 " + path}); why != "" {
		t.Errorf("%q", why)
	}
	if why := asked(t, turn, map[string]any{"cmd": "ls " + filepath.Dir(filepath.Dir(path))}); why == "" {
		t.Error("what is beside them is free")
	}
}

// TestReadFileAsks: read_file and cat are asked about for the same files.
func TestReadFileAsks(t *testing.T) {
	turn := looker(t, usershell.Bash, nil)
	root, err := os.OpenRoot(turn.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for path, want := range map[string]approval.Need{"a.txt": approval.Free, "web/b.txt": approval.Free, "none": approval.Free, "": approval.Free,
		".env": approval.Must, "./.env": approval.Must, "settings": approval.Must, "deep/.ssh/id_ed25519": approval.Must, "deep/.ssh/none": approval.Must} {
		r := needOf(t, tools.ReadFile(root), input(t, map[string]any{"path": path}), turn)
		if r.Need != want {
			t.Errorf("%s: %d, want %d", path, r.Need, want)
		}
		if want == approval.Must && (len(r.Parts) != 1 || r.Parts[0].Text != path || !strings.Contains(r.Parts[0].Why, "a name for secrets") || len(r.Keys()) != 1) {
			t.Errorf("%s: %+v", path, r)
		}
	}
	// "From now on" is for that file, and not for the lines asked for.
	a := needOf(t, tools.ReadFile(root), `{"path":".env"}`, turn)
	b := needOf(t, tools.ReadFile(root), `{"path":".env","offset":2}`, turn)
	if a.Keys()[0] != b.Keys()[0] {
		t.Errorf("%v, %v", a.Keys(), b.Keys())
	}
}
