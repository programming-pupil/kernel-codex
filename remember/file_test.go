package remember

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/execpolicy"
)

var day = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

// open is a File for a project /work/shop, in a folder of the test's.
func open(t *testing.T) *File {
	t.Helper()
	return reopen(t, Path(t.TempDir(), "/work/shop"))
}

func reopen(t *testing.T, path string) *File {
	t.Helper()
	f, err := Open(path, "/work/shop")
	if err != nil {
		t.Fatal(err)
	}
	f.now = func() time.Time { return day }
	return f
}

func keep(t *testing.T, f *File, lines ...string) {
	t.Helper()
	var words [][]string
	for _, l := range lines {
		words = append(words, strings.Fields(l))
	}
	if place, err := f.Keep(words, From{Session: "s-1", Call: "call_7"}); err != nil || place != f.path {
		t.Fatalf("keep %q: %q, %v", lines, place, err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestKeep: what the file says, to the letter, and that it says to who opens it next what was
// said yes to.
func TestKeep(t *testing.T) {
	f := open(t)
	keep(t, f, "git add", "git commit")
	keep(t, f, "make test")
	f.Rules().Rules = nil // that is a copy
	want := `# What you said yes to from now on, in /work/shop. kcodex adds to it as you do.
# It takes them for a little less than they say: for nothing outside of the project, for no other thing
# to do (make test deploy), nor with options like go test -exec. To take one back: kcodex execpolicy remove.
# What you write yourself goes in another file: default.rules, in the folder above.

# yes from now on: 2026-12-03, in session s-1, asked about call_7
prefix_rule(["git", "add"], decision = "allow")

# yes from now on: 2026-12-03, in session s-1, asked about call_7
prefix_rule(["git", "commit"], decision = "allow")

# yes from now on: 2026-12-03, in session s-1, asked about call_7
prefix_rule(["make", "test"], decision = "allow")
`
	if got := read(t, f.path); got != want {
		t.Errorf("the file says\n%s\nwant\n%s", got, want)
	}
	if fi, err := os.Stat(f.path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v: what one runs is nobody else's business", fi.Mode(), err)
	}
	for who, p := range map[string]*execpolicy.Policy{"who kept it": f.Rules(), "who comes next": reopen(t, f.path).Rules()} {
		for line, at := range map[string]string{"git add a.txt": ":7", "git commit -m x": ":10", "make test": ":13", "git push": ""} {
			h, ok := p.Allowed(strings.Fields(line), line)
			if ok != (at != "") || !strings.HasSuffix(h.At, at) {
				t.Errorf("%s: %s: %v, %q; want %q", who, line, ok, h.At, at)
			}
		}
	}
}

// TestKeepTwice: what is kept is not kept again; what begins with it, or it with that, is.
func TestKeepTwice(t *testing.T) {
	f := open(t)
	keep(t, f, "git commit")
	before := read(t, f.path)
	keep(t, f, "git commit")
	keep(t, reopen(t, f.path), "git commit", "git commit")
	if got := read(t, f.path); got != before {
		t.Errorf("it is there twice:\n%s", got)
	}
	keep(t, f, "make test lint", "make test", "make test")
	keep(t, f, "make test deploy") // which make test does not let run
	if n := strings.Count(read(t, f.path), `["make"`); n != 3 {
		t.Errorf("make is there %d times:\n%s", n, read(t, f.path))
	}
}

// TestKeepBeside: what somebody wrote into the file stays as it is, and the file the link leads
// to is the one that is written.
func TestKeepBeside(t *testing.T) {
	for name, text := range map[string]string{
		"comments":        "# mine\n\n\nprefix_rule([\"make\", [\"lint\", \"test\"]])  # both\n",
		"no newline":      `prefix_rule(["make", "lint"])`,
		"nothing":         "",
		"just a comment":  "# mine",
		"several lines":   "prefix_rule(\n    pattern = [\"make\", \"lint\"],\n    match = [\"make lint\"],\n)\n",
		"Windows":         "prefix_rule([\"make\", \"lint\"])\r\n",
		"the same, asked": "prefix_rule([\"git\", \"commit\"], decision = \"prompt\")\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := Path(t.TempDir(), "/work/shop")
			real := filepath.Join(t.TempDir(), "mine.rules")
			write(t, real, text)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, path); err != nil {
				t.Fatal(err)
			}
			keep(t, reopen(t, path), "git commit")
			got := read(t, real)
			if !strings.HasPrefix(got, text) {
				t.Errorf("it was\n%q\nand is\n%q", text, got)
			}
			if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
				t.Errorf("%v, %v: the link is gone", fi.Mode(), err)
			}
			if fi, err := os.Stat(real); err != nil || fi.Mode().Perm() != 0o644 {
				t.Errorf("%v, %v: another mode", fi.Mode(), err)
			}
			if reopen(t, path).Rules().Allow([]string{"git", "commit"}) == nil {
				t.Error("it is not kept")
			}
		})
	}
}

// TestWrong: a text that says anything but what it is to say does not take the place of the old.
func TestWrong(t *testing.T) {
	f := open(t)
	keep(t, f, "git commit")
	before := read(t, f.path)
	for name, text := range map[string]string{
		"one more": before + Text([]string{"git"}) + "\n", "another": strings.Replace(before, `"commit"`, `"push"`, 1), "none": "", "further down": "\n" + before,
		"forbidden": strings.Replace(before, `"allow"`, `"forbidden"`, 1),
	} {
		err := change(f.path, func(string, *execpolicy.Policy) (string, error) { return text, nil })
		if err == nil || !strings.Contains(err.Error(), "says something else") || read(t, f.path) != before {
			t.Errorf("%s: %v, and the file says\n%s", name, err, read(t, f.path))
		}
	}
}

// TestKeepFails: each of these has nothing kept, neither in the file, which stays as it was, nor
// in hand.
func TestKeepFails(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, f *File) (want string){
		"a mistake in it": func(t *testing.T, f *File) string {
			write(t, f.path, "prefix_rule([\"make\"\n")
			return "saved/shop-"
		},
		"no folder can be made": func(t *testing.T, f *File) string {
			write(t, filepath.Dir(filepath.Dir(f.path))+"/"+SavedDir, "a file")
			return SavedDir
		},
		"nothing can be written there": func(t *testing.T, f *File) string {
			if os.Getuid() == 0 {
				t.Skip("root writes everywhere")
			}
			dir := filepath.Dir(f.path)
			write(t, f.path, "# mine\n")
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			return "permission denied"
		},
		"a word no rule can have": func(_ *testing.T, f *File) string { return "what would be written is no good" },
	} {
		t.Run(name, func(t *testing.T) {
			f := open(t)
			want := spoil(t, f)
			before, _ := os.ReadFile(f.path)
			words := [][]string{{"git", "commit"}}
			if name == "a word no rule can have" {
				words = append(words, []string{"git", ""})
			}
			place, err := f.Keep(words, From{})
			if err == nil || place != "" || !strings.Contains(err.Error(), want) {
				t.Errorf("kept in %q, %v; want %q", place, err, want)
			}
			if after, _ := os.ReadFile(f.path); string(after) != string(before) {
				t.Errorf("the file was\n%s\nand is\n%s", before, after)
			}
			if f.Rules().Has(execpolicy.Allow) {
				t.Error("it runs all the same")
			}
			if left, _ := filepath.Glob(filepath.Dir(f.path) + "/.edit-*"); len(left) > 0 {
				t.Errorf("%q is left there", left)
			}
		})
	}
}

// TestOpenDoesNotReload: what others write there while a session is open is none of its.
func TestOpenDoesNotReload(t *testing.T) {
	f := open(t)
	keep(t, f, "make test")
	write(t, f.path, read(t, f.path)+"prefix_rule([\"rm\"])\n")
	keep(t, f, "git commit")
	if f.Rules().Allow([]string{"rm", "a.txt"}) != nil {
		t.Error("somebody wrote into the file, and the session goes by it")
	}
	if p := reopen(t, f.path).Rules(); p.Allow([]string{"rm", "a.txt"}) == nil || p.Allow([]string{"git", "commit"}) == nil {
		t.Error("one of the two lines is lost")
	}
}

// TestKeepAtOnce: several kcodex, each a process, keep some at the same time: all are there.
func TestKeepAtOnce(t *testing.T) {
	const processes, each = 4, 12
	if path := os.Getenv("REMEMBER_KEEP"); path != "" {
		f := reopen(t, path)
		for i := range each {
			keep(t, f, fmt.Sprintf("make %s-%d", os.Getenv("REMEMBER_WHO"), i))
		}
		return
	}
	f := open(t)
	var all []*exec.Cmd
	for who := range processes {
		c := exec.Command(os.Args[0], "-test.run=^TestKeepAtOnce$", "-test.timeout=1m")
		c.Env = append(os.Environ(), "REMEMBER_KEEP="+f.path, fmt.Sprintf("REMEMBER_WHO=p%d", who))
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		all = append(all, c)
	}
	for _, c := range all {
		if err := c.Wait(); err != nil {
			t.Error(err)
		}
	}
	p := reopen(t, f.path).Rules()
	for who := range processes {
		for i := range each {
			if w := []string{"make", fmt.Sprintf("p%d-%d", who, i)}; p.Allow(w) == nil {
				t.Errorf("%q is lost", w)
			}
		}
	}
	if len(p.Rules) != processes*each {
		t.Errorf("%d rules, want %d", len(p.Rules), processes*each)
	}
}

func TestRemove(t *testing.T) {
	f := open(t)
	keep(t, f, "git add")
	before := read(t, f.path)
	keep(t, f, "git commit")
	keep(t, f, "make test")
	all, err := List(f.path)
	if err != nil || len(all) != 3 || all[1].String() != "git commit" || all[1].Note != "yes from now on: 2026-12-03, in session s-1, asked about call_7" {
		t.Fatalf("%v, %v", all, err)
	}
	gone, err := Remove(f.path, []string{"git", "commit"})
	if err != nil || gone.String() != "git commit" || gone.Line != 10 || gone.Note != all[1].Note {
		t.Errorf("gone is %v, %v", gone, err)
	}
	if _, err := Remove(f.path, []string{"git", "commit"}); !errors.Is(err, ErrNotKept) {
		t.Errorf("gone twice: %v", err)
	}
	if _, err := Remove(f.path, []string{"git"}); !errors.Is(err, ErrNotKept) {
		t.Errorf("git is no rule: %v", err)
	}
	if _, err := Remove(f.path, []string{"make", "test"}); err != nil {
		t.Error(err)
	}
	if got := read(t, f.path); got != before {
		t.Errorf("there is left\n%s\nwant\n%s", got, before)
	}
	write(t, f.path, "# mine\n"+Text([]string{"make", "lint"})+"\n") // what somebody says above a rule is theirs
	if all, err := List(f.path); err != nil || len(all) != 1 || all[0].Note != "" {
		t.Errorf("%v, %v", all, err)
	}
	if _, err := Remove(f.path, []string{"make", "lint"}); err != nil || read(t, f.path) != "# mine\n" {
		t.Errorf("%v, and there is left %q", err, read(t, f.path))
	}
	write(t, f.path, "# mine\nprefix_rule([\"make\", \"lint\"]) # both\nprefix_rule([\"rm\"], decision = \"forbidden\")\n")
	if _, err := Remove(f.path, []string{"make", "lint"}); err == nil || !strings.Contains(err.Error(), ":2 was changed by hand") {
		t.Errorf("somebody's own line: %v", err)
	}
	if _, err := Remove(f.path, []string{"rm"}); !errors.Is(err, ErrNotKept) {
		t.Errorf("what is forbidden was never said yes to: %v", err)
	}
}

// TestKeepAndRemove goes at random: what the file says, what List says, and what runs, is what
// was kept and not taken out again. What a hand wrote in between is there at the end.
func TestKeepAndRemove(t *testing.T) {
	for seed := range uint64(40) {
		rnd := rand.New(rand.NewPCG(seed, 116))
		f := open(t)
		var want, hand []string
		for step := range 30 {
			target := fmt.Sprintf("make t%d", rnd.IntN(6))
			switch n := rnd.IntN(10); {
			case n < 5:
				keep(t, f, target)
				if !slices.Contains(want, target) {
					want = append(want, target)
				}
			case n < 8:
				_, err := Remove(f.path, strings.Fields(target))
				i := slices.Index(want, target)
				if (i >= 0) != (err == nil) {
					t.Fatalf("seed %d: remove %s: %v, and there is %q", seed, target, err, want)
				}
				if i >= 0 {
					want = slices.Delete(want, i, i+1)
					f = reopen(t, f.path)
				}
			default:
				if b, err := os.ReadFile(f.path); err == nil {
					line := fmt.Sprintf("# by hand %d", step)
					hand = append(hand, line)
					if text := string(b); text != "" && !strings.HasSuffix(text, "\n") {
						b = append(b, '\n')
					}
					write(t, f.path, string(b)+[]string{"", "\n", "\n\n"}[rnd.IntN(3)]+line+[]string{"", "\n"}[rnd.IntN(2)])
				}
			}
			all, err := List(f.path)
			if err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
			var got []string
			for _, k := range all {
				if got = append(got, k.String()); k.Note == "" {
					t.Errorf("seed %d: nobody knows where %s is from", seed, k)
				}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("seed %d, step %d: kept are %q, want %q\n%s", seed, step, got, want, read(t, f.path))
			}
			for i := range 6 {
				w := []string{"make", fmt.Sprintf("t%d", i)}
				if runs := reopen(t, f.path).Rules().Allow(w) != nil; runs != slices.Contains(want, strings.Join(w, " ")) {
					t.Fatalf("seed %d, step %d: %q runs: %v", seed, step, w, runs)
				}
			}
		}
		if b, err := os.ReadFile(f.path); err == nil {
			for _, line := range hand {
				if !strings.Contains(string(b)+"\n", line+"\n") {
					t.Errorf("seed %d: %q is gone", seed, line)
				}
			}
		}
	}
}

// TestText: a word comes back from the file as it went in.
func TestText(t *testing.T) {
	f := open(t)
	for _, w := range []string{`a"b.sh`, `a\b.sh`, `it's.sh`, `价格.sh`, `$x.sh`, `\n.sh`, `#.sh`, `a", "b.sh`, `{a}.sh`} {
		words := []string{"sh", "./" + w}
		if _, err := f.Keep([][]string{words}, From{}); err != nil {
			t.Errorf("%s: %v", w, err)
		} else if reopen(t, f.path).Rules().Allow(words) == nil {
			t.Errorf("%s is another word now:\n%s", w, read(t, f.path))
		}
	}
}

func TestPath(t *testing.T) {
	a, b := Path("/home/me/.kcodex/rules", "/work/shop"), Path("/home/me/.kcodex/rules", "/other/shop")
	if a == b || filepath.Dir(a) != "/home/me/.kcodex/rules/saved" || !strings.HasPrefix(filepath.Base(a), "shop-") {
		t.Errorf("%s and %s", a, b)
	}
	for _, project := range []string{"/", "/work/.hidden", "/work/a b\n", "/work/" + strings.Repeat("很长", 90)} {
		if name := filepath.Base(Path("/r", project)); strings.HasPrefix(name, ".") || strings.ContainsAny(name, " \n") || len(name) > 200 {
			t.Errorf("%q: %q", project, name)
		}
	}
}
