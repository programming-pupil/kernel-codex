package cage

import (
	"cmp"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/access"
)

// How much the system is given for one command (Lesson 120). It reads the rules before the command begins, and looks at
// them again at each file that is opened, for everybody on this machine: so there is an end to how many there are, and
// to what may stand in one. Who has a line in their config that comes to more gets one that is less exact, and shuts
// more; and if that is too much as well, the command does not run, and they hear why. Nothing that is over the limit is
// given to the system to try.
const (
	mostText        = 30_000 // letters, in all
	mostExpressions = 50     // regular expressions
	mostBranches    = 20     // in one of them: (a|b|c)
	mostParams      = 32     // paths that are given by themselves: for each it goes through all of them
	longest         = 1000   // letters, in one expression

	mostDeep    = 2 // ** in one pattern, and as many names one after the other that say nothing but *
	mostStars   = 4 // * in one
	mostLetters = 3 // ? and [a-c] in one, and in one expression that several patterns share

	mostFolders = 200   // that are to stay and are named one by one
	mostNames   = 100   // of files with more names than one
	mostOfThem  = 8_000 // letters, for each of these two, from the folder on that all are in
)

// tame says whether a system is given way as it is.
func tame(way []access.Name) bool {
	deep, stars, row := 0, 0, 0
	for _, n := range way {
		if n.Deep || n.Text == "*" {
			row++
		} else {
			row = 0
		}
		if n.Deep {
			deep++
		}
		for _, p := range n.Pieces {
			if p.Any {
				stars++
			}
		}
		if row > mostDeep {
			return false
		}
	}
	return deep <= mostDeep && stars <= mostStars && singles(way) <= mostLetters
}

// singles is how many ? and [a-c] there are in way.
func singles(way []access.Name) (n int) {
	for _, name := range way {
		for _, p := range name.Pieces {
			if p.One() {
				n++
			}
		}
	}
	return n
}

// wider is a way that fits all that way fits, and more, with one ** in it and one * at the most: **/a?/**/b??.key is
// **/b*.key.
func wider(way []access.Name) []access.Name {
	plain := func(n access.Name) bool { return !n.Deep && len(n.Pieces) == 1 && n.Pieces[0].Text != "" }
	first := slices.IndexFunc(way, func(n access.Name) bool { return !plain(n) })
	if first < 0 {
		return way
	}
	out, last := slices.Clip(way[:first]), way[len(way)-1]
	if last.Deep {
		return out // all there is in there
	}
	if first < len(way)-1 {
		out = append(out, access.Name{Deep: true})
	}
	if plain(last) {
		return append(out, last)
	}
	n := access.Name{Text: last.Text}
	if p := last.Pieces[0]; p.Text != "" {
		n.Pieces = append(n.Pieces, p)
	}
	n.Pieces = append(n.Pieces, access.Piece{Any: true})
	if p := last.Pieces[len(last.Pieces)-1]; p.Text != "" {
		n.Pieces = append(n.Pieces, p)
	}
	return append(out, n)
}

// Alike are folders that are called alike, below In: packages, *, config are the folders config in those of packages,
// and packages and those themselves. All: and all folders in there.
type Alike struct {
	In    string
	Names []string // "": any
	All   bool
}

// String is how somebody would write it.
func (a Alike) String() string {
	names := []string{a.In}
	for _, n := range a.Names {
		names = append(names, cmp.Or(n, "*"))
	}
	if a.All {
		names = append(names, "**")
	}
	return filepath.Join(names...)
}

// key tells one from another, and a folder called * from any folder.
func (a Alike) key() string {
	key := strings.Join(a.Names, "/")
	if a.All {
		key += "//"
	}
	return key
}

// alike is what folders have in common, where there are too many to name each: where they differ most, any name will do.
// So in a project with five hundred packages that each have a key in config/, packages/a/node_modules can be removed as
// ever, and packages/a/config cannot.
func alike(folders []string) []Alike {
	top := around(folders)
	rows := map[string]Alike{}
	for _, path := range folders {
		a := Alike{In: top, Names: below(top, path)}
		rows[a.key()] = a
	}
	// again puts each through change; those that are the same then are one.
	again := func(change func(a *Alike)) {
		next := map[string]Alike{}
		for _, a := range rows {
			a.Names = slices.Clone(a.Names)
			change(&a)
			next[a.key()] = a
		}
		rows = next
	}
	for range mostDeep {
		if len(rows) <= mostBranches {
			break
		}
		var called []map[string]bool // by level
		for _, a := range rows {
			for i, n := range a.Names {
				if i == len(called) {
					called = append(called, map[string]bool{})
				}
				called[i][n] = true
			}
		}
		most := 0
		for i := range called {
			if len(called[i]) > len(called[most]) {
				most = i
			}
		}
		again(func(a *Alike) {
			if most < len(a.Names) {
				a.Names[most] = ""
			}
		})
	}
	for level := 32; len(rows) > mostBranches; level-- {
		again(func(a *Alike) {
			if len(a.Names) > level {
				a.Names, a.All = a.Names[:level], true
			}
			for a.All && len(a.Names) > 0 && a.Names[len(a.Names)-1] == "" {
				a.Names = a.Names[:len(a.Names)-1]
			}
		})
	}
	all := make([]Alike, 0, len(rows))
	for _, a := range rows {
		all = append(all, a)
	}
	slices.SortFunc(all, func(a, b Alike) int { return strings.Compare(a.String(), b.String()) })
	return all
}

// around is the folder that all of paths are in.
func around(paths []string) string {
	top := filepath.Dir(paths[0])
	for _, path := range paths {
		for top != "/" && !strings.HasPrefix(path, top+"/") {
			top = filepath.Dir(top)
		}
	}
	return top
}

// grouped puts those of places next to each other of which one rule can say what may be done there: as deep as each
// other, for what is further down counts more; and what is said of a file goes last, for nothing is in it.
func grouped(places []Place) (groups [][]Place) {
	level := func(at Place) int {
		if at.file && !at.Kept {
			return math.MaxInt
		}
		return len(at.place.Steps)
	}
	let := func(at Place) (n int) { // what shuts goes last
		for i, ok := range []bool{at.Kept, at.Write, at.Read, !at.double} {
			if !ok {
				n |= 1 << i
			}
		}
		return n
	}
	compare := func(a, b Place) int { return cmp.Or(cmp.Compare(level(a), level(b)), cmp.Compare(let(a), let(b))) }
	for _, at := range slices.SortedStableFunc(slices.Values(places), compare) {
		if n := len(groups); n > 0 && compare(groups[n-1][0], at) == 0 {
			groups[n-1] = append(groups[n-1], at)
		} else {
			groups = append(groups, []Place{at})
		}
	}
	return groups
}

// in is what a rule is about that is about all of paths. One by one, each is given by itself, as what filter takes
// (subpath, literal). Else they are in regular expressions, as many as fit into one. way: the folders on the way to them,
// from the one that all are in, are meant too; end is what comes after each.
func (s *seatbelt) in(paths []string, filter string, way bool, end string) (given []string) {
	if !s.together || len(paths) < 3 {
		for _, path := range paths {
			given = append(given, "("+filter+" "+s.param(path)+")")
		}
		return given
	}
	top := around(paths)
	all := make([]Alike, len(paths))
	for i, path := range paths {
		all[i] = Alike{In: top, Names: below(top, path)}
	}
	texts, long := pack(top, all, way, end)
	for _, a := range long {
		given = append(given, "("+filter+" "+s.param(a.String())+")")
	}
	if len(texts) > 0 {
		given = append(given, "(require-all (subpath "+s.param(top)+") "+s.regexes(texts)+")")
	}
	return given
}

func size(paths []string) (n int) {
	if len(paths) > 0 {
		n = -len(paths) * len(around(paths))
	}
	for _, path := range paths {
		n += len(path)
	}
	return n
}

// below is what path is called from the folder top on.
func below(top, path string) []string {
	if path == top {
		return nil
	}
	return strings.Split(path[len(strings.TrimSuffix(top, "/"))+1:], "/")
}

// pack are regular expressions for all, which are in the folder top, and those that no expression is long enough for.
func pack(top string, all []Alike, way bool, end string) (texts []string, long []Alike) {
	start, text := "^"+above(top), ""
	var some []Alike
	with := func(some []Alike) string {
		t := &tree{}
		for _, a := range some {
			t.add(a.Names, way, a.All)
		}
		return start + t.text() + end
	}
	for _, a := range slices.SortedFunc(slices.Values(all), func(a, b Alike) int { return slices.Compare(a.Names, b.Names) }) {
		if t := with([]Alike{a}); !utf8.ValidString(t) || len(t) > longest {
			long = append(long, a)
			continue
		}
		if t := with(append(slices.Clip(some), a)); len(some) < mostBranches && len(t) <= longest {
			some, text = append(some, a), t
			continue
		}
		texts, some, text = append(texts, text), []Alike{a}, with([]Alike{a})
	}
	if len(some) > 0 {
		texts = append(texts, text)
	}
	return texts, long
}

// tree is what several are called, so that an expression says each name once, and has no two ways to go on that begin
// the same: packages(/(a|b)(/config)?)?.
type tree struct {
	name string // "": any
	ends bool   // it is one of them itself
	all  bool   // with all there is in there
	in   []*tree
}

func (t *tree) add(names []string, way, all bool) {
	if len(names) == 0 {
		t.ends, t.all = true, t.all || all
		return
	}
	i := slices.IndexFunc(t.in, func(c *tree) bool { return c.name == names[0] })
	if i < 0 {
		i, t.in = len(t.in), append(t.in, &tree{name: names[0], ends: way})
	}
	t.in[i].add(names[1:], way, all)
}

// text fits what is below t.
func (t *tree) text() string {
	if t.all {
		return "(/.*)?"
	}
	var ways []string
	for _, c := range t.in {
		name := literally(c.name)
		if c.name == "" {
			name = "[^/]*"
		}
		ways = append(ways, name+c.text())
	}
	text := ""
	switch len(ways) {
	case 0:
		return ""
	case 1:
		text = "/" + ways[0]
	default:
		text = "/(" + strings.Join(ways, "|") + ")"
	}
	if t.ends {
		return "(" + text + ")?"
	}
	return text
}

// regexes is a filter that fits what one of texts does.
func (s *seatbelt) regexes(texts []string) string {
	all := make([]string, len(texts))
	for i, text := range texts {
		all[i] = "(regex " + quote(text) + ")"
	}
	return oneOf(all)
}

// oneOf is a filter that fits what one of filters fits.
func oneOf(filters []string) string {
	if len(filters) == 1 {
		return filters[0]
	}
	return "(require-any " + strings.Join(filters, " ") + ")"
}
