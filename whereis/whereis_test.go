package whereis_test

import (
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/whereis"
)

func last(p access.Place) access.ID { return p.Steps[len(p.Steps)-1].ID }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// TestOf: the ways to one file, one by one.
func TestOf(t *testing.T) {
	dir := t.TempDir()
	real, err := filepath.EvalSymlinks(dir)
	must(t, err)
	in := func(p string) string { return dir + "/" + p }
	must(t, os.MkdirAll(in("config/deep"), 0o755))
	must(t, os.WriteFile(in("config/secrets.yaml"), []byte("x"), 0o600))
	must(t, os.Symlink("config", in("c")))
	must(t, os.Symlink(in("config/secrets.yaml"), in("s")))
	must(t, os.Symlink("s", in("s2")))
	must(t, os.Symlink("config/new.yaml", in("new")))
	must(t, os.Symlink("../nowhere/deep", in("config/gone")))
	must(t, os.Symlink("config/deep", in("d")))
	must(t, os.Symlink("round", in("round")))
	for path, want := range map[string]string{
		"config/secrets.yaml":            "config/secrets.yaml",
		"./config//secrets.yaml":         "config/secrets.yaml",
		"config/deep/../secrets.yaml":    "config/secrets.yaml",
		"config/secrets.yaml/":           "config/secrets.yaml",
		"c/secrets.yaml":                 "config/secrets.yaml",
		"s":                              "config/secrets.yaml",
		"s2":                             "config/secrets.yaml",
		"d/../secrets.yaml":              "config/secrets.yaml", // up from where the link leads, not from where it is
		"new":                            "config/new.yaml",     // not there yet: a write to new makes it
		"config/gone/x":                  "nowhere/deep/x",
		"config/a/b":                     "config/a/b",
		"c/../../" + filepath.Base(real): "",
	} {
		p, err := whereis.Of(in(path))
		if err != nil || p.Path != filepath.Join(real, want) {
			t.Errorf("%s: %q, %v; want %q", path, p.Path, err, want)
		}
	}
	for path, want := range map[string]string{"s": "s", "c/../s2": "s2", "c/secrets.yaml": "config/secrets.yaml", "c": "c", "c/": "config"} {
		if p, err := whereis.Name(in(path)); err != nil || p.Path != filepath.Join(real, want) {
			t.Errorf("Name %s: %q, %v; want %q", path, p.Path, err, want)
		}
	}
	for _, path := range []string{in("round"), in("round/x"), in("none/../config"), in("config/secrets.yaml/x"), "config"} {
		if p, err := whereis.Of(path); err == nil {
			t.Errorf("%s leads to %q", path, p.Path)
		}
		if got := whereis.Real(path); got != path {
			t.Errorf("Real(%s) = %s", path, got)
		}
	}
	if p, _ := whereis.Of(in("none/x")); last(p) != "" || p.Steps[len(p.Steps)-2].ID != "" || p.Steps[len(p.Steps)-3].ID == "" {
		t.Errorf("what is not there has an ID: %v", p.Steps)
	}
}

// TestSpelled: a disk that takes two names for one says which it has.
func TestSpelled(t *testing.T) {
	dir := t.TempDir()
	must(t, os.WriteFile(dir+"/config.env", nil, 0o600))
	asked := dir + "/con\ufb01g.env"
	if _, err := os.Stat(asked); err != nil {
		t.Skip("this disk does not")
	}
	p, err := whereis.Of(asked)
	must(t, err)
	if s := p.Steps[len(p.Steps)-1]; s.Name != "con\ufb01g.env" || len(s.Also) != 1 || s.Also[0] != "config.env" {
		t.Errorf("%+q", s)
	}
}

// TestWalk makes links at random and asks for files in ways at random. What os.SameFile says are one
// file have one ID and are in the same folders, and no others have; and what is not there yet is made
// where Of said it would be.
func TestWalk(t *testing.T) {
	r := rand.New(rand.NewPCG(118, 2))
	met := map[string]int{}
	for range 60 {
		dir := filepath.Join(t.TempDir(), "1", "2", "3") // for who goes up from it to be in a folder of this round's own
		must(t, os.MkdirAll(dir, 0o755))
		top, err := filepath.EvalSymlinks(dir)
		must(t, err)
		dirs, files := []string{"."}, []string{}
		pick := func(from []string) string { return from[r.IntN(len(from))] }
		for i := range 14 {
			name := pick(dirs) + "/" + string(rune('a'+i)) + pick([]string{"", "é", "x"})
			full := dir + "/" + name
			switch r.IntN(6) {
			case 0, 1:
				must(t, os.Mkdir(full, 0o755))
				dirs = append(dirs, name)
			case 2:
				must(t, os.WriteFile(full, nil, 0o600))
				files = append(files, name)
			case 3: // to a folder, or to what it leads to
				to, err := filepath.Rel(filepath.Dir(name), pick(dirs))
				must(t, err)
				must(t, os.Symlink(to, full))
				if at, err := filepath.EvalSymlinks(full); err == nil { // up from a link may be somewhere else
					if at != top && !strings.HasPrefix(at, top+"/") { // and even outside, where more rounds than one would put things
						must(t, os.Remove(full))
						continue
					}
					dirs = append(dirs, name)
				}
			case 4: // to a file, or to nothing
				must(t, os.Symlink(dir+"/"+pick(append(files, "none", "no/ne")), full))
				files = append(files, name)
			case 5:
				if len(files) > 0 && os.Link(dir+"/"+pick(files), full) == nil {
					files = append(files, name)
				}
			}
		}
		way := func() string {
			path := dir
			if _, err := os.Stat("/private" + path); err == nil && r.IntN(3) == 0 {
				path = "/private" + path
				met["/private/tmp for /tmp"]++
			} else if real, err := filepath.EvalSymlinks(path); err == nil && r.IntN(3) == 0 {
				if _, err := os.Stat("/System/Volumes/Data" + real); err == nil {
					path = "/System/Volumes/Data" + real
					met["by the other way macOS has"]++
				}
			}
			for name := range strings.SplitSeq(pick(append(append(files, dirs...), "new", pick(dirs)+"/new/er")), "/") {
				switch r.IntN(12) {
				case 0:
					path += "/."
				case 1:
					path += "/"
				case 2:
					path += "/" + name + "/../" + name
				case 3:
					name = strings.Map(func(c rune) rune {
						if u := unicode.ToUpper(c); u != c {
							return u
						}
						return unicode.ToLower(c)
					}, name)
					met["in big letters"]++
				case 4:
					name = strings.ReplaceAll(name, "é", "e\u0301")
				}
				path += "/" + name
			}
			return path
		}
		for range 300 {
			a, b := way(), way()
			ia, erra := os.Stat(a)
			ib, errb := os.Stat(b)
			pa, errA := whereis.Of(a)
			pb, errB := whereis.Of(b)
			for _, c := range []struct {
				path string
				sys  error
				err  error
				p    access.Place
			}{{a, erra, errA, pa}, {b, errb, errB, pb}} {
				if c.sys == nil && (c.err != nil || last(c.p) == "") {
					t.Fatalf("%s is there, and: %v, %v", c.path, c.err, c.p)
				}
				if c.sys != nil && c.err == nil && last(c.p) != "" {
					t.Fatalf("%s: %v, and it leads to %s", c.path, c.sys, c.p.Path)
				}
			}
			if erra == nil && errb == nil {
				same := os.SameFile(ia, ib)
				if same != (last(pa) == last(pb)) {
					t.Fatalf("%s\n%s\none file: %v; %v and %v", a, b, same, pa, pb)
				}
				if same && a != b {
					met["one file, two ways"]++
					if whereis.Names(ia) > 1 && ia.Mode().IsRegular() {
						met["a hard link"]++
					} else if folder(pa) != folder(pb) {
						t.Fatalf("%s\n%s\nare one file, in two folders: %v, %v", a, b, pa, pb)
					}
				}
			}
			if errors.Is(erra, fs.ErrNotExist) && errA == nil && os.WriteFile(a, nil, 0o600) == nil {
				made, err := os.Stat(a)
				must(t, err)
				if info, err := os.Lstat(pa.Path); err != nil || !os.SameFile(made, info) {
					t.Fatalf("%s was to be at %s: %v", a, pa.Path, err)
				}
				met["made where it said"]++
				must(t, os.Remove(pa.Path))
			}
		}
	}
	want := []string{"one file, two ways", "a hard link", "made where it said", "in big letters"}
	if runtime.GOOS == "darwin" {
		want = append(want, "by the other way macOS has")
	}
	for _, what := range want {
		if met[what] < 50 {
			t.Errorf("%s: %d times", what, met[what])
		}
	}
	t.Log(met)
}

func folder(p access.Place) access.ID {
	if len(p.Steps) < 2 {
		return ""
	}
	return p.Steps[len(p.Steps)-2].ID
}
