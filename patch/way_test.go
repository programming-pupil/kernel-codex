//go:build unix

package patch

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
)

// by is a way through a door with lines below :workspace_roots, for who works in dir; what else there is may be
// read.
func by(t *testing.T, dir string, lines map[string]any) Way {
	t.Helper()
	files, _, err := access.ReadFiles(map[string]any{access.Root: "read", access.Workspace: lines})
	if err != nil {
		t.Fatal(err)
	}
	d, err := (&door.Permissions{Profile: access.Profile{Files: files}}).At(dir)
	if err != nil {
		t.Fatal(err)
	}
	return Way{Door: d}
}

// links makes links in dir, each name to what it points to.
func links(t *testing.T, dir string, of map[string]string) {
	t.Helper()
	for name, to := range of {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
}

// seen is tree, of a folder with links in it: each is what it says.
func seen(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			got[name], err = os.Readlink(path)
			return err
		}
		if d.IsDir() {
			got[name+"/"] = ""
			return nil
		}
		b, err := os.ReadFile(path)
		got[name] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestWay: what each kind of change does to a file that is shut, to one that is only to be read, and to one that
// may be written.
func TestWay(t *testing.T) {
	before := map[string]string{"w/keys/k": "fake\n", "w/docs/d": "d\n", "w/src/a": "a\n", "w/.git/config": "x\n", "w/twin": "t\n", "out/o": ""}
	lines := map[string]any{".": "write", "keys": "deny", "docs": "read", "**/*.env": "deny"}
	const shut, asked, free = "shut", "asked", "free"
	for _, tt := range []struct {
		name, patch, want string
		beyond            []string // what somebody has to agree to, by its path
	}{
		{"update", "*** Update File: src/a\n@@\n-a\n+A", free, nil},
		{"add, below folders to be made", "*** Add File: src/x/y/z\n+z", free, nil},
		{"delete", "*** Delete File: src/a", free, nil},
		{"move", "*** Update File: src/a\n*** Move to: src/b", free, nil},

		{"update shut", "*** Update File: keys/k\n@@\n-fake\n+x", shut, nil},
		{"update shut, and it does not fit", "*** Update File: keys/k\n@@\n-no\n+x", shut, nil},
		{"update shut, and it is not there", "*** Update File: keys/none\n@@\n-no\n+x", shut, nil},
		{"add over shut", "*** Add File: keys/k\n+x", shut, nil},
		{"add into shut", "*** Add File: keys/new\n+x", shut, nil},
		{"add what a pattern shuts", "*** Add File: src/new/prod.ENV\n+x", shut, nil},
		{"delete shut", "*** Delete File: keys/k", shut, nil},
		{"move out of shut", "*** Update File: keys/k\n*** Move to: src/k", shut, nil},
		{"move out of shut, and it does not fit", "*** Update File: keys/k\n*** Move to: src/k\n@@\n-no\n+x", shut, nil},
		{"move out of shut, by a link", "*** Update File: kk\n*** Move to: src/k", shut, nil},
		{"move out of shut, by its other name", "*** Update File: kt\n*** Move to: src/k", shut, nil},
		{"move into shut", "*** Update File: src/a\n*** Move to: keys/a", shut, nil},
		{"move to what a pattern shuts", "*** Update File: src/a\n*** Move to: src/.env", shut, nil},
		{"through a link to the folder", "*** Update File: k/k\n@@\n-fake\n+x", shut, nil},
		{"through a link to the file", "*** Update File: kk\n@@\n-fake\n+x", shut, nil},
		{"through a link, and a folder to be made", "*** Add File: k/new/er\n+x", shut, nil},
		{"one of two", "*** Update File: src/a\n@@\n-a\n+A\n*** Delete File: keys/k", shut, nil},

		{"the link itself", "*** Delete File: kk", free, nil},
		{"in the place of the link", "*** Update File: src/a\n*** Move to: kk", free, nil},

		{"update read only", "*** Update File: docs/d\n@@\n-d\n+D", asked, []string{"docs/d"}},
		{"add read only, a folder to be made", "*** Add File: docs/x/new\n+x", asked, []string{"docs/x/new"}},
		{"delete read only", "*** Delete File: docs/d", asked, []string{"docs/d"}},
		{"move out of read only", "*** Update File: docs/d\n*** Move to: src/d", asked, []string{"docs/d"}},
		{"move into read only", "*** Update File: src/a\n*** Move to: docs/a", asked, []string{"docs/a"}},
		{"in .git", "*** Add File: .git/hooks/post-commit\n+touch x", asked, []string{".git/hooks/post-commit"}},
		{"in .GIT", "*** Add File: .GIT/hooks/post-commit\n+touch x", asked, []string{".GIT/hooks/post-commit"}},
		{"a repository in the repository", "*** Add File: src/lib/.git/config\n+x", asked, []string{"src/lib/.git/config"}},
		{"settings that are not there yet", "*** Add File: .kcodex/config.toml\n+x", asked, []string{".kcodex/config.toml"}},
		{"outside", "*** Add File: ../out/x\n+x", asked, []string{"../out/x"}},
		{"two names", "*** Update File: twin\n@@\n-t\n+T", asked, []string{"twin"}},
		{"one of two names goes", "*** Delete File: twin", free, nil},
		{"and its other name is shut", "*** Update File: kt\n@@\n-fake\n+x", shut, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			top, err := filepath.EvalSymlinks(files(t, before))
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(top, "w")
			for name, of := range map[string]string{"src/twin": "twin", "kt": "keys/k"} {
				if err := os.Link(filepath.Join(dir, of), filepath.Join(dir, name)); err != nil {
					t.Fatal(err)
				}
			}
			links(t, dir, map[string]string{"k": "keys", "kk": "keys/k"})
			was := seen(t, top)
			w, text := by(t, dir, lines), text(tt.patch)
			p, err := Parse(text)
			if err != nil {
				t.Fatal(err)
			}
			pl, err := w.Plan(p, dir)
			if (err != nil) != (tt.want == shut) {
				t.Fatalf("planned: %v", err)
			}
			_, _, err = w.Run(t.Context(), dir, text)
			if (err != nil) != (tt.want != free) {
				t.Fatalf("with nobody's yes: %v", err)
			}
			if err != nil {
				if s := err.Error(); !strings.Contains(s, "is not to be ") || strings.Contains(s, "fake") || !strings.HasSuffix(s, "\nNo files were changed") || strings.Contains(s, "Nobody can be asked") != (tt.want == shut) {
					t.Errorf("the model reads %q", s)
				}
				if now := seen(t, top); !maps.Equal(now, was) {
					t.Errorf("files changed: %q", now)
				}
			}
			if tt.want == free {
				return
			}
			w.Agreed = []string{"/nowhere"}
			if pl != nil {
				for i, v := range pl.Beyond() {
					w.Agreed = append(w.Agreed, v.Path)
					if want := filepath.Join(dir, tt.beyond[i]); len(pl.Beyond()) != len(tt.beyond) || v.Path != want {
						t.Errorf("beyond: %q, want %q", v.Path, want)
					}
				}
			} else {
				w.Agreed = append(w.Agreed, filepath.Join(dir, "keys/k"), filepath.Join(dir, "keys/a")) // a yes to what is shut is none
			}
			_, _, err = w.Run(t.Context(), dir, text)
			if (err != nil) != (tt.want == shut) {
				t.Errorf("with a yes: %v", err)
			}
		})
	}
}

// TestLinksOfLines: a line that leads over a link is about what is there now. Without the link, or with another in
// its place, it would be about nothing, and what it shuts would be open: whoever may not write that may not take
// away the link either.
func TestLinksOfLines(t *testing.T) {
	lines := map[string]any{".": "write", "config/key": "deny", "lib/secret": "deny", "docs": "read", "far": "deny", "**/*.pem": "deny"}
	const shut, asked, free = "shut", "asked", "free"
	for _, tt := range []struct{ link, want string }{
		{"config/key", shut}, // the last piece of the line
		{"lib", shut},        // one on the way
		{"far", shut},        // a link to a link: both
		{"near", shut},
		{"docs", asked},
		{"own.pem", shut},
		{"other", free},
	} {
		for how, text := range map[string]string{
			"delete": "*** Delete File: %s", "put another there": "*** Update File: a.txt\n*** Move to: %s",
		} {
			top := files(t, map[string]string{"w/a.txt": "a\n", "w/vault/real": "fake\n", "w/vault/end": "fake\n", "w/config/app": "a\n", "w/guides/g": "g\n", "shared/secret": "fake\n"})
			dir := filepath.Join(top, "w")
			links(t, dir, map[string]string{"config/key": "../vault/real", "lib": "../shared", "far": "near", "near": "vault/end", "docs": "guides", "own.pem": "a.txt", "other": "vault/real"})
			w, was := by(t, dir, lines), seen(t, top)
			patch := fmt.Sprintf("*** Begin Patch\n"+text+"\n*** End Patch\n", tt.link)
			p, err := Parse(patch)
			if err != nil {
				t.Fatal(err)
			}
			got := free
			pl, err := w.Plan(p, dir)
			if err != nil {
				got = shut
			} else if len(pl.Beyond()) > 0 {
				got = asked
			}
			if got != tt.want {
				t.Errorf("%s, %s: %s, want %s (%v)", tt.link, how, got, tt.want, err)
			}
			_, _, err = w.Run(t.Context(), dir, patch)
			if (err == nil) != (tt.want == free) || err != nil && !maps.Equal(seen(t, top), was) {
				t.Errorf("%s, %s: %v, and there is %q", tt.link, how, err, seen(t, top))
			}
		}
	}
}

// TestAgreedToTheOther: a yes is to the files that were named, and to no others.
func TestAgreedToTheOther(t *testing.T) {
	dir, err := filepath.EvalSymlinks(files(t, map[string]string{"docs/a": "a\n", "docs/b": "b\n"}))
	if err != nil {
		t.Fatal(err)
	}
	w := by(t, dir, map[string]any{".": "write", "docs": "read"})
	w.Agreed = []string{filepath.Join(dir, "docs/a"), filepath.Join(dir, "docs/x/y")}
	for patch, ok := range map[string]bool{"*** Delete File: docs/a": true, "*** Delete File: docs/b": false, "*** Add File: docs/x/y\n+y": true, "*** Add File: docs/x/z\n+z": false, "*** Add File: docs/z\n+z": false} {
		if _, _, err := w.Run(t.Context(), dir, text(patch)); (err == nil) != ok {
			t.Errorf("%s: %v", patch, err)
		}
	}
}

// swapped has the plan for patch made, turns the folder src into a link to what it says, and applies it.
func swapped(t *testing.T, patch, to string) (now map[string]string, err error) {
	t.Helper()
	dir := files(t, map[string]string{"src/a": "a\n", ".git/a": "a\n", "keys/a": "a\n", "docs/a": "a\n", "lib/a": "a\n"})
	w := by(t, dir, map[string]any{".": "write", "keys": "deny", "docs": "read"})
	p, err := Parse(text(patch))
	if err != nil {
		t.Fatal(err)
	}
	pl, err := w.Plan(p, dir)
	if err != nil || len(pl.Beyond()) != 0 {
		t.Fatal(pl, err)
	}
	if err := os.Rename(filepath.Join(dir, "src"), filepath.Join(dir, "old")); err != nil {
		t.Fatal(err)
	}
	// What is there now looks just like the file the patch was made for.
	info, err := os.Stat(filepath.Join(dir, "old/a"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, to, "a"), info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	links(t, dir, map[string]string{"src": to})
	err = pl.Apply(t.Context())
	return seen(t, dir), err
}

// TestSwapped: the folder is turned into a link after somebody looked. Nothing is written where it leads.
func TestSwapped(t *testing.T) {
	for _, to := range []string{".git", "keys", "docs"} {
		for _, patch := range []string{"*** Add File: src/new\n+x", "*** Add File: src/new/er\n+x", "*** Update File: src/a\n@@\n-a\n+A", "*** Delete File: src/a", "*** Update File: src/a\n*** Move to: src/b",
			"*** Update File: lib/a\n*** Move to: src/b"} {
			now, err := swapped(t, patch, to)
			if err == nil {
				t.Errorf("%s, and src leads to %s: it is applied", patch, to)
			}
			for name, text := range now {
				if strings.HasPrefix(name, to+"/") && name != to+"/" && (name != to+"/a" || text != "a\n") {
					t.Errorf("%s, and src leads to %s: %s is %q", patch, to, name, text)
				}
			}
		}
	}
	// To what may be written it goes: somebody may have moved the folder there and left a link.
	if now, err := swapped(t, "*** Add File: src/new\n+x", "lib"); err != nil || now["lib/new"] != "x\n" {
		t.Errorf("%v: %q", err, now)
	}
}

// TestNamedTwiceMeanwhile: the folder takes no new file, so the text is written into the old one. That has got a second
// name since somebody looked, and nobody was told.
func TestNamedTwiceMeanwhile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write into any folder")
	}
	for _, twice := range []bool{false, true} {
		dir := files(t, map[string]string{"src/a": "a\n"})
		src, want := filepath.Join(dir, "src"), map[string]string{"src/": "", "src/a": "A\n"}
		p, err := Parse(text("*** Update File: src/a\n@@\n-a\n+A"))
		if err != nil {
			t.Fatal(err)
		}
		pl, err := by(t, dir, map[string]any{".": "write"}).Plan(p, dir)
		if err != nil || len(pl.Beyond()) != 0 {
			t.Fatal(pl, err)
		}
		if err := os.Chmod(src, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(src, 0o755) })
		if twice {
			if err := os.Link(filepath.Join(src, "a"), filepath.Join(dir, "b")); err != nil {
				t.Fatal(err)
			}
			want["src/a"], want["b"] = "a\n", "a\n"
		}
		err = pl.Apply(t.Context())
		if (err != nil) != twice || twice && !strings.Contains(err.Error(), "is not to be written") {
			t.Errorf("a second name %v: %v", twice, err)
		}
		now := seen(t, dir)
		delete(now, "./")
		if !maps.Equal(now, want) {
			t.Errorf("a second name %v: there is %q", twice, now)
		}
	}
}

// TestSwappedWalk: patches are written below l, and what l is changes to and fro all the while. Once it is a link,
// which leads to where it may be written and to a repository's hooks; a patch goes by where that leads as it is
// planned. Once it is a folder, moved away and a link to the hooks put in its place: that one has the patch by the
// path it goes by. Nothing ever gets to the hooks.
func TestSwappedWalk(t *testing.T) {
	t.Run("a link", func(t *testing.T) {
		dir := files(t, map[string]string{"out/a": "0\n", ".git/hooks/a": "0\n"})
		links(t, dir, map[string]string{"l": "out"})
		whileItChanges(t, dir, func(i int) {
			if os.Symlink([]string{".git/hooks", "out"}[i%2], filepath.Join(dir, "l2")) == nil {
				_ = os.Rename(filepath.Join(dir, "l2"), filepath.Join(dir, "l"))
			}
		})
	})
	t.Run("a folder", func(t *testing.T) {
		dir := files(t, map[string]string{"l/a": "0\n", ".git/hooks/a": "0\n"})
		l, away := filepath.Join(dir, "l"), filepath.Join(dir, "away")
		r := rand.New(rand.NewPCG(118, 55))
		whileItChanges(t, dir, func(i int) {
			// A patch may have made a folder l while there was none: that goes.
			put := func(there func() error) {
				for there() != nil && t.Context().Err() == nil {
					_ = os.RemoveAll(l)
				}
			}
			if i%16 == 0 { // for a machine that is slow
				time.Sleep(5 * time.Millisecond)
			}
			time.Sleep(time.Duration(r.IntN(600)) * time.Microsecond)
			if err := os.Rename(l, away); err != nil {
				t.Error(err)
			}
			put(func() error { return os.Symlink(".git/hooks", l) })
			time.Sleep(time.Duration(r.IntN(200)) * time.Microsecond)
			_ = os.Remove(l)
			put(func() error { return os.Rename(away, l) })
		})
	})
}

func whileItChanges(t *testing.T, dir string, change func(i int)) {
	w := by(t, dir, map[string]any{".": "write"})
	ctx, stop := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; ctx.Err() == nil; i++ {
			change(i)
		}
	})
	n := map[bool]int{}
	for i := 0; i < 1500 || i < 20_000 && min(n[true], n[false]) < 20; i++ {
		patch := []string{"*** Add File: l/a\n+1", "*** Add File: l/b\n+1", "*** Delete File: l/b", "*** Add File: l/c/d\n+1", "*** Delete File: l/c/d"}[i%5]
		_, _, err := w.Run(ctx, dir, text(patch))
		n[err == nil]++
	}
	stop()
	wg.Wait()
	all, err := os.ReadDir(filepath.Join(dir, ".git/hooks"))
	b, err2 := os.ReadFile(filepath.Join(dir, ".git/hooks/a"))
	if err != nil || err2 != nil || len(all) != 1 || string(b) != "0\n" {
		t.Errorf("something was written there: %v, %q (%v, %v)", all, b, err, err2)
	}
	if n[true] < 20 || n[false] < 20 {
		t.Errorf("too few of one kind: %v", n)
	}
	t.Log(n)
}

// TestSameAsBefore: with a door that lets everything be written, a patch does what it does without one, to the
// letter of what the model reads.
func TestSameAsBefore(t *testing.T) {
	before := map[string]string{"a": "1\n2\n3\n", "b/c": "x\n"}
	for _, patch := range []string{"*** Update File: a\n@@\n-2\n+two", "*** Add File: b/d/e\n+x", "*** Add File: a\n+x", "*** Delete File: b/c", "*** Update File: b/c\n*** Move to: z/c", "*** Update File: a\n@@\n-9\n+x",
		"*** Delete File: none", "*** Delete File: b", "*** Update File: a\n*** Move to: A", "*** Update File: a\n@@\n-1\n+x\n*** Delete File: a", "*** Add File: a/b\n+x"} {
		var got []string
		var trees []map[string]string
		for _, held := range []bool{false, true} {
			dir := files(t, before)
			w := Way{}
			if held {
				w = by(t, dir, map[string]any{".": "write"})
			}
			out, changes, err := w.Run(t.Context(), dir, text(patch))
			if err != nil {
				out += err.Error()
			}
			for _, c := range changes {
				out += "\n" + c.Path + " from " + c.From
			}
			got, trees = append(got, strings.ReplaceAll(out, dir, "DIR")), append(trees, tree(t, dir))
		}
		if got[0] != got[1] || !maps.Equal(trees[0], trees[1]) {
			t.Errorf("%s\nwithout: %q, %q\nwith:    %q, %q", patch, got[0], slices.Sorted(maps.Keys(trees[0])), got[1], slices.Sorted(maps.Keys(trees[1])))
		}
	}
}
