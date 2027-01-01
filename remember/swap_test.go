package remember

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// swap is Swap, of lines.
func swap(f *File, add []string, take ...string) error {
	var in []Counted
	for i, l := range add {
		in = append(in, Counted{Words: strings.Fields(l), Times: 3 + i})
	}
	var out [][]string
	for _, l := range take {
		out = append(out, strings.Fields(l))
	}
	return f.Swap(in, out)
}

// rules are what f goes by, and what whoever opens the file next goes by: that is the same, or it is an
// error.
func rules(t *testing.T, f *File) string {
	t.Helper()
	say := func(f *File) string {
		var all []string
		for _, r := range f.Rules().Rules {
			all = append(all, r.String())
		}
		return strings.Join(all, ", ")
	}
	got := say(f)
	if next := say(reopen(t, f.path)); next != got {
		t.Errorf("here it is %q, and for the next one %q", got, next)
	}
	return got
}

// TestSwap: some go, some come, in one step, which can be taken back; each says since when it is there, and why.
func TestSwap(t *testing.T) {
	f := open(t)
	keep(t, f, "make test", "npm run build", "make lint")
	was := read(t, f.path)
	if err := swap(f, []string{"go test", "make test"}, "npm run build", "make docs"); err != nil { // make docs somebody took out meanwhile; make test is there
		t.Fatal(err)
	}
	if got := rules(t, f); got != "make test, make lint, go test" {
		t.Errorf("there are %s", got)
	}
	if text := read(t, f.path); !strings.HasSuffix(text, "\n\n# yes from now on: 2026-12-03, for you had said yes to it 3 times\n"+Text([]string{"go", "test"})+"\n") {
		t.Error(text)
	}
	all, err := List(f.path)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range all {
		if since, ok := k.Since(); !ok || !since.Equal(time.Date(2026, 12, 3, 0, 0, 0, 0, time.Local)) || !k.Ours {
			t.Errorf("%s: since %v, %v; ours %v", k, since, ok, k.Ours)
		}
	}
	if fi, err := os.Stat(Before(f.path)); err != nil || fi.Mode().Perm()&0o077 != 0 {
		t.Errorf("%v, %v", fi, err)
	}
	if err := f.Undo(); err != nil {
		t.Fatal(err)
	}
	if text := read(t, f.path); text != was {
		t.Errorf("it is not as it was:\n%s\nbut\n%s", was, text)
	}
	if got := rules(t, f); got != "make test, npm run build, make lint" {
		t.Errorf("there are %s", got)
	}
	if err := f.Undo(); !errors.Is(err, ErrNoBefore) {
		t.Errorf("once more: %v", err)
	}
}

// TestSwapFirst: there is no file yet, and after Undo there is nothing in it.
func TestSwapFirst(t *testing.T) {
	f := open(t)
	if err := f.Undo(); !errors.Is(err, ErrNoBefore) {
		t.Errorf("there was nothing: %v", err)
	}
	if err := swap(f, []string{"make test"}); err != nil {
		t.Fatal(err)
	}
	if got := rules(t, f); got != "make test" || !strings.HasPrefix(read(t, f.path), "# What you said yes to from now on, in /work/shop") {
		t.Errorf("there are %s:\n%s", got, read(t, f.path))
	}
	if err := f.Undo(); err != nil || rules(t, f) != "" {
		t.Errorf("%v: %s", err, rules(t, f))
	}
}

// TestSwapNothing: what changes nothing writes nothing, and leaves the way back to the change before.
func TestSwapNothing(t *testing.T) {
	f := open(t)
	keep(t, f, "make test", "make lint")
	was := read(t, f.path)
	if err := swap(f, nil, "make lint"); err != nil {
		t.Fatal(err)
	}
	if err := swap(f, []string{"make test"}, "make lint"); err != nil {
		t.Fatal(err)
	}
	if err := f.Undo(); err != nil || read(t, f.path) != was {
		t.Errorf("%v:\n%s", err, read(t, f.path))
	}
}

// TestUndoTooLate: who said yes to something since, or wrote in the file, does not lose that.
func TestUndoTooLate(t *testing.T) {
	for name, since := range map[string]func(t *testing.T, f *File){
		"a yes":    func(t *testing.T, f *File) { keep(t, f, "go vet") },
		"a remove": func(t *testing.T, f *File) { must2(t, f.path, "make test") },
		"a hand":   func(t *testing.T, f *File) { write(t, f.path, read(t, f.path)+"# mine\n") },
	} {
		f := open(t)
		keep(t, f, "make test", "make lint")
		if err := swap(f, nil, "make lint"); err != nil {
			t.Fatal(err)
		}
		since(t, f)
		now := read(t, f.path)
		err := f.Undo()
		if err == nil || !strings.Contains(err.Error(), "was written to since") || !strings.Contains(err.Error(), Before(f.path)) {
			t.Errorf("%s since: %v", name, err)
		}
		if read(t, f.path) != now {
			t.Errorf("%s since: it was changed all the same", name)
		}
		if !strings.Contains(read(t, Before(f.path)), "make\", \"lint") {
			t.Errorf("%s since: what it was before is gone", name)
		}
	}
}

func must2(t *testing.T, path, words string) {
	t.Helper()
	if _, err := Remove(path, strings.Fields(words)); err != nil {
		t.Fatal(err)
	}
}

// TestSwapByHand: a line that somebody changed stays, and so does all the rest.
func TestSwapByHand(t *testing.T) {
	f := open(t)
	keep(t, f, "make test", "make lint")
	write(t, f.path, strings.Replace(read(t, f.path), Text([]string{"make", "lint"}), Text([]string{"make", "lint"})+" # me", 1))
	all, err := List(f.path)
	if err != nil || len(all) != 2 || !all[0].Ours || all[1].Ours {
		t.Fatalf("%v, %+v", err, all)
	}
	now := read(t, f.path)
	if err := swap(f, []string{"go vet"}, "make test", "make lint"); err == nil || !strings.Contains(err.Error(), "was changed by hand") {
		t.Error(err)
	}
	if read(t, f.path) != now {
		t.Errorf("half of it was done:\n%s", read(t, f.path))
	}
}

// TestSwapFails: where the file as it was cannot be written down, or the new one cannot be written, all is as it
// was, and what is in force too.
func TestSwapFails(t *testing.T) {
	f := open(t)
	keep(t, f, "make test", "make lint")
	now := read(t, f.path)
	if err := os.Mkdir(Before(f.path), 0o700); err != nil { // a folder stands in the way
		t.Fatal(err)
	}
	if err := swap(f, []string{"go vet"}, "make lint"); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Error(err)
	}
	if read(t, f.path) != now || rules(t, f) != "make test, make lint" {
		t.Errorf("%s:\n%s", rules(t, f), read(t, f.path))
	}
	if err := os.Remove(Before(f.path)); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() == 0 {
		return // who writes where nobody may
	}
	if err := os.Chmod(filepath.Dir(f.path), 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(filepath.Dir(f.path), 0o700) }()
	if err := swap(f, []string{"go vet"}, "make lint"); err == nil {
		t.Error("it was written where nothing can be")
	}
	if read(t, f.path) != now || rules(t, f) != "make test, make lint" {
		t.Errorf("%s:\n%s", rules(t, f), read(t, f.path))
	}
}

// TestSwapWalk goes at random: what is there is what was there, less what went, and what came. Undo is
// the step before, once, unless there was something since.
func TestSwapWalk(t *testing.T) {
	undone, late := 0, 0
	for seed := range uint64(40) {
		rnd := rand.New(rand.NewPCG(seed, 117))
		f := open(t)
		var want, before []string
		can := false
		some := func() (all []string) {
			for range rnd.IntN(4) {
				if l := fmt.Sprintf("make t%d", rnd.IntN(8)); !slices.Contains(all, l) {
					all = append(all, l)
				}
			}
			return all
		}
		for step := range 40 {
			switch n := rnd.IntN(10); {
			case n < 5:
				add, take := some(), some()
				next := slices.DeleteFunc(slices.Clone(want), func(l string) bool { return slices.Contains(take, l) })
				for _, l := range add {
					if !slices.Contains(next, l) {
						next = append(next, l)
					}
				}
				was, _ := os.ReadFile(f.path) // none: there is no file yet
				if err := swap(f, add, take...); err != nil {
					t.Fatalf("seed %d, step %d: %v", seed, step, err)
				}
				if now, _ := os.ReadFile(f.path); string(now) != string(was) {
					before, can = want, true
				}
				want = next
			case n < 7:
				l := fmt.Sprintf("make t%d", rnd.IntN(8))
				if !slices.Contains(want, l) {
					want = append(slices.Clone(want), l)
					late, can = late+1, false
				}
				keep(t, f, l)
			default:
				err := f.Undo()
				if can != (err == nil) {
					t.Fatalf("seed %d, step %d: undo: %v, and it can be: %v", seed, step, err, can)
				}
				if can {
					want, can = before, false
					undone++
				}
			}
			if got := rules(t, f); got != strings.Join(want, ", ") {
				t.Fatalf("seed %d, step %d: there are %s, want %s", seed, step, got, strings.Join(want, ", "))
			}
		}
	}
	if undone < 100 || late < 100 {
		t.Errorf("only %d taken back, and %d too late", undone, late)
	}
}
