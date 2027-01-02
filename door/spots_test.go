package door_test

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
)

// TestSpots: two tables in one list, those near the top first. That it says what the tables say of any file there is,
// TestLimitsWalk sees to.
func TestSpots(t *testing.T) {
	dir := real(t)
	lay(t, dir, "shop/config/secrets.yaml", "shop/src/a.go", "shop/keys -> store", "shop/store/k", "shop/old -> src")
	d, err := door.New(table(t, "own", ":root = read", ". = write", "keys = deny", "old = read"), door.Setting{Roots: []string{dir + "/shop"}},
		partial(table(t, "admin", "config/secrets.yaml = deny", "src = write", "**/*.env = deny")))
	must(t, err)
	var got []string
	for _, s := range d.Spots() {
		via := ""
		for _, v := range s.Via {
			via += " by " + strings.TrimPrefix(v, dir)
		}
		got = append(got, fmt.Sprintf("%s %v %v%s", strings.TrimPrefix(s.Path, dir), s.Read.OK, s.Write.OK, via))
	}
	want := []string{"/ true false", "/shop true true", "/shop/src true false by /shop/old", "/shop/store false false by /shop/keys", "/shop/config/secrets.yaml false false"}
	if !slices.Equal(got, want) {
		t.Errorf("%q,\nwant %q", got, want)
	}
	if p := d.Patterns(); len(p) != 1 || p[0].Glob.String() != "**/*.env" {
		t.Errorf("patterns %v", p)
	}
	var none *door.Door
	if none.Spots() != nil || none.Patterns() != nil {
		t.Error("no door says something")
	}
}

// TestFind: the other names of what is denied, and what fits a pattern.
func TestFind(t *testing.T) {
	dir := real(t)
	lay(t, dir, "shop/config/key", "shop/a/twin => shop/config/key", "shop/src/a.go", "shop/b.go => shop/src/a.go", "shop/vault/v", "shop/out => shop/vault/v", "shop/deep/er/x.env", "shop/x => shop/deep/er/x.env",
		"shop/made.env/in/side", "shop/side => shop/made.env/in/side", "else/where => shop/config/key")
	for name, tt := range map[string]struct {
		lines            []string
		fits, names, out string
	}{
		"nothing is shut": {[]string{". = write"}, "", "", ""},
		"a file, and one name is not in the project": {[]string{". = write", "config/key = deny"}, "", "a/twin", "config/key"},
		"a folder":           {[]string{". = write", "vault = deny"}, "", "out vault/v", ""},
		"a pattern":          {[]string{". = write", "**/*.env = deny"}, "deep/er/x.env made.env", "deep/er/x.env made.env/in/side side x", ""},
		"only to be read":    {[]string{". = write", "src/a.go = read"}, "", "b.go", ""},
		"no second name":     {[]string{". = write", "src = read"}, "", "", ""},
		"one that is not is": {[]string{". = write", "config/no = deny"}, "", "", ""},
	} {
		d := open(t, door.Setting{Roots: []string{dir + "/shop"}}, append([]string{":root = read"}, tt.lines...)...)
		f := d.Find(d.Spots(), false)
		short := func(all []string) string {
			for i, p := range all {
				all[i], _ = filepath.Rel(dir+"/shop", p)
			}
			slices.Sort(all)
			return strings.Join(all, " ")
		}
		var names []string
		for _, s := range f.Names {
			names = append(names, s.Path)
			if s.Write.OK {
				t.Errorf("%s: %s may be written by that name", name, s.Path)
			}
		}
		fits, others, out := short(f.Fits), short(names), short(f.Elsewhere)
		if fits != tt.fits || others != tt.names || out != tt.out || f.Short {
			t.Errorf("%s: fits %q, names %q, elsewhere %q, short %v", name, fits, others, out, f.Short)
		}
	}
}

// TestFindWhere: a line about all of the disk, or about a folder outside, has nobody go through the disk, or through
// what a Mac asks the user about. What it says of a file of the project it says by each of its names.
func TestFindWhere(t *testing.T) {
	home := real(t)
	lay(t, home, "shop/config/secrets.yaml", "shop/web/twin => shop/config/secrets.yaml", "shop/mine", "store/mine => shop/mine", ".ssh/id", "shop/id => .ssh/id", ".ssh/known/h",
		"Library/Mail/m", "shop/m => Library/Mail/m", "other/secrets.yaml", "shop/o => other/secrets.yaml")
	var many []string
	for i := range 400 {
		many = append(many, fmt.Sprintf("big/%d/f", i))
	}
	lay(t, home, many...)
	all := "shop shop/config shop/web"
	for name, tt := range map[string]struct {
		lines                         []string
		names, out, unseen, listed, x string
	}{
		"a pattern for the whole disk": {lines: []string{":root = read", "/**/secrets.yaml = deny"}, names: "shop/config/secrets.yaml shop/web/twin", listed: all},
		"and for all of home":          {lines: []string{":root = read", "~/**/secrets.yaml = deny"}, names: "shop/config/secrets.yaml shop/web/twin", listed: all},
		"the whole disk":               {lines: []string{":root = deny", ". = write", "config = deny"}, names: "shop/config/secrets.yaml shop/web/twin", listed: all},
		"home":                         {lines: []string{":root = read", "~ = deny", ". = write"}, listed: all},
		"a little folder outside":      {lines: []string{":root = read", "~/.ssh = deny"}, names: "shop/id", listed: ".ssh .ssh/known " + all},
		"a big one":                    {lines: []string{":root = read", "~/big = deny"}, unseen: "big", listed: "big"},
		"one that a Mac asks about":    {lines: []string{":root = read", "~/Library/Mail = deny"}, unseen: "Library/Mail", x: "darwin"},
	} {
		if tt.x != "" && tt.x != runtime.GOOS {
			continue
		}
		d := open(t, door.Setting{Roots: []string{home + "/shop"}, Home: home}, tt.lines...)
		short := func(all []string) string {
			for i, p := range all {
				all[i], _ = filepath.Rel(home, p)
			}
			slices.Sort(all)
			return strings.Join(slices.DeleteFunc(slices.Compact(all), func(s string) bool { return strings.HasPrefix(s, "big/") }), " ")
		}
		spots := d.Spots()
		var listed, names []string
		done := door.Listed(func(dir string) { listed = append(listed, dir) })
		f := d.Find(spots, false)
		done()
		for _, s := range f.Names {
			names = append(names, s.Path)
		}
		if a, b, c, e := short(names), short(f.Elsewhere), short(f.Unseen), short(listed); a != tt.names || b != tt.out || c != tt.unseen || e != tt.listed || f.Short {
			t.Errorf("%s: names %q, elsewhere %q, unseen %q, listed %q, %v", name, a, b, c, e, f.Short)
		}
	}
}

// TestFindTwoTables: one table denies a folder that another says nothing of. That it is shut is what both come to; that
// it is denied, and a file in there by any name, one of them says.
func TestFindTwoTables(t *testing.T) {
	home := real(t)
	lay(t, home, "shop/web/twin", "shop/config/secrets.yaml => shop/web/twin")
	own := access.Profile{Name: "own", Files: []access.Line{{At: home + "/shop/config", Mode: access.Read}}}
	other := access.Profile{Name: "other", Files: []access.Line{{At: access.Root, Mode: access.Read}, {At: home + "/shop/web", Mode: access.Deny}}}
	d, err := door.New(own, door.Setting{Roots: []string{home + "/shop"}, Home: home}, other)
	must(t, err)
	d = d.Now()
	if v := d.Ask(home+"/shop/config/secrets.yaml", access.Read); v.OK {
		t.Fatalf("the door lets it: %+v", v)
	}
	f := d.Find(d.Spots(), false)
	i := slices.IndexFunc(f.Names, func(s door.Spot) bool { return s.Path == home+"/shop/config/secrets.yaml" })
	if len(f.Names) != 2 || i < 0 || f.Names[i].Read.OK { // which comes first is the disk's to say
		t.Errorf("%+v", f)
	}
}

// TestFindShort: in a big project it stops, and says so. In a hurry it stops sooner.
func TestFindShort(t *testing.T) {
	dir := real(t)
	lay(t, dir, "shop/key", "shop/zz => shop/key")
	for i := range 101 {
		var files []string
		for j := range 100 {
			files = append(files, fmt.Sprintf("shop/m/%d/%d", i, j))
		}
		lay(t, dir, files...)
	}
	d := open(t, door.Setting{Roots: []string{dir + "/shop"}}, ". = write", "key = deny")
	if f := d.Find(d.Spots(), false); f.Short || len(f.Names) != 1 || f.Elsewhere != nil {
		t.Errorf("with time: %+v", f)
	}
	if f := d.Find(d.Spots(), true); !f.Short {
		t.Errorf("in a hurry: %+v", f)
	}
}

// TestNetwork: all of the tables have to let it; one that somebody shut stays shut; and a profile that holds nothing
// back holds no network back.
func TestNetwork(t *testing.T) {
	top := []access.Line{{At: access.Root, Mode: access.Read}}
	on, unsaid, off := access.Profile{Files: top, Network: true}, access.Profile{Files: top}, access.Profile{Files: top, Offline: true}
	for name, tt := range map[string]struct {
		own       access.Profile
		limits    []access.Profile
		on, final bool
	}{
		"on":               {on, nil, true, false},
		"not said":         {unsaid, nil, false, false},
		"off":              {off, nil, false, true},
		"on, and off":      {on, []access.Profile{off}, false, true},
		"on, and not said": {on, []access.Profile{unsaid}, false, false},
		"on, and no table": {on, []access.Profile{{Name: access.FullAccess, Kind: access.Disabled}}, true, false},
	} {
		d, err := door.New(tt.own, door.Setting{Roots: []string{t.TempDir()}}, tt.limits...)
		must(t, err)
		if on, final := d.Network(); on != tt.on || final != tt.final {
			t.Errorf("%s: %v, for good: %v", name, on, final)
		}
	}
	if on, final := (*door.Door)(nil).Network(); !on || final {
		t.Error("no door, and no network")
	}
}

// TestMinimal: what programs need is to be read if each table says so, one way or the other.
func TestMinimal(t *testing.T) {
	at := door.Setting{Roots: []string{t.TempDir()}}
	for name, tt := range map[string]struct {
		lines []string
		want  bool
	}{"all there is": {[]string{":root = read"}, true}, "it says so": {[]string{":minimal = read", ". = read"}, true}, "it does not": {[]string{". = read"}, false}} {
		if got := open(t, at, tt.lines...).Minimal(); got != tt.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func real(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	return dir
}
