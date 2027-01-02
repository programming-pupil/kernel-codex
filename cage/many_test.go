package cage_test

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/door"
)

// What is too much is never given to the system here, not to try what it does then: these tests read the rules. Those
// that run a command have their rules from Args, as all do, and that gives out none that are over the limit.

var expression = regexp.MustCompile(`\(regex "((?:[^"\\]|\\.)*)"\)`)

// limited fails if there is more in p's rules than the system is to be given, and is their text and the paths.
func limited(t *testing.T, p *cage.Plan, what string) (rules string, paths []string) {
	t.Helper()
	rules, paths, err := p.Rules(false)
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if s := tooMuch(rules, paths); s != "" {
		t.Errorf("%s: %s", what, s)
	}
	return rules, paths
}

// tooMuch is what there is too much of in rules, counted here and not as Args does it: what is over the limit is not
// given to the system by these tests, whatever becomes of Args.
func tooMuch(rules string, paths []string) string {
	all := expression.FindAllStringSubmatch(rules, -1)
	if n := len(rules) + len(strings.Join(paths, "")); n > 30_000 || len(all) > 50 || len(all) != strings.Count(rules, "(regex ") || len(paths) > 32 {
		return fmt.Sprintf("%d letters, %d expressions, %d paths", n, len(all), len(paths))
	}
	for _, m := range all {
		text := strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(m[1])
		below := strings.TrimLeft(strings.TrimPrefix(text, "^"), "/[^]*") // what is above is /[^/]*/[^/]* and no more than that
		if len(text) > 1000 || strings.Count(below, "(/[^/]+)*") > 2 || branches(below) > 20 || strings.Contains(below, "[^/]*[^/]*") || singles(below) > 3 {
			return fmt.Sprintf("%d letters in one, %d branches: %s", len(text), branches(below), text)
		}
	}
	return ""
}

// singles is how many ? and [a-c] text has: each has any number of marks after it, as bytes or as letters.
func singles(text string) int {
	return strings.Count(text, ")(\314[") + strings.Count(text, ")[^\001-\177]*")
}

// branches is how many there are in the biggest (a|b|c) of text, but for those that say what one letter may be.
func branches(text string) (most int) {
	var open []int
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '[':
			for i++; i < len(text)-1 && (text[i] != ']' || text[i-1] == '['); i++ {
			}
		case '(':
			open = append(open, 1)
		case '|':
			if len(open) > 0 {
				open[len(open)-1]++
			}
		case ')':
			if len(open) > 0 {
				most, open = max(most, open[len(open)-1]), open[:len(open)-1]
			}
		}
	}
	return most
}

// TestManyFolders: a pattern fits something in each of many packages. What is around one is to stay, and up to a number
// each is named; beyond, they stay by what they are called like, and so does nothing else.
func TestManyFolders(t *testing.T) {
	for _, n := range []int{5, 60, 200, 201, 700} {
		dir := shop(t)
		for i := range n {
			in := fmt.Sprintf("%s/packages/p%d", dir, i)
			must(t, os.MkdirAll(in+"/config", 0o700))
			must(t, os.Mkdir(in+"/dist", 0o700))
			must(t, os.WriteFile(in+"/config/key.pem", []byte("made-up\n"), 0o600))
		}
		d, err := door.New(access.Profile{Name: "shop", Files: []access.Line{{At: access.Root, Mode: access.Read}, {At: access.Workspace, Mode: access.Write}, {At: access.Workspace, Sub: "**/*.pem", Mode: access.Deny}}},
			door.Setting{Roots: []string{dir}})
		must(t, err)
		for _, kind := range []cage.Kind{cage.Look, cage.Agreed, cage.Whole} {
			p := cage.Of(d, kind)
			limited(t, p, fmt.Sprint(n, " ", kind))
			if got := fmt.Sprint(p.Alike); kind != cage.Look && (n > 200) != (got == "["+dir+"/packages/*/config]") || p.Short {
				t.Errorf("%d %s: %s, short %v", n, kind, got, p.Short)
			}
		}
		if n != 60 && n != 201 || cage.Here().Err != nil {
			continue
		}
		for _, kind := range []cage.Kind{cage.Agreed, cage.Whole} {
			out, _ := run(t, cage.Of(d, kind), dir, `cat packages/p7/config/key.pem; mv packages/p7/config packages/p7/c; mv packages/p8 ../elsewhere/p8; mv packages p; cat packages/p7/c/* ../elsewhere/p8/config/* p/p9/config/*`)
			if strings.Contains(out, "made-up") || strings.Count(out, "Operation not permitted") != 4 {
				t.Errorf("%d %s: %s", n, kind, out)
			}
			if out, code := run(t, cage.Of(d, kind), dir, `rm -r packages/p7/dist && mkdir packages/new && mv packages/new packages/n2 && rm -r packages/n2/ 2>&1; echo x >packages/p7/config/a && mv packages/p7/config/a packages/p7/b && rm packages/p7/b && mkdir packages/p7/dist`); n == 60 && code != 0 || strings.Contains(out, "/p7/") {
				t.Errorf("%d %s: what goes on beside it: %s", n, kind, out)
			}
		}
	}
}

// TestManyNames: a denied file with more names than the system is given each of. What is left out is said, and a few
// are not.
func TestManyNames(t *testing.T) {
	for n, short := range map[int]bool{20: false, 130: true} {
		dir := shop(t)
		var paths []string
		for i := range n {
			path := fmt.Sprintf("%s/src/twin%d", dir, i)
			must(t, os.Link(dir+"/config/secrets.yaml", path))
			paths = append(paths, path)
		}
		for _, kind := range []cage.Kind{cage.Look, cage.Agreed, cage.Whole} {
			p := cage.Of(shopTable(t, dir), kind)
			if p.Short != short { // which is what the user is told of (TestNotes)
				t.Errorf("%s, %d names: short %v", kind, n, p.Short)
			}
			limited(t, p, fmt.Sprintf("%s, %d names", kind, n))
			if cage.Here().Err != nil {
				continue
			}
			open := 0
			for _, got := range in(t, p, paths) {
				if got.Read == "" {
					open++
				}
			}
			if (open > 0) != short {
				t.Errorf("%s: %d of %d names open it", kind, open, n)
			}
		}
	}
}

// TestManyLines: more lines than are given one by one come to fewer rules that say the same; and too many come to none,
// and an error that says what to do.
func TestManyLines(t *testing.T) {
	dir := shop(t)
	for _, n := range []int{20, 150, 400, 3000} {
		lines := []access.Line{{At: access.Root, Mode: access.Read}, {At: access.Workspace, Mode: access.Write}}
		for i := range n {
			lines = append(lines, access.Line{At: access.Workspace, Sub: fmt.Sprintf("deep/%d/s%d", i%7, i), Mode: []access.Mode{access.Deny, access.Deny, access.Read}[i%3]})
			must(t, os.MkdirAll(fmt.Sprintf("%s/deep/%d/s%d", dir, i%7, i), 0o700))
		}
		d, err := door.New(access.Profile{Name: "shop", Files: lines}, door.Setting{Roots: []string{dir}})
		must(t, err)
		p := cage.Of(d, cage.Whole)
		if n == 3000 {
			if _, _, err := p.Rules(true); err == nil || !strings.Contains(err.Error(), "Fewer lines do") {
				t.Errorf("%d: %v", n, err)
			}
			if s := cage.Here(); s.Err == nil {
				if args, err := s.Args(p); err == nil || args != nil {
					t.Errorf("%d: %.100q, %v", n, args, err)
				}
			}
			continue
		}
		limited(t, p, fmt.Sprint(n, " lines"))
		if n == 400 || cage.Here().Err != nil {
			continue
		}
		var paths []string
		for i := range n {
			paths = append(paths, fmt.Sprintf("%s/deep/%d/s%d", dir, i%7, i), fmt.Sprintf("%s/deep/%d/s%dx", dir, i%7, i))
		}
		for i, got := range in(t, p, paths) {
			line := i / 2
			if shut := i%2 == 0 && line%3 != 2; shut != (got.Read == "EPERM") || (i%2 == 0) != (got.Write == "EPERM") {
				t.Errorf("%d: %s: read %q, write %q", n, got.Path, got.Read, got.Write)
			}
		}
	}
}

// TestDoubles: where the system would take another folder for the one that a line is about, no more is let than around
// it, and the plan says so. Here each second one is said to have such a double, for most disks of a Mac have none
// (TestWalk makes some, if TMPDIR is on one that does).
func TestDoubles(t *testing.T) {
	for _, n := range []int{4, 60} {
		dir := shop(t)
		lines := []access.Line{{At: access.Root, Mode: access.Read}, {At: access.Workspace, Sub: "gen", Mode: access.Deny}, {At: access.Workspace, Sub: "docs", Mode: access.Read}}
		var paths []string
		for i := range n {
			sub := fmt.Sprintf("gen/%d", i)
			if i%4 > 1 {
				sub = fmt.Sprintf("out/%d", i)
			}
			lines = append(lines, access.Line{At: access.Workspace, Sub: sub, Mode: access.Write})
			paths = append(paths, dir+"/"+sub)
			must(t, os.MkdirAll(dir+"/"+sub, 0o700))
		}
		d, err := door.New(access.Profile{Name: "shop", Files: lines}, door.Setting{Roots: []string{dir}})
		must(t, err)
		done := cage.Double(func(path string) bool {
			i := slices.Index(paths, path)
			return i >= 0 && i%2 == 1 || path == dir+"/docs" // of which no more is let than around it anyway
		})
		p := cage.Of(d, cage.Whole)
		done()
		if len(p.Doubles) != n/2 || !slices.Contains(p.Doubles, dir+"/gen/1") || slices.Contains(p.Doubles, dir+"/docs") {
			t.Errorf("%d: %q", n, p.Doubles)
		}
		limited(t, p, fmt.Sprint(n, " lines"))
		if cage.Here().Err != nil {
			continue
		}
		for i, got := range in(t, p, paths) {
			read, write := i%2 == 0 || i%4 > 1, i%2 == 0
			if read != (got.Read != "EPERM") || write != (got.Write != "EPERM") {
				t.Errorf("%d: %s: read %q, write %q", n, got.Path, got.Read, got.Write)
			}
		}
	}
}

// TestManyPatterns: those that are about a name at any depth are in one rule, if there are many.
func TestManyPatterns(t *testing.T) {
	dir := shop(t)
	lines := []access.Line{{At: access.Root, Mode: access.Read}, {At: access.Workspace, Mode: access.Write}}
	for i := range 90 {
		lines = append(lines, access.Line{At: access.Workspace, Sub: []string{"**/*.e%d", "**/k%d-*.{a,b}", "deep/**/x%d"}[min(i%20, 2)%3], Mode: access.Deny})
		lines[len(lines)-1].Sub = fmt.Sprintf(lines[len(lines)-1].Sub, i)
		if i%20 > 1 {
			lines[len(lines)-1].Sub = fmt.Sprintf("**/f%d", i)
		}
	}
	d, err := door.New(access.Profile{Name: "shop", Files: lines}, door.Setting{Roots: []string{dir}})
	must(t, err)
	p := cage.Of(d, cage.Agreed)
	limited(t, p, "90 patterns")
	if cage.Here().Err != nil {
		return
	}
	var paths []string
	for _, name := range []string{"a.e0", "a.e20", "k21-x.b", "k21-x.c", "f2", "f89", "f2x", "a.e1", "a.e200"} {
		paths = append(paths, dir+"/src/"+name)
		must(t, os.WriteFile(dir+"/src/"+name, []byte("x"), 0o600))
	}
	for i, got := range in(t, p, paths) {
		if shut := d.Ask(paths[i], access.Read).Line.Mode == access.Deny; shut != (got.Read == "EPERM") {
			t.Errorf("%s: denied %v, and the system %q", got.Path, shut, got.Read)
		}
	}
}

// TestOddPatternsTogether: what is said of a name with é in it is as good in one rule with others, of which some are
// about one letter that is not said which: half of that is no text, and é is only looked for in what is one. And there
// are as few of those in one rule as in one pattern.
func TestOddPatternsTogether(t *testing.T) {
	dir := shop(t)
	lines := []access.Line{{At: access.Root, Mode: access.Read}, {At: access.Workspace, Mode: access.Write}}
	for i := range 40 { // so many that they are not given one by one
		must(t, os.Mkdir(fmt.Sprintf("%s/p%d", dir, i), 0o700))
		lines = append(lines, access.Line{At: access.Workspace, Sub: fmt.Sprintf("p%d", i), Mode: access.Read})
	}
	for _, glob := range []string{"**/clé.*", "**/?.key", "**/???.ini", "**/[a-c].txt", "**/é?.md", "**/*.pem"} {
		lines = append(lines, access.Line{At: access.Workspace, Sub: glob, Mode: access.Deny})
	}
	var paths []string
	for _, name := range []string{"clé.pub", "cle.pub", "a.key", "é.key", "ab.key", "abc.ini", "déc.ini", "ab.ini", "b.txt", "é.txt", "éa.md", "éé.md", "é.md", "x.pem"} {
		paths = append(paths, dir+"/src/"+name)
		must(t, os.WriteFile(dir+"/src/"+name, []byte("x"), 0o600))
	}
	d, err := door.New(access.Profile{Name: "shop", Files: lines}, door.Setting{Roots: []string{dir}})
	must(t, err)
	for _, kind := range []cage.Kind{cage.Look, cage.Whole} {
		p := cage.Of(d, kind)
		rules, _ := limited(t, p, string(kind))
		if kind == cage.Whole && !slices.ContainsFunc(expression.FindAllString(rules, -1), func(s string) bool {
			return strings.Contains(s, "cl") && strings.Contains(s, "pem")
		}) { // one that only looks has nothing to hear of p0, for it may write nowhere
			t.Errorf("%s: no two of them are in one rule, and this is about those that are:\n%q", kind, rules)
		}
		if cage.Here().Err != nil {
			continue
		}
		for i, got := range in(t, p, paths) {
			if ok := d.Ask(paths[i], access.Read).OK; ok != (got.Read == "") {
				t.Errorf("%s: %s: the door lets it be read %v, and the system says %q", kind, got.Path, ok, got.Read)
			}
		}
	}
}

// TestJustFits: patterns that no one rule can be about, one more each time. Before there are too many of them for the
// system, Rules says so, and it counts the expressions that kcodex puts there itself.
func TestJustFits(t *testing.T) {
	dir := shop(t)
	for _, kind := range []cage.Kind{cage.Look, cage.Agreed, cage.Whole} {
		fit, not := 0, 0
		for n := 40; n < 56; n++ {
			lines := []access.Line{{At: access.Root, Mode: access.Read}, {At: access.Workspace, Mode: access.Write}}
			for i := range n {
				lines = append(lines, access.Line{At: access.Workspace, Sub: fmt.Sprintf("**/n%d-??.key", i), Mode: access.Deny})
			}
			d, err := door.New(access.Profile{Name: "shop", Files: lines}, door.Setting{Roots: []string{dir}})
			must(t, err)
			p := cage.Of(d, kind)
			if _, _, err := p.Rules(false); err != nil {
				not++
				continue
			}
			fit++
			limited(t, p, fmt.Sprintf("%s, %d patterns", kind, n))
		}
		if fit == 0 || not == 0 {
			t.Errorf("%s: %d fit, %d do not", kind, fit, not)
		}
	}
}

// TestMuchInOnePattern: there is an end to how many ** and * and ? the system is given to compare each file with. One
// with more fits more there, and the plan says which those are.
func TestMuchInOnePattern(t *testing.T) {
	dir := shop(t)
	for glob, want := range map[string]string{
		"**/*.key":                       "",
		"**/???.key":                     "",
		"*/*/a.key":                      "",
		"a/**/b/**/c":                    "",
		"**/a****b":                      "",
		"**/????.key":                    `(/[^/]+)*/([^/]*\.key|\?\?\?\?\.key)`,
		"**/" + strings.Repeat("?", 300): `(/[^/]+)*/([^/]*|` + strings.Repeat(`\?`, 300) + `)`,
		"**/" + strings.Repeat("[a-zé-ü]", 60) + "x": ``,
		"**/a/**/b/**/c":                 `(/[^/]+)*/c`,
		"a/**/*/**/x":                    `(/[^/]+)*/x`,
		"**/*/*/x":                       `(/[^/]+)*/x`,
		"src/a*b*c*d*e*f":                `/(a[^/]*f|a\*b\*c\*d\*e\*f)`,
		"a/**/b/**/c/**":                 `]*`,
		"**/" + strings.Repeat("x", 980): ``,
	} {
		d := shopTable(t, dir, access.Line{At: access.Workspace, Sub: glob, Mode: access.Deny})
		p := cage.Of(d, cage.Agreed)
		rules, _ := limited(t, p, glob)
		wide := slices.ContainsFunc(p.Wider, func(e access.Entry) bool { return e.Sub == glob })
		if (len(glob) > 200 || want != "") != wide || len(p.Wider) > 1 {
			t.Errorf("%.40s: wider: %v", glob, p.Wider)
		}
		if text := strings.ReplaceAll(rules, `\\`, `\`); want != "" && !strings.Contains(text, want+"(/.*)?$") {
			t.Errorf("%.40s: no %.60s in\n%.3000s", glob, want, text)
		}
	}
}

// TestManyWalk makes up many folders and lines and reads the rules: none is over the limit, and each folder that is to
// stay is in one of them.
func TestManyWalk(t *testing.T) {
	seed := rand.Uint64()
	r := rand.New(rand.NewPCG(seed, 120))
	few, alike := 0, 0
	for range 40 {
		top, err := filepath.EvalSymlinks(t.TempDir())
		must(t, err)
		names := slices.DeleteFunc(slices.Clone(odd), func(name string) bool { return strings.Contains(name, "\n") }) // the rules are read line by line here
		if r.IntN(2) == 0 {
			names = nil
			for i := range 1 + r.IntN(60) {
				names = append(names, fmt.Sprintf("n%d%s", i, strings.Repeat("x", r.IntN(60))))
			}
		}
		for range r.IntN(500) {
			path := top + "/w"
			for range 1 + r.IntN(5) {
				path += "/" + names[r.IntN(len(names))]
			}
			if os.MkdirAll(path, 0o700) == nil {
				_ = os.WriteFile(path+"/k.pem", nil, 0o600)
			}
		}
		must(t, os.MkdirAll(top+"/w", 0o700))
		d, err := door.New(access.Profile{Files: []access.Line{{At: access.Root, Mode: access.Read}, {At: access.Workspace, Mode: access.Write}, {At: access.Workspace, Sub: "**/*.pem", Mode: access.Deny}}}, door.Setting{Roots: []string{top + "/w"}})
		must(t, err)
		p := cage.Of(d, cage.Agreed)
		what := fmt.Sprintf("seed %d", seed)
		rules, paths := limited(t, p, what)
		var stay []*regexp.Regexp
		for line := range strings.Lines(rules) {
			if !strings.HasPrefix(line, "(deny file-write-unlink") {
				continue
			}
			for _, m := range expression.FindAllStringSubmatch(line, -1) {
				stay = append(stay, regexp.MustCompile("(?is)"+strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(m[1])))
			}
			for i, path := range paths {
				if strings.Contains(line, fmt.Sprintf(`(literal (param "P%d"))`, i)) {
					stay = append(stay, regexp.MustCompile("^"+regexp.QuoteMeta(path)+"$"))
				}
			}
		}
		if p.Alike != nil {
			alike++
		} else {
			few++
		}
		for _, path := range d.Find(d.Spots(), false).Fits {
			for dir := filepath.Dir(path); dir != "/"; dir = filepath.Dir(dir) {
				if !slices.ContainsFunc(stay, func(re *regexp.Regexp) bool { return re.MatchString(dir) }) {
					t.Fatalf("%s: %q may be called something else: %v\n%s", what, dir, p.Alike, rules)
				}
			}
		}
	}
	if few == 0 || alike == 0 {
		t.Errorf("%d with few, %d with many", few, alike)
	}
}
