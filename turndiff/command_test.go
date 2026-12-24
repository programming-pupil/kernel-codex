//go:build unix

package turndiff

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/internal/gittest"
)

// ran has a shell run line, in dir/in, the way exec_command does.
func ran(in, line string) step {
	return func(t *testing.T, tr *Tracker, dir string) {
		t.Helper()
		at := filepath.Join(dir, in)
		done := tr.Command(at, line)
		cmd := exec.Command("/bin/sh", "-c", line)
		cmd.Dir = at
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", line, err, out)
		}
		done(false)
	}
}

// What a command does to the files its line names is in the diff.
func TestCommand(t *testing.T) {
	before := map[string]string{"a.txt": "1\n2\n3\n", "b.txt": "bee\n", "sub/c.txt": "sea\n", "sub/a b.txt": "x\n"}
	for _, tt := range []struct {
		name string
		step step
		want string
	}{
		{"writes", ran("", "echo 4 >>a.txt"), "M a.txt +1 -0"},
		{"in a script", ran("", "for f in 'a.txt' 'b.txt'; do\n  echo x > \"$f\"\ndone"), "M a.txt +1 -3\nM b.txt +1 -1"},
		{"makes one", ran("", "mkdir new && cat > new/d.txt <<'EOF'\nd\nEOF"), "A new/d.txt +1 -0"},
		{"removes", ran("", "rm ./a.txt"), "D a.txt +0 -3"},
		{"moves", ran("", "mv a.txt sub/z.txt"), "R sub/z.txt from a.txt +0 -0"},
		{"in another directory", ran("", "cd sub && echo x >> c.txt"), "M sub/c.txt +1 -0"},
		{"run in one", ran("sub", "echo x >> ../a.txt; echo x >> c.txt"), "M a.txt +1 -0\nM sub/c.txt +1 -0"},
		{"by the whole path", func(t *testing.T, tr *Tracker, dir string) { ran("", "echo x >> "+dir+"/a.txt")(t, tr, dir) }, "M a.txt +1 -0"},
		{"a name with a space", ran("sub", `echo y >> "a b.txt"`), "M sub/a b.txt +1 -0"},
		{"after an =", ran("", "echo x | dd of=a.txt 2>&1"), "M a.txt +1 -3"},

		{"only reads", ran("", "cat a.txt b.txt sub/c.txt"), ""},
		{"writes the same", ran("", "cp a.txt t && mv t a.txt"), ""},
		{"does not name it", ran("", "echo x | tee *.txt"), ""},
		{"no text", ran("", `printf 'a\0b' > out.bin`), ""}, // a program built: git apply could not take it back
		{"in .git", ran("", "echo x > .git/x"), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, text := range before {
				put(t, dir, name, text)
			}
			gittest.Commit(t, dir)
			var last Diff
			tr := New(dir, func(d Diff) { last = d })
			tt.step(t, tr, dir)
			if got := strings.ReplaceAll(list(last), ", other", ""); got != tt.want {
				t.Errorf("the turn changed:\n%s\nwant:\n%s", got, tt.want)
			}
			for _, f := range last.Files {
				if !f.Other {
					t.Errorf("%s: a patch did it, says the diff", f.Path)
				}
			}
			if last.Text == "" {
				return
			}
			put(t, dir, ".git/turn.diff", last.Text)
			gittest.Run(t, dir, "apply", "-R", "--whitespace=nowarn", ".git/turn.diff")
			if got := tree(t, dir); !maps.Equal(got, before) {
				t.Errorf("taken back, the files are\n%q, want\n%q", got, before)
			}
		})
	}
}

// Commands and patches in one turn add up to one diff.
func TestCommandsAndPatches(t *testing.T) {
	for _, tt := range []struct {
		name  string
		steps []step
		want  string
	}{
		{"a patch, then a command", []step{
			patched("*** Update File: a", "@@", "-1", "+one"), ran("", "echo 4 >> a")}, "M a +2 -1, other"},
		{"a command, then a patch", []step{
			ran("", "echo 4 >> a"), patched("*** Update File: a", "@@", "-1", "+one")}, "M a +2 -1, other"},
		{"a command only reads what a patch changed", []step{
			patched("*** Update File: a", "@@", "-1", "+one"), ran("", "cat a")}, "M a +1 -1"},
		{"a patch moves it, then mv", []step{
			patched("*** Update File: a", "*** Move to: b", "@@", "-1", "+one"), ran("", "mv b c")}, "R c from a +1 -1, other"},
		{"back to what it was", []step{ran("", "echo 4 >> a"), ran("", "echo 1 > a; echo 2 >> a")}, ""},
		{"the user, after a command read it", []step{ran("", "cat a"), elsewhere("a", "mine\n")}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			put(t, dir, "a", "1\n2\n")
			var last Diff
			tr := New(dir, func(d Diff) { last = d })
			for _, step := range tt.steps {
				step(t, tr, dir)
			}
			tr.Finish()
			if got := list(last); got != tt.want {
				t.Errorf("the turn changed:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// Two commands run at once, and name one file: it is told from what it was
// before the first. A command that runs on is looked at again as the turn
// ends.
func TestCommandsAtOnce(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "a", "1\n")
	var last Diff
	tr := New(dir, func(d Diff) { last = d })
	one := tr.Command(dir, "one a")
	put(t, dir, "a", "1\n2\n")
	two := tr.Command(dir, "two a log")
	put(t, dir, "a", "1\n2\n3\n")
	two(true)
	if got, want := list(last), "M a +2 -0, other"; got != want {
		t.Errorf("after the second: %q, want %q", got, want)
	}
	one(false)
	put(t, dir, "log", "x\n")
	tr.Finish()
	if got, want := list(last), "M a +2 -0, other\nA log +1 -0, other"; got != want {
		t.Errorf("at the end: %q, want %q", got, want)
	}
	if last.Commands != 2 {
		t.Errorf("%d commands, want 2", last.Commands)
	}
}

// Nothing outside the repository is looked at, nor what is large; and a
// long script takes no time.
func TestNamed(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put(t, dir, "repo/.git/HEAD", "")
	put(t, dir, "repo/Main.go", "x\n")
	put(t, dir, "repo/sub/y.go", "y\n")
	put(t, dir, "out.log", "")
	tr := New(filepath.Join(dir, "repo"), nil)
	tr.setRoot()
	named := func(line string) string {
		var names []string
		for _, p := range tr.named(filepath.Join(dir, "repo"), line) {
			if _, err := os.Lstat(p); err == nil {
				names = append(names, tr.name(p))
			}
		}
		return strings.Join(names, " ")
	}
	for line, want := range map[string]string{
		"go vet Main.go > ../out.log 2> " + dir + "/out.log": "Main.go",
		"cat .git/HEAD .git":                    "",
		"cd sub; vi y.go,Main.go":               "Main.go sub/y.go",
		"vi Main.go ./Main.go":                  "Main.go",
		"python3 -c \"open('Main.go').read()\"": "Main.go",
		"":                                      "",
	} {
		if got := named(line); got != want {
			t.Errorf("%s\nnames %q, want %q", line, got, want)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "repo/main.go")); err == nil {
		if got := named("sed -i s/main/Main/ Main.go main.go"); got != "Main.go" {
			t.Errorf("one file by two names: %q", got)
		}
	}

	var long strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&long, "w%d ", i)
	}
	if got := len(tr.named(dir+"/repo", long.String())); got != maxNames {
		t.Errorf("%d names of 5000 are looked up, want %d", got, maxNames)
	}
	put(t, dir, "repo/big", strings.Repeat("x", maxWatched+1))
	tr.Command(dir+"/repo", "touch big")
	if len(tr.watched) != 1 { // touch
		t.Errorf("watched: %v", tr.watched)
	}
}
