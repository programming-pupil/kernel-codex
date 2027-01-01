package door_test

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
)

// table is a profile of lines, each "path = mode", or "path = mode (from)"; a path that is not absolute is
// below :workspace_roots.
func table(t *testing.T, name string, lines ...string) access.Profile {
	t.Helper()
	p := access.Profile{Name: name}
	for _, text := range lines {
		where, mode, _ := strings.Cut(text, " = ")
		mode, from, _ := strings.Cut(strings.TrimSuffix(mode, ")"), " (")
		table := map[string]any{where: mode}
		if !strings.ContainsRune("/:~", rune(where[0])) {
			table = map[string]any{access.Workspace: map[string]any{where: mode}}
		}
		read, _, err := access.ReadLines(table, func(string, string) (string, string) { return from, "" })
		must(t, err)
		p.Files = append(p.Files, read...)
	}
	return p
}

func partial(p access.Profile) access.Profile {
	p.Partial = true
	return p
}

// TestLimits: the profile lets write in the folder, and another table has a say. What it takes away is gone, and
// what it gives is not given; what is kept in what may be written is, whatever it says.
func TestLimits(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "shop/config/secrets.yaml", "shop/config/app.yaml", "shop/src/a.go", "shop/src/gen/b.go", "shop/vault/open/o", "shop/.git/config", "shop/k => shop/config/secrets.yaml", "other/x", "tmp/")
	own := []string{":root = read", ". = write", "vault = deny", "vault/open = read"}
	for name, tt := range map[string]struct {
		limits []access.Profile
		want   string // config/secrets.yaml, config/app.yaml, src/a.go, src/gen/b.go, vault/open/o, vault/x, .git/config, k, ../other/x
	}{
		"none":                 {nil, "write write write write read deny read write read"},
		"nothing in it":        {[]access.Profile{partial(table(t, "p"))}, "write write write write read deny read write read"},
		"shut, with a hole":    {[]access.Profile{partial(table(t, "p", "config = deny", "config/app.yaml = write"))}, "deny write write write read deny read deny read"},
		"it gives":             {[]access.Profile{partial(table(t, "p", ". = write", "vault = write", ".git = write", "/ = write"))}, "write write write write read deny read write read"},
		"read only":            {[]access.Profile{partial(table(t, "p", "src = read", "src/gen = write"))}, "write write read write read deny read write read"},
		"the same place":       {[]access.Profile{partial(table(t, "p", ". = read"))}, "read read read read read deny read read read"},
		"a pattern":            {[]access.Profile{partial(table(t, "p", "**/*.go = deny"))}, "write write deny deny read deny read write read"},
		"all of it":            {[]access.Profile{table(t, "p", "src = write", "vault = write")}, "deny deny write write read deny deny deny deny"},
		"two":                  {[]access.Profile{partial(table(t, "p", "src = read")), partial(table(t, "q", "src/gen = deny", "src/a.go = write"))}, "write write read deny read deny read write read"},
		"everything":           {[]access.Profile{{Name: access.FullAccess, Kind: access.Disabled}}, "write write write write read deny read write read"},
		"all, .git is kept":    {[]access.Profile{table(t, "p", ":root = write")}, "write write write write read deny read write read"},
		"no line, and not all": {[]access.Profile{table(t, "p")}, "deny deny deny deny deny deny deny deny deny"},
	} {
		d, err := door.New(table(t, "own", own...), door.Setting{Roots: []string{dir + "/shop"}}, tt.limits...)
		must(t, err)
		var got []string
		for _, path := range []string{"config/secrets.yaml", "config/app.yaml", "src/a.go", "src/gen/b.go", "vault/open/o", "vault/x", ".git/config", "k", "../other/x"} {
			m := mode(d, dir+"/shop/"+path)
			if v := d.Ask(dir+"/shop/"+path, access.Write); path == "k" && v.Names > 1 {
				m = access.Write // somebody has to say yes, as without any of these
			}
			if v := d.Ask(dir+"/shop/"+path, access.Write); path == "config/secrets.yaml" && v.Names > 1 {
				m = access.Write
			}
			got = append(got, string(m))
		}
		if s := strings.Join(got, " "); s != tt.want {
			t.Errorf("%s:\n%s, want\n%s", name, s, tt.want)
		}
	}
}

// TestLimitsKept: whoever lets write in .git, by a line, has seen to it. A table that takes something else away
// leaves that as it is; one that is about everything, and has no such line, does not.
func TestLimitsKept(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, ".git/config", "a")
	for _, tt := range []struct {
		limit access.Profile
		want  access.Mode
	}{
		{partial(table(t, "p", ". = write", "a = read")), "write"},
		{table(t, "p", ":root = read", ". = write"), "read"},
		{table(t, "p", ":root = read", ". = write", ".git = write"), "write"},
	} {
		d, err := door.New(table(t, "own", ":root = read", ". = write", ".git = write"), door.Setting{Roots: []string{dir}}, tt.limit)
		must(t, err)
		if got := mode(d, dir+"/.git/config"); got != tt.want {
			t.Errorf("%v: %s, want %s", tt.limit, got, tt.want)
		}
	}
}

// TestLimitsOfAll: where the profile holds nothing back, the others do all the same; and what an admin
// lets nobody read is not in a folder that is searched, either.
func TestLimitsOfAll(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "shop/a", "shop/keys/k", "shop/src/b")
	free := access.Profile{Name: access.FullAccess, Kind: access.Disabled}
	d, err := door.New(free, door.Setting{Roots: []string{dir + "/shop"}}, partial(table(t, "deny_read", "keys = deny")))
	must(t, err)
	for path, want := range map[string]access.Mode{"/shop/a": "write", "/shop/.git/hooks/x": "write", "/shop/keys/k": "deny", "": "write"} {
		if got := mode(d, dir+path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	if h := d.Inside(dir + "/shop"); h == nil || filepath.Base(h.Path) != "keys" {
		t.Errorf("%+v", h)
	}
	if h := d.Inside(dir + "/shop/src"); h != nil {
		t.Errorf("%+v", h)
	}
	if d.Table() != nil || !d.Denies() || d.Profile().Name != access.FullAccess {
		t.Error("the profile has lines now")
	}
	if d, err := door.New(free, door.Setting{Roots: []string{dir}}, free); d != nil || err != nil {
		t.Errorf("nothing holds: %v, %v", d, err)
	}
	if _, err := door.New(free, door.Setting{Roots: []string{dir}}, partial(table(t, "mine", "~/keys = deny"))); err == nil {
		t.Error("nobody said where ~ is, and it is a line nobody keeps to")
	}
}

// TestHole: a part that one table opens in what it shuts is named, unless another shuts it.
func TestHole(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "config/app.yaml", "config/x")
	own := table(t, "own", ":root = read", "config = deny", "config/app.yaml = read")
	for _, tt := range []struct {
		limit string
		want  int
	}{{"src = read", 1}, {"config/app.yaml = deny", 0}} {
		d, err := door.New(own, door.Setting{Roots: []string{dir}}, partial(table(t, "p", tt.limit)))
		must(t, err)
		if v := d.Ask(dir+"/config/x", access.Read); v.OK || len(v.But) != tt.want {
			t.Errorf("%s: %+v", tt.limit, v)
		}
	}
}

// TestRoots: a line of a project is about the folder its config is in, wherever kcodex was started; and a profile
// with more folders has its lines hold in those too.
func TestRoots(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "shop/.git/", "shop/web/config/k", "shop/config/k", "home/lib/config/k", "home/lib/a")
	limit := partial(table(t, "p", "config = deny"))
	limit.Files[0].In = dir + "/shop"
	own := table(t, "own", ":root = read", ". = write", "**/*.env = deny")
	own.Roots = []string{"~/lib"}
	d, err := door.New(own, door.Setting{Roots: []string{dir + "/shop/web"}, Project: dir + "/shop", Home: dir + "/home"}, limit)
	must(t, err)
	for path, want := range map[string]access.Mode{"/shop/config/k": "deny", "/shop/web/config/k": "write", "/shop/x": "read", "/home/lib/a": "write", "/home/lib/.env": "deny", "/home/lib/.git/config": "read", "/home/b": "read", "/shop/.env": "deny"} {
		if got := mode(d, dir+path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	var all []string
	for _, t := range d.Tables() {
		for _, l := range d.Lines(t) {
			all = append(all, strings.ReplaceAll(fmt.Sprint(l.Path, " ", l.Pattern, " ", l.Mode), dir, "DIR"))
		}
	}
	if want := []string{"/  read", ".  write", "DIR/home/lib  write", ". **/*.env deny", "DIR/home/lib **/*.env deny", "DIR/shop **/*.env deny", "DIR/shop/config  deny"}; !reflect.DeepEqual(all, want) {
		t.Errorf("%q, want\n%q", all, want)
	}
}

// TestSaidLater: of two lines about one place, each in its own words, the later counts, and deny before that; of two that
// were said at once write does, as in Codex. What is said of them is what comes of them.
func TestSaidLater(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "shop/docs/a")
	for _, tt := range []struct {
		first, later access.Mode
		nth          int
		want         access.Mode
	}{
		{"write", "read", 1, "read"}, {"read", "write", 1, "write"}, {"deny", "write", 1, "deny"}, {"write", "deny", 1, "deny"},
		{"write", "read", 0, "write"}, {"read", "write", 0, "write"}, {"deny", "read", 0, "deny"},
	} {
		p := access.Profile{Name: "p", Files: []access.Line{{At: dir + "/shop/docs", Mode: tt.first}, {At: access.Workspace, Sub: "docs", Mode: tt.later, Nth: tt.nth}}}
		for range 2 { // and the other way round in the table
			d, err := door.New(p, door.Setting{Roots: []string{dir + "/shop"}})
			must(t, err)
			said := d.Lines(d.Tables()[0])
			if got := mode(d, dir+"/shop/docs/a"); got != tt.want || len(said) != 1 || said[0] != (door.Said{Path: "docs", Mode: tt.want}) {
				t.Errorf("%+v: %s, and it is said %v", tt, got, said)
			}
			p.Files[0], p.Files[1] = p.Files[1], p.Files[0]
		}
	}
}

// TestVain: who wrote a line that gives nothing hears of it. What came with kcodex nobody wrote.
func TestVain(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "shop/src/", "keys/k")
	own := table(t, "own", ":root = read", ". = write", dir+"/keys = read (config.toml:3)", "src = write (config.toml:4)")
	d, err := door.New(own, door.Setting{Roots: []string{dir + "/shop"}},
		partial(table(t, "p", "/ = write (shop:1)", "src = write (shop:2)", ".git = write (shop:3)", "docs = read (shop:4)")),
		partial(table(t, "deny_read", dir+"/keys = deny (etc:1)")))
	must(t, err)
	var all []string
	for _, v := range d.Vain() {
		all = append(all, v.Line.From+" by "+v.By.Line.From+string(v.By.Line.Mode))
	}
	if want := []string{"config.toml:3 by etc:1deny", "shop:1 by read"}; !reflect.DeepEqual(all, want) {
		t.Errorf("%q, want %q", all, want)
	}
}

// TestPermissions: who keeps a copy has one of their own, and it has two names if an admin's holds in the place
// of what was asked for.
func TestPermissions(t *testing.T) {
	p := &door.Permissions{Profile: table(t, "corp", ". = read"), Limits: []access.Profile{table(t, "mine", ". = write")}, Name: "mine"}
	c := p.Clone()
	p.Limits[0].Files[0].Mode, p.Limits[0].Name = access.Deny, "x"
	if c.Limits[0].Files[0].Mode != access.Write || c.Called() != "mine" || c.InForce() != "corp" || !c.Holds() || len(c.Others()) != 1 {
		t.Errorf("%+v", c)
	}
	var none *door.Permissions
	if none.Called() != "" || none.InForce() != "" || none.Holds() || none.Others() != nil || none.Clone() != nil {
		t.Error("nil is something")
	}
}

// flat is one table that comes to what all of d's come to together: a cage has one (Lesson 120). Each place that any
// of them has a line about has what all of them let there. That is enough: between two such places next to each
// other on the way to a file, none of them changes its mind.
func flat(d *door.Door, at door.Setting) access.Profile {
	p := access.Profile{Name: "flat", Files: []access.Line{{At: access.Root, Mode: mode(d, "/")}}}
	for _, t := range d.Tables() {
		for _, e := range t.Entries() {
			switch {
			case e.Kept != "":
			case e.Glob != nil:
				p.Files = append(p.Files, access.Line{At: e.Place.Path, Sub: strings.TrimPrefix(e.Sub, strings.TrimPrefix(e.Place.Path, at.Roots[0]+"/")+"/"), Mode: access.Deny})
			default:
				p.Files = append(p.Files, access.Line{At: e.Place.Path, Mode: mode(d, e.Place.Path)})
			}
		}
	}
	return p
}

// TestTwinsAdded: a folder that the profile adds is one the session works in too. A file in there that a line of the
// admin's about the whole disk shuts is found by its second name, and nothing is listed but those folders.
func TestTwinsAdded(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	lay(t, tmp, "shop/x", "lib/secrets.yaml", "lib/twin => lib/secrets.yaml", "notes/n")
	var listed []string
	defer door.Listed(func(dir string) { listed = append(listed, filepath.Base(dir)) })()
	own := access.Profile{Name: "own", Files: []access.Line{{At: access.Root, Mode: access.Read}}, Roots: []string{"~/lib"}}
	admin := access.Profile{Name: "deny_read", Partial: true, Files: []access.Line{{At: tmp, Sub: "**/secrets.yaml", Mode: access.Deny}}}
	d, err := door.New(own, door.Setting{Roots: []string{tmp + "/shop"}, Home: tmp}, admin)
	must(t, err)
	if got := mode(d.Now(), tmp+"/lib/twin"); got != access.Deny || strings.Join(listed, " ") != "shop lib" {
		t.Errorf("%s, and %q is listed", got, listed)
	}
}

// TestLimitsWalk makes up a profile and two more tables, and asks about each file: what comes of it is the least that
// one of them lets, asked alone. So whatever somebody writes into a table that limits, it gives nothing.
func TestLimitsWalk(t *testing.T) {
	real, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	dir := real + "/w"
	lay(t, dir, "a/b/c", "a/b/.git/x", "a/.env", "a/d/e", "b/c", "b/l -> ../a/b", "b/.git/x", "c", "t => a/d/e")
	at := door.Setting{Roots: []string{dir}}
	places := []string{".", "a", "a/b", "a/b/c", "a/d", "a/d/e", "b", "b/c", "b/l", "b/l/c", "c", "a/b/.git", "b/.git", "new/er"}
	paths := append([]string{"a/b/new", "a/.env", "b/.env", "new", "new/er/x", "t", "a/b/.git/x", "b/.git/x", "b/l/new", "../out"}, places...)
	over := map[access.Mode]int{access.Deny: 0, access.Read: 1, access.Write: 2}
	saw := map[string]int{}
	for seed := range uint64(200) {
		r := rand.New(rand.NewPCG(seed, 119))
		make := func(name string) access.Profile {
			p := access.Profile{Name: name}
			if r.IntN(3) > 0 {
				p.Files = append(p.Files, access.Line{At: access.Root, Mode: []access.Mode{access.Read, access.Read, access.Write}[r.IntN(3)]})
			}
			for range r.IntN(5) {
				l := access.Line{At: access.Workspace, Sub: places[r.IntN(len(places))], Mode: []access.Mode{access.Deny, access.Read, access.Write}[r.IntN(3)]}
				if l.Sub == "." {
					l.Sub = ""
				}
				if r.IntN(5) == 0 {
					l.Sub, l.Mode = []string{"**/.env", "a/*/c", "*/c"}[r.IntN(3)], access.Deny
				}
				p.Files = append(p.Files, l)
			}
			return p
		}
		own := make("own")
		if r.IntN(6) == 0 {
			own = access.Profile{Name: access.FullAccess, Kind: access.Disabled}
		}
		limits := []access.Profile{make("p"), make("q")}
		for i := range limits {
			limits[i].Partial = r.IntN(3) > 0
		}
		limits = limits[:r.IntN(3)]
		d, err := door.New(own, at, limits...)
		must(t, err)
		alone := []*door.Door{}
		for i := range limits {
			a, err := door.New(access.Profile{Kind: access.Disabled}, at, limits[i])
			must(t, err)
			alone = append(alone, a)
		}
		base, err := door.New(own, at)
		must(t, err)
		now := d.Now() // what is on the disk does not change meanwhile
		one, err := door.New(flat(now, at), at)
		must(t, err)
		d, base, one = now, base.Now(), one.Now()
		for i := range alone {
			alone[i] = alone[i].Now()
		}
		for _, path := range paths {
			path = filepath.Join(dir, path)
			got, want := mode(d, path), mode(base, path)
			for _, a := range alone {
				if m := mode(a, path); over[m] < over[want] {
					want = m
					saw["taken to "+string(m)]++
				}
			}
			if got != want {
				t.Fatalf("seed %d: %s: %s, want %s\n%v\n%v", seed, path, got, want, own, limits)
			}
			if d == nil || strings.Contains(path, ".git") || strings.HasSuffix(path, "/t") || strings.HasSuffix(path, "/e") {
				continue // what is kept, and a second name, a table of places says nothing of
			}
			if got := mode(one, path); got != want {
				t.Fatalf("seed %d: %s: in one table %s, want %s\n%v\n%v\n%v", seed, path, got, want, own, limits, flat(d, at))
			}
			saw["in one"]++
		}
	}
	for _, what := range []string{"taken to deny", "taken to read", "in one"} {
		if saw[what] < 80 {
			t.Errorf("%s: %d times", what, saw[what])
		}
	}
}
