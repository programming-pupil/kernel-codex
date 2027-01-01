package door_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/whereis"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// lay puts files in dir: "a/b" is a file, "a/" a folder, "a -> b" a link, "a => b" a second name for b,
// "a: text" a file with text.
func lay(t *testing.T, dir string, files ...string) {
	t.Helper()
	for _, f := range files {
		name, to, link := strings.Cut(f, " -> ")
		name, twin, hard := strings.Cut(name, " => ")
		name, text, _ := strings.Cut(name, ": ")
		path := filepath.Join(dir, name)
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		switch {
		case link:
			must(t, os.Symlink(to, path))
		case hard:
			must(t, os.Link(filepath.Join(dir, twin), path))
		case strings.HasSuffix(name, "/"):
			must(t, os.MkdirAll(path, 0o755))
		default:
			must(t, os.WriteFile(path, []byte(text+"\n"), 0o600))
		}
	}
}

// open is a door with lines, each "path = mode"; a path that is not absolute is below :workspace_roots.
func open(t *testing.T, at door.Setting, lines ...string) *door.Door {
	t.Helper()
	p := access.Profile{Name: "test"}
	for _, text := range lines {
		where, mode, _ := strings.Cut(text, " = ")
		table := map[string]any{where: mode}
		if !strings.ContainsRune("/:~", rune(where[0])) {
			table = map[string]any{access.Workspace: map[string]any{where: mode}}
		}
		read, _, err := access.ReadFiles(table)
		must(t, err)
		p.Files = append(p.Files, read...)
	}
	d, err := door.New(p, at)
	must(t, err)
	return d
}

func mode(d *door.Door, path string) access.Mode {
	switch {
	case d.Ask(path, access.Write).OK:
		return access.Write
	case d.Ask(path, access.Read).OK:
		return access.Read
	}
	return access.Deny
}

// TestAsk: one file, and the ways to it.
func TestAsk(t *testing.T) {
	dir := t.TempDir()
	work := dir + "/shop"
	lay(t, work, "config/secrets.yaml", "config/app.yaml", "docs/a.md", "src/a.go", ".git/hooks/", "lib/.git/hooks/", "vault/deep/key", "k2 => vault/deep/key", "vault/open/o", "o2 => vault/open/o",
		"c -> config", "s -> config/secrets.yaml", "new -> config/new.env", "out -> ../other", "d -> docs", "twin => config/secrets.yaml", "up/er/")
	lay(t, dir, "other/x", "home/notes/open/a", "home/notes/b")
	d := open(t, door.Setting{Roots: []string{work}, Home: dir + "/home"}, ":root = read", ". = write", "docs = read", "config/secrets.yaml = deny",
		"**/*.env = deny", "~/notes = deny", "~/notes/open = write", "later = deny", "vault = deny", "vault/open = read")
	real, err := filepath.EvalSymlinks(work)
	must(t, err)
	for path, want := range map[string]access.Mode{
		"src/a.go":                         "write",
		"src/new/er.go":                    "write",
		"config/app.yaml":                  "write",
		"config/secrets.yaml":              "deny",
		"./config//../config/secrets.yaml": "deny",
		"config/secrets.yaml/":             "deny",
		"c/secrets.yaml":                   "deny",
		"s":                                "deny",
		"up/er/../../config/secrets.yaml":  "deny",
		"twin":                             "deny", // one file, by its number
		"k2":                               "deny", // it has another name, in vault
		"o2":                               "read", // and this one where it may be read: whatever is written is there too
		"docs/b.md":                        "read",
		"d/b.md":                           "read",
		"new":                              "deny", // it is not there, and what would be made is config/new.env
		"a/b/.env":                         "deny",
		"A/.ENV":                           "deny",
		"later/x":                          "deny",
		"LATER/x":                          "deny",
		"out/x":                            "read",
		".git/hooks/post-commit":           "read",
		"lib/.git/hooks/post-commit":       "read",
		".kcodex/config.toml":              "read", // not there yet
		"src/.AGENTS/skills/x":             "read",
		"../home/notes/b":                  "deny",
		"../home/notes/open/a":             "write",
		"../home/notes/open/.git/config":   "read",
	} {
		for _, at := range []string{work, real} {
			if got := mode(d, at+"/"+path); got != want {
				t.Errorf("%s: %s, want %s", at+"/"+path, got, want)
			}
		}
	}
	if runtime.GOOS == "darwin" {
		for path, want := range map[string]access.Mode{work + "/CONFIG/Secrets.yaml": "deny", "/System/Volumes/Data" + real + "/config/secrets.yaml": "deny",
			"/System/Volumes/Data" + real + "/src": "write", work + "/.GIT/hooks/x": "read"} {
			if _, err := os.Stat(filepath.Dir(path)); err != nil {
				continue // there are disks on which these are other names
			}
			if got := mode(d, path); got != want {
				t.Errorf("%s: %s, want %s", path, got, want)
			}
		}
	}
	if v := d.Ask(work+"/round", access.Read); !v.OK {
		t.Errorf("%+v", v)
	}
	lay(t, work, "round -> round")
	if v := d.Ask(work+"/round", access.Read); v.OK || v.Lost == "" || !v.Final() {
		t.Errorf("a link that goes round: %+v", v)
	}
	// Who removes the link leaves what it leads to alone.
	if v := d.AskName(work+"/s", access.Write); !v.OK {
		t.Errorf("the link itself: %+v", v)
	}
	// A line leads over this one: who removes the link takes the line away with it, who looks at it sees where it leads.
	d = open(t, door.Setting{Roots: []string{work}}, ". = write", "c/secrets.yaml = deny")
	if look, remove := d.AskName(work+"/c", access.Read), d.AskName(work+"/c", access.Write); !look.OK || remove.OK {
		t.Errorf("a link on the way of a line: %+v, %+v", look, remove)
	}
}

// TestInsideAGitFolder: the whole project is below a folder that is called .git. Only what is below the folder
// that may be written counts.
func TestInsideAGitFolder(t *testing.T) {
	work := t.TempDir() + "/.git/shop"
	lay(t, work, "a.go", ".git/")
	d := open(t, door.Setting{Roots: []string{work}}, ":root = read", ". = write")
	if got := mode(d, work+"/a.go"); got != access.Write {
		t.Errorf("a.go: %s", got)
	}
	if got := mode(d, work+"/.git/config"); got != access.Read {
		t.Errorf(".git/config: %s", got)
	}
}

// TestKeptElsewhere: .git is a file, or a link, and the repository is under another name. Codex's tests 20, 1069
// and 1110 to 1207 (permissions_tests.rs) are about that; here the links are followed first, on both sides.
func TestKeptElsewhere(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "one/.git: gitdir: store", "one/store/config", "one/store/commondir: ../shared", "one/shared/hooks/",
		"two/.git -> repo", "two/repo/config", "two/.kcodex -> settings", "two/settings/config.toml", "one/src/", "two/src/",
		"three/.git: gitdir: "+dir+"/four/store", "four/store/")
	for path, want := range map[string]access.Mode{"one/store/config": "read", "one/shared/hooks/x": "read", "one/.git": "read", "one/src/a": "write",
		"two/repo/config": "read", "two/settings/config.toml": "read", "two/src/a": "write"} {
		work := dir + "/" + path[:strings.IndexByte(path, '/')]
		if got := mode(open(t, door.Setting{Roots: []string{work}}, ". = write"), dir+"/"+path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	// .git says that the repository is where nothing is to be read: that gives nobody the right to.
	d := open(t, door.Setting{Roots: []string{dir + "/three"}}, ":root = read", ". = write", dir+"/four = deny")
	if v := d.Ask(dir+"/four/store/config", access.Read); v.OK || !v.Final() {
		t.Errorf("%+v", v)
	}
	// Who opens .git by a line opens what it leads to, if that may be written otherwise.
	d = open(t, door.Setting{Roots: []string{dir + "/one"}}, ". = write", ".git = write")
	if got := mode(d, dir+"/one/store/config"); got != access.Write {
		t.Errorf("opened: %s", got)
	}
}

// TestFromASubfolder: kcodex starts in shop/web, and config is at the top of the project.
func TestFromASubfolder(t *testing.T) {
	top := t.TempDir()
	lay(t, top, "config/secrets.yaml", "web/a.js", "web/config/secrets.yaml", "docs/")
	d := open(t, door.Setting{Roots: []string{top + "/web"}, Project: top}, ":root = read", ". = write", "config/secrets.yaml = deny", "docs = write", "**/*.env = deny")
	for path, want := range map[string]access.Mode{"config/secrets.yaml": "deny", "web/config/secrets.yaml": "deny", "web/a.js": "write", "docs/a": "read",
		"web/docs/a": "write", "config/a": "read", "b/.env": "deny"} {
		if got := mode(d, top+"/"+path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
}

// TestNoProfile: nobody gave one, and nothing is held back; nor is it by one that says so.
func TestNoProfile(t *testing.T) {
	var none *door.Door
	loose, err := door.New(access.Profile{Kind: access.Disabled}, door.Setting{})
	must(t, err)
	outside, err := door.New(access.Profile{Kind: access.External}, door.Setting{})
	must(t, err)
	f, err := os.Open(t.TempDir())
	must(t, err)
	defer f.Close()
	for _, d := range []*door.Door{none, loose, outside} {
		if !d.Ask("/etc", access.Write).OK || d.Opened(f, "/nowhere") != nil || d.Inside("/") != nil || d.Table() != nil || d.Profile().Holds() {
			t.Error("it holds something back")
		}
	}
	for _, p := range []access.Profile{{Files: []access.Line{{At: "~/x", Mode: access.Deny}}}, {Files: []access.Line{{At: "x", Mode: access.Deny}}}} {
		if d, err := door.New(p, door.Setting{}); err == nil || d != nil {
			t.Errorf("%v: %v, %v", p, d, err)
		}
	}
}

// TestAlso: what kcodex has saved for the model may be read though no line is about it, and not if one shuts it.
func TestAlso(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "work/", "home/outputs/1.txt")
	at := door.Setting{Roots: []string{dir + "/work"}, Also: []string{dir + "/home/outputs"}}
	for _, c := range []struct {
		line string
		want access.Mode
	}{{". = write", access.Read}, {dir + "/home = deny", access.Deny}} {
		if got := mode(open(t, at, c.line), dir+"/home/outputs/1.txt"); got != c.want {
			t.Errorf("%s: %s", c.line, got)
		}
	}
}

// TestOpened: what counts is the file that is open.
func TestOpened(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "a", "b", "link -> a")
	d := open(t, door.Setting{Roots: []string{dir}}, ". = read", "b = deny")
	f, err := os.Open(dir + "/link")
	must(t, err)
	defer f.Close()
	must(t, d.Opened(f, dir+"/link"))
	must(t, os.Remove(dir+"/link"))
	must(t, os.Symlink("b", dir+"/link"))
	if err := d.Opened(f, dir+"/link"); err == nil { // a is open, and link is b now
		t.Error("it passes")
	}
	g, err := os.Open(dir + "/link")
	must(t, err)
	defer g.Close()
	if err := d.Opened(g, dir+"/link"); err == nil || !strings.Contains(err.Error(), `b is not to be read: the permissions have ":workspace_roots/b = deny"`) {
		t.Errorf("%v", err)
	}
	must(t, os.Remove(dir+"/link"))
	must(t, os.Symlink("a", dir+"/link"))
	if err := d.Opened(g, dir+"/link"); err == nil { // b is open, and link is a by now
		t.Error("it passes")
	}
}

// TestInside: what a search would come by.
func TestInside(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "config/secrets.yaml", "src/a/b/c.go", "src/.env.example", "deep/a/b/prod.ENV", "twin/x", "empty/", "two/k => config/secrets.yaml")
	at := door.Setting{Roots: []string{dir}}
	d := open(t, at, ". = write", "config/secrets.yaml = deny", "**/*.env = deny", "gone = deny")
	must(t, os.RemoveAll(dir+"/two"))
	for path, want := range map[string]string{".": "secrets.yaml", "config": "secrets.yaml", "src": "", "deep": "prod.ENV", "deep/a/b/prod.ENV": "prod.ENV", "empty": "", "gone": ""} {
		h := d.Inside(dir + "/" + path)
		if (h == nil) != (want == "") || h != nil && filepath.Base(h.Path) != want {
			t.Errorf("%s: %+v, want %q", path, h, want)
		}
	}
	// It has a second name by now, and that may be anywhere.
	lay(t, dir, "src/k => config/secrets.yaml")
	if h := d.Inside(dir + "/src"); h == nil {
		t.Error("a second name is passed over")
	}
	// Nor is one of a file that only a pattern shuts, or a line about its folder.
	lay(t, dir, "safe/deep/key", "open/a/one => deep/a/b/prod.ENV", "open2/a/two => safe/deep/key", "open3/three", "open3/four => open3/three")
	for _, lines := range [][]string{{". = write", "**/*.env = deny", "safe = deny"}, {". = write", "safe = deny"}} {
		d := open(t, at, lines...)
		for _, d := range []*door.Door{d, d.Now()} {
			for path, want := range map[string]string{"open": "one", "open/a": "one", "open2": "two", "open3": "", "src/a": ""} {
				if want == "one" && len(lines) == 2 {
					want = ""
				}
				if h := d.Inside(dir + "/" + path); (h == nil) != (want == "") || h != nil && filepath.Base(h.Path) != want {
					t.Errorf("%q, %s: %+v, want %q", lines, path, h, want)
				}
			}
		}
	}
}

// TestTwins: what is not to be read is not read by another name either, wherever that is, though no line is about it,
// and no pattern fits it; and a file with two names of which neither is shut is as any other.
func TestTwins(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "safe/deep/key", "web/prod.token", "web/open.txt")
	d := open(t, door.Setting{Roots: []string{dir}}, ":root = read", ". = write", "safe = deny", "**/*.token = deny")
	for name, of := range map[string]string{"a": "safe/deep/key", "web/b": "web/prod.token", "c": "web/open.txt"} {
		must(t, os.Link(filepath.Join(dir, of), filepath.Join(dir, name)))
		for _, d := range []*door.Door{d, d.Now()} {
			v := d.Ask(filepath.Join(dir, name), access.Read)
			if v.OK != (name == "c") || !v.OK && (v.Line.Mode != access.Deny || !v.Final()) {
				t.Errorf("%s, which is %s: %+v", name, of, v)
			}
			if v := d.Ask(filepath.Join(dir, name), access.Write); v.OK || v.Final() == (name == "c") {
				t.Errorf("%s, to write: %+v", name, v)
			}
		}
	}
}

// TestTwinsNear: a line may be about more than the project, the whole disk even, and a second name is looked for in
// the project alone. So a heap of files elsewhere does not keep it from being found, and nobody's documents are gone
// through for it. A line about a folder elsewhere has it looked for in there, as ever.
func TestTwinsNear(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	lay(t, tmp, "a/shop/web/src/x", "a/shop/conf/secrets.yaml", "a/shop/web/src/twin => a/shop/conf/secrets.yaml",
		"notes/old/secrets.yaml", "a/shop/web/note => notes/old/secrets.yaml", "0/")
	for i := range 10_001 { // one more than it looks at in one place, and they come first
		must(t, os.WriteFile(filepath.Join(tmp, "0", strconv.Itoa(i)), nil, 0o600))
	}
	var listed []string
	defer door.Listed(func(dir string) { listed = append(listed, dir) })()
	at := door.Setting{Roots: []string{tmp + "/a/shop/web"}, Project: tmp + "/a/shop", Home: tmp}
	for _, tt := range []struct {
		line       string
		twin, note access.Mode
		in         string // the folder it is looked for in
	}{
		{tmp + "/**/secrets.yaml = deny", access.Deny, access.Read, "a/shop"}, // of the note, the line is all there is
		{"~/**/secrets.yaml = deny", access.Deny, access.Read, "a/shop"},
		{tmp + "/a/**/secrets.yaml = deny", access.Deny, access.Read, "a/shop"},
		{"**/secrets.yaml = deny", access.Deny, access.Read, "a/shop"},
		{"~ = deny", access.Deny, access.Deny, "a/shop"}, // but for the files that are asked about
		{"~/notes/**/secrets.yaml = deny", access.Read, access.Deny, "notes"},
		{"~/notes = deny", access.Read, access.Deny, "notes"},
	} {
		d := open(t, at, ":root = read", tt.line)
		for _, d := range []*door.Door{d, d.Now()} {
			listed = nil
			if twin, note := mode(d, tmp+"/a/shop/web/src/twin"), mode(d, tmp+"/a/shop/web/note"); twin != tt.twin || note != tt.note {
				t.Errorf("%s: twin %s, want %s; note %s, want %s", tt.line, twin, tt.twin, note, tt.note)
			}
			for _, dir := range listed {
				if in := filepath.Join(tmp, tt.in); dir != in && !strings.HasPrefix(dir, in+"/") {
					t.Fatalf("%s: %s is listed", tt.line, dir)
				}
			}
		}
	}
}

// TestSameFileWalk makes folders, links and tables at random, and asks about files in ways at random: where
// os.SameFile says that two ways come to one file, the answer is one, by a second name of it too.
func TestSameFileWalk(t *testing.T) {
	var mu sync.Mutex
	met := map[string]int{}
	count := func(what string) {
		mu.Lock()
		defer mu.Unlock()
		met[what]++
	}
	round := func(t *testing.T, r *rand.Rand) {
		pick := func(from []string) string { return from[r.IntN(len(from))] }
		dir := t.TempDir()
		dirs, files := []string{"."}, []string{}
		for i := range 12 {
			name := filepath.Join(pick(dirs), pick([]string{".git", "docs", "é", "k.env", "Ab"})+string(rune('a'+i)))
			if r.IntN(4) == 0 {
				name = filepath.Join(pick(dirs), pick([]string{".git", ".env", "docs", ".kcodex"}))
			}
			full := filepath.Join(dir, name)
			var err error
			switch r.IntN(7) {
			case 0, 1, 2:
				if err = os.Mkdir(full, 0o755); err == nil {
					dirs = append(dirs, name)
				}
			case 3, 4:
				if _, err = os.Lstat(full); err != nil && os.WriteFile(full, nil, 0o600) == nil {
					files = append(files, name)
				}
			case 5:
				to := pick(append(dirs, files...))
				if err = os.Symlink(filepath.Join(dir, to), full); err == nil {
					if info, err := os.Stat(full); err == nil && info.IsDir() {
						dirs = append(dirs, name)
					} else if err == nil {
						files = append(files, name)
					}
				}
			case 6:
				if len(files) > 0 && os.Link(filepath.Join(dir, pick(files)), full) == nil {
					files = append(files, name)
				}
			}
		}
		all := append(append([]string{}, dirs...), files...)
		lines := []string{":root = read", ". = write"}
		for range 1 + r.IntN(4) {
			lines = append(lines, pick(all)+" = "+pick([]string{"deny", "read", "write"}))
		}
		if r.IntN(2) == 0 {
			lines = append(lines, pick([]string{"**/*.env = deny", "docs* = deny", "**/é* = deny", "**/.git = deny"}))
		}
		d := open(t, door.Setting{Roots: []string{dir}}, lines...)
		way := func() string {
			path := dir
			if real, err := filepath.EvalSymlinks(dir); err == nil && r.IntN(2) == 0 {
				path = real
				if _, err := os.Stat("/System/Volumes/Data" + real); err == nil && r.IntN(2) == 0 {
					path = "/System/Volumes/Data" + real
				}
			}
			for name := range strings.SplitSeq(pick(all), "/") {
				switch r.IntN(8) {
				case 0:
					path += "/./"
				case 1:
					path += "/" + pick(dirs) + "/../"
					continue
				case 2:
					name = strings.ToUpper(name)
				case 3:
					name = strings.ReplaceAll(name, "é", "e\u0301")
				}
				path += "/" + name
			}
			return path
		}
		for range 250 {
			a, b := way(), way()
			ia, erra := os.Stat(a)
			ib, errb := os.Stat(b)
			if erra != nil || errb != nil || !os.SameFile(ia, ib) || a == b {
				continue
			}
			count("one file, two ways")
			ma, mb := mode(d, a), mode(d, b)
			count(string(ma))
			if whereis.Names(ia) > 1 {
				count("of them with two names")
			}
			if ma == mb {
				continue
			}
			t.Fatalf("one file\n%s: %s\n%s: %s\nlines %q", a, ma, b, mb, lines)
		}
	}
	enough := map[string]int{"one file, two ways": 3000, "deny": 300, "read": 300, "write": 300}
	short := func() bool {
		for what, n := range enough {
			if met[what] < n {
				return true
			}
		}
		return false
	}
	for more := uint64(0); more == 0 || short() && more < 4; more++ { // where capitals make another name, fewer ways come to one file
		t.Run("all", func(t *testing.T) { // which ends when those in it have
			for i := range uint64(160) {
				t.Run(strconv.Itoa(int(i)), func(t *testing.T) {
					t.Parallel()
					round(t, rand.New(rand.NewPCG(118, 300+160*more+i)))
				})
			}
		})
	}
	if short() {
		t.Errorf("not often enough: %v", met)
	}
	t.Log(fmt.Sprint(met))
}

// TestOpenWhileLinksMove: between the question and the opening a link is turned to what is shut, and, in the
// other test, back again right after. Nothing of what is shut is handed out.
func TestOpenWhileLinksMove(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "open: fine", "shut: secret", "link -> open", "d/a: fine", "e/a: secret", "dl -> d")
	d := open(t, door.Setting{Roots: []string{dir}}, ". = read", "shut = deny", "e = deny")
	turn := func(link, to string) {
		must(t, os.Symlink(to, dir+"/new"))
		must(t, os.Rename(dir+"/new", dir+"/"+link))
	}
	for _, c := range []struct{ link, bad, good, path string }{{"link", "shut", "open", "link"}, {"dl", "e", "d", "dl/a"}} {
		f, err := d.Open(dir+"/"+c.path, func() (*os.File, error) {
			turn(c.link, c.bad)
			return os.Open(dir + "/" + c.path)
		})
		if err == nil || f != nil {
			t.Errorf("%s: it is opened", c.path)
		}
		turn(c.link, c.good)
		f, err = d.Open(dir+"/"+c.path, func() (*os.File, error) {
			turn(c.link, c.bad)
			defer turn(c.link, c.good)
			return os.Open(dir + "/" + c.path)
		})
		if err == nil || f != nil {
			t.Errorf("%s, and back: it is opened", c.path)
		}
		f, err = d.Open(dir+"/"+c.path, func() (*os.File, error) { return os.Open(dir + "/" + c.path) })
		must(t, err)
		must(t, f.Close())
	}
	if _, err := d.Open(dir+"/none", func() (*os.File, error) { return os.Open(dir + "/none") }); !os.IsNotExist(err) {
		t.Errorf("%v", err)
	}
}

// TestFolderWhileLinksMove: a link to the folder goes to and fro, as fast as it can. What Folder hands out is the folder
// it asked about: never the hooks with a yes that was for the other.
func TestFolderWhileLinksMove(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "out/a", ".git/hooks/a", "l -> out")
	hooks, err := os.Stat(dir + "/.git/hooks")
	must(t, err)
	d := open(t, door.Setting{Roots: []string{dir}}, ". = write")
	ctx, stop := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; ctx.Err() == nil; i++ {
			if os.Symlink([]string{".git/hooks", "out"}[i%2], dir+"/new") == nil {
				_ = os.Rename(dir+"/new", dir+"/l")
			}
		}
	})
	n := map[string]int{}
	for i := 0; i < 5000 || i < 50_000 && min(n["out"], n["not to be written"], n["another by now"]) < 20; i++ {
		root, v, err := d.Folder(dir + "/l/a")
		if err != nil {
			n["another by now"]++
			continue
		}
		info, err := root.Stat(".")
		must(t, errors.Join(err, root.Close()))
		switch {
		case !v.OK:
			n["not to be written"]++
		case os.SameFile(info, hooks):
			n["the hooks, with a yes"]++
		default:
			n["out"]++
		}
	}
	stop()
	wg.Wait()
	if n["the hooks, with a yes"] > 0 || len(n) != 3 {
		t.Errorf("%v", n)
	}
	t.Log(n)
}

// TestPermissionsAt: what the names stand for, for a session in one folder and then in another.
func TestPermissionsAt(t *testing.T) {
	top := t.TempDir()
	lay(t, top, ".git/HEAD", "web/", "docs/")
	p := &door.Permissions{Home: top, Tmp: top + "/tmp", Profile: access.Profile{Files: []access.Line{{At: access.Workspace, Mode: access.Write},
		{At: access.Workspace, Sub: "k", Mode: access.Deny}, {At: "~/docs", Mode: access.Read}, {At: access.TmpDir, Mode: access.Write}}}}
	for _, dir := range []string{"web", "docs"} {
		d, err := p.At(top + "/" + dir)
		must(t, err)
		for path, want := range map[string]access.Mode{dir + "/a": access.Write, "k": access.Deny, dir + "/k": access.Deny, "docs/a": access.Read, "tmp/a": access.Write, "a": access.Deny} {
			if dir == "docs" && path == "docs/a" {
				continue // two lines about one place: what a session works in, and what may be read
			}
			if got := mode(d, top+"/"+path); got != want {
				t.Errorf("in %s, %s: %s, want %s", dir, path, got, want)
			}
		}
	}
	t.Chdir(top + "/web")
	d, err := p.At(".")
	must(t, err)
	if got := mode(d, top+"/web/a"); got != access.Write {
		t.Errorf("in .: %s", got)
	}
	var none *door.Permissions
	if d, err := none.At(top); d != nil || err != nil {
		t.Errorf("%v, %v", d, err)
	}
	if _, err := (&door.Permissions{Profile: access.Profile{Files: []access.Line{{At: "x"}}}}).At(top); err == nil {
		t.Error("a line that is none is taken")
	}
}
