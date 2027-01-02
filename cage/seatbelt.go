package cage

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/access"
)

// macOS has had cages for programs since 2007, and calls them Seatbelt. /usr/bin/sandbox-exec takes rules, puts
// itself into a cage by them, and then becomes the program it is given, which stays in there with all it starts. Its
// manual says DEPRECATED, and names nothing that a command line program could use instead. Codex, Claude Code and
// Chrome go on using it.
//
// Of the language of the rules Apple has published nothing. What is said here was tried, on macOS 26.5:
//
//   - Of two rules about a path the later counts. But one without any path only says what is so if no other rule has a
//     word on it, wherever it stands: (allow file-read*) at the end opens nothing that was shut before.
//   - Of two kinds of access the narrower counts, wherever it stands: file-write-unlink before file-write*. So all that
//     is said of reading is said with the same words, and so is all that is said of writing.
//   - A path is the real one, no link in it. Big letters and small ones are the same, and é is, in one letter and in two.
//   - A regular expression may have ( | ) [ ] * + ? ^ $ . in it. With {3} in it, it fits nothing, and nobody says so.
//     It is no longer than 1,023 bytes.
//   - All of it may be too much, and then no command runs at all. So there is an end to what it is given (many.go).

// What is said of reading and of writing. What a file is called, how big it is and when it was changed, is not held
// back (file-read-metadata): where it was, git status put "config/secrets.yaml: Operation not permitted" before each
// answer, and Python said that there is no such file. ls says as much of a file that it may not read.
const (
	reading = "file-read-data file-read-xattr"
	writing = "file-write*"
)

// seatbelt are p's rules, and the paths in them: $0, $1 and so on, for a path may have any letter in it, and a rule is
// a text.
type seatbelt struct {
	rules  []string
	params []string
	at     map[string]int
	why    bool // with a line before each that says what it is for

	together bool // what is said of several places is said in one rule
}

// Rules are the rules for macOS, a line each, and the paths that they are about: (param "P0") is the first. why puts
// before each what it is for. An error: they are more than the system is to be given.
func (p *Plan) Rules(why bool) (rules string, paths []string, err error) {
	for _, together := range []bool{false, true} {
		text, s := p.rules(false, together)
		if err = s.fits(text); err == nil {
			if why {
				text, _ = p.rules(true, together)
			}
			return text, s.params, nil
		}
	}
	return "", nil, err
}

// fits says what there is too much of in rules. The expressions are counted where they are, for some are kcodex's own.
func (s *seatbelt) fits(rules string) error {
	letters := len(rules)
	for _, path := range s.params {
		letters += len(path)
	}
	for _, n := range []struct {
		is, most int
		what     string
	}{{letters, mostText, "letters"}, {strings.Count(rules, "(regex "), mostExpressions, "patterns"}, {len(s.params), mostParams, "paths"}} {
		if n.is > n.most {
			return fmt.Errorf("what the permissions say comes to %d %s in the rules of the sandbox, and kcodex gives the system no more than %d. Fewer lines do, or one for the folder that several are about", n.is, n.what, n.most)
		}
	}
	return nil
}

func (p *Plan) rules(why, together bool) (rules string, s *seatbelt) {
	s = &seatbelt{at: map[string]int{}, why: why, together: together}
	s.add("", "(version 1)")
	shut := p.Kind != Agreed
	if shut {
		s.add("what nobody says anything about is not let", "(deny default)")
		for _, b := range base {
			s.add(b.why, b.rule)
		}
	} else {
		s.add("what nobody says anything about is let: somebody agreed to this command", "(allow default)")
	}
	if len(p.Places) > 0 && (shut || p.Places[0].shut()) { // the top
		s.places(p.Places[:1], shut)
		s.system(p.Places[0], p.Programs)
	}
	if len(p.Places) > 1 {
		if rest := p.Places[1:]; together {
			for _, group := range grouped(rest) {
				s.places(group, false)
			}
		} else {
			for i := range rest {
				s.places(rest[i:i+1], false)
			}
		}
	}
	if p.Kind == Look {
		for _, b := range looking {
			s.add(b.why, b.rule)
		}
	}
	s.patterns(p.Patterns)
	for _, path := range p.Starts {
		s.add("what kcodex has the program read as it starts", "(allow "+reading+" (literal "+s.param(path)+"))")
	}
	s.stay(p)
	if shut {
		s.add(readOnly.why, readOnly.rule)
	}
	if p.Terminal {
		s.add(typing.why, typing.rule)
	}
	switch {
	case p.Network && shut:
		s.add("the network", "(allow network* system-socket)")
		s.add("who says which addresses there are, and whether a certificate is good", "(allow mach-lookup "+names("global-name", networkServices)+")")
	case !p.Network && !shut:
		s.add("no network", "(deny network*)")
	}
	return strings.Join(s.rules, "\n"), s
}

func (s *seatbelt) add(why, rule string) {
	if s.why && why != "" {
		s.rules = append(s.rules, "; "+oneLine(why))
	}
	s.rules = append(s.rules, rule)
}

// oneLine is text as it may stand behind a ;.
func oneLine(text string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == utf8.RuneError {
			return '?'
		}
		return r
	}, text)
}

func (s *seatbelt) param(path string) string {
	n, ok := s.at[path]
	if !ok {
		n = len(s.params)
		s.at[path], s.params = n, append(s.params, path)
	}
	return fmt.Sprintf(`(param "P%d")`, n)
}

// places says what may be done at each of all, which is the same. The top need not say what is not let, if nothing is.
func (s *seatbelt) places(all []Place, first bool) {
	at, paths, whys := all[0], make([]string, len(all)), make([]string, len(all))
	for i, a := range all {
		paths[i], whys[i] = a.Path, says(a)
	}
	is := s.in(paths, "subpath", false, "(/.*)?$")
	var let, not []string
	for _, a := range []struct {
		what string
		ok   bool
	}{{reading, at.Read}, {writing, at.Write}} {
		if a.ok {
			let = append(let, a.what)
		} else {
			not = append(not, a.what)
		}
	}
	why := several(whys)
	if at.double {
		let, why = nil, why+", but another is called the same but for small and big letters, and the system takes one for the other: so no more is let than around it"
	}
	if len(let) > 0 {
		s.add(why, "(allow "+strings.Join(let, " ")+" "+strings.Join(is, " ")+")")
		why = ""
	}
	if len(not) > 0 && !first {
		s.add(why, "(deny "+strings.Join(not, " ")+" "+strings.Join(is, " ")+")")
	}
	if at.Kept {
		// They are kept whether they are there or not, and wherever: what makes one puts there what other programs
		// will run.
		quoted := make([]string, len(access.Kept))
		for i, name := range access.Kept {
			quoted[i] = literally(name)
		}
		s.add("but not in one of these, at any depth, there or not", "(deny "+writing+" (require-all "+oneOf(is)+" "+s.regexes([]string{"^" + above(at.Path) + `(/.*)?/(` + strings.Join(quoted, "|") + ")(/.*)?$"})+"))")
	}
}

// says is the line that at is made of.
func says(at Place) string {
	l := at.By.Line
	switch {
	case at.By.Nothing && at.By.OK, l.At == "":
		if at.By.Nothing && !at.By.OK {
			return "no line is about this"
		}
		return at.Path
	case l.From != "":
		return fmt.Sprintf("%s (%s)", l, l.From)
	}
	return l.String()
}

// system lets a program get at what is not anybody's: the devices it writes to, and what it needs to start.
func (s *seatbelt) system(top Place, programs bool) {
	for _, b := range devices {
		s.add(b.why, b.rule)
	}
	if !top.Read {
		s.add("no program starts without: what the folders at the top of the disk are called", "(allow "+reading+` (literal "/"))`)
		if programs {
			s.add(access.Minimal, "(allow "+reading+" "+names("subpath", minimal)+")")
		}
	}
}

// several is why, for more than one.
func several(whys []string) string {
	if n := len(whys); n > 3 {
		return fmt.Sprintf("%s, and %d more", strings.Join(whys[:3], ", "), n-3)
	}
	return strings.Join(whys, ", ")
}

// patterns denies what fits one of all. Each is a regular expression, and what its Place is called is not in it: the
// rule is about what is in that folder, and as many folders down from the top as that is, there the pattern begins.
// So there is no letter in a path that could end the expression too early, and none that means something in it.
//
// Together, those that begin with **/ and have no other ** are in one, for they are about names at any depth, and there
// one look at each name does for all: **/(*.pem|*.key|.env*). But those with half a letter in them are not put together
// with those that are text: an é in one of these would fit nothing any more (letters).
func (s *seatbelt) patterns(all []access.Entry) {
	deny := func(why string, e access.Entry, text string) {
		s.add(why, "(deny "+reading+" "+writing+" (require-all (subpath "+s.param(e.Place.Path)+") "+s.regexes([]string{text})+"))")
	}
	type group struct {
		at             access.Entry
		whys, branches []string
		size, singles  int
	}
	type key struct {
		in   string
		text bool
	}
	groups := map[key]*group{}
	flush := func(g *group) {
		if len(g.branches) > 0 {
			deny(several(slices.Compact(g.whys)), g.at, "^"+above(g.at.Place.Path)+deep+"/("+strings.Join(g.branches, "|")+")(/.*)?$")
		}
		g.whys, g.branches, g.size, g.singles = nil, nil, len(above(g.at.Place.Path))+len(deep)+20, 0
	}
	var order []*group
	for _, e := range all {
		why := fmt.Sprintf("%s = %s", e.Where(), e.Mode)
		if e.From != "" {
			why += " (" + e.From + ")"
		}
		for _, way := range e.Glob.Ways() {
			text, exact := given(e, way)
			name, begins := strings.CutPrefix(text, deep+"/")
			if !s.together || !begins || strings.Contains(name, deep) {
				deny(why, e, "^"+above(e.Place.Path)+text+"(/.*)?$")
				if !s.together {
					why = ""
				}
				continue
			}
			k, n := key{e.Place.Path, utf8.ValidString(name)}, 0
			if exact {
				n = singles(way)
			}
			g := groups[k]
			if g == nil {
				g = &group{at: e}
				groups[k], order = g, append(order, g)
				flush(g)
			}
			if len(g.branches) == mostBranches || g.size+len(name)+1 > longest || g.singles+n > mostLetters {
				flush(g)
			}
			g.whys, g.branches, g.size, g.singles = append(g.whys, why), append(g.branches, name), g.size+len(name)+1, g.singles+n
		}
	}
	for _, g := range order {
		flush(g)
	}
}

// stay keeps what p says is to stay. It is the narrower access, so it counts before what any line lets be written.
func (s *seatbelt) stay(p *Plan) {
	why := "what is denied is denied where it is: nothing around it is to be called something else"
	deny := func(is string) {
		s.add(why, "(deny file-write-unlink "+is+")")
		why = ""
	}
	if len(p.Stay) > 0 {
		paths := p.Stay
		if s.together { // one that is around another is in what that one comes to, but for those that are around all
			ends := slices.DeleteFunc(slices.Clone(paths), func(path string) bool {
				return slices.ContainsFunc(paths, func(o string) bool { return strings.HasPrefix(o, path+"/") })
			})
			paths = ends
			for top := around(ends); depth(top) > 0; top = filepath.Dir(top) {
				deny("(literal " + s.param(top) + ")")
			}
		}
		deny(strings.Join(s.in(paths, "literal", true, "$"), " "))
	}
	if len(p.Alike) > 0 {
		in := p.Alike[0].In
		whys := make([]string, len(p.Alike))
		for i, a := range p.Alike {
			whys[i] = a.String()
		}
		texts, long := pack(in, p.Alike, true, "$")
		if long != nil {
			texts, _ = pack(in, []Alike{{In: in, All: true}}, true, "$")
		}
		why = "the same, where there are too many to name each: " + several(whys)
		deny("(require-all (vnode-type DIRECTORY) (subpath " + s.param(in) + ") " + s.regexes(texts) + ")")
	}
}

// above fits the way down to path, which is a real one, by how many names there are in it.
func above(path string) string { return strings.Repeat("/[^/]*", depth(path)) }

// deep is ** in a regular expression.
const deep = "(/[^/]+)*"

// given is the regular expression that fits what way does, below where e's pattern begins. exact: it fits no more than
// that, but for letters that are not in ASCII. It does not where there is more in way than the system is to be given, and
// it never fits less.
func given(e access.Entry, way []access.Name) (text string, exact bool) {
	room := longest - len(above(e.Place.Path)) - 20
	exact = tame(way)
	if exact {
		if text = expression(way); len(text) <= room {
			return text, true
		}
	}
	if text = expression(wider(way)); len(text) <= room {
		return text, false
	}
	return "", false // all there is in there
}

func expression(way []access.Name) (text string) {
	as := exactly
	if slices.ContainsFunc(way, func(n access.Name) bool {
		return strings.ContainsFunc(n.Text, func(r rune) bool { return r >= utf8.RuneSelf })
	}) {
		as = inText
	}
	for _, n := range way {
		if n.Deep {
			text += deep
		} else {
			text += "/" + as.name(n)
		}
	}
	return text
}

// letters is how one letter is written that is not said which. The system compares bytes, and a name is in pieces by
// then: é is an e and a mark. So one letter is a byte if it is in ASCII, or one with the highest bit set and those that
// go with it; and then any number of marks.
type letters struct{ ascii, not, beyond, marks string }

var (
	exactly = &letters{"[^/\200-\377]", "\200-\377", "[\300-\377][\200-\277]+",
		"(\314[\200-\277]|\315[\200-\277]|[\322-\337][\200-\277]|\340[\200-\277][\200-\277]|\341\205[\241-\277]|\341[\200-\203\206\207\210-\277][\200-\277]|\342\203[\200-\277]|\343\202[\231\232]|\352[\200-\277][\200-\277]|\357\270[\200-\277])*"}
	// Half a letter is no text. With any in it, the expression is taken as it is, and an é that it has too is not taken
	// apart: it fits nothing any more. So these are texts, and cannot tell one letter from two if they are not in ASCII.
	inText = &letters{"[\001-.0-\177]", "", "[^\001-\177]+", "[^\001-\177]*"}
)

// name is a regular expression for n.
func (l *letters) name(n access.Name) string {
	var b strings.Builder
	for i, p := range n.Pieces {
		switch {
		case p.Any && i > 0 && n.Pieces[i-1].Any: // ** in a name is *
		case p.Any:
			b.WriteString("[^/]*")
		case !p.One():
			b.WriteString(literally(p.Text))
		default:
			b.WriteString("(" + l.one(p) + ")" + l.marks)
		}
	}
	if plain := literally(n.Text); plain != b.String() { // a file may be called [id].tsx
		return "(" + b.String() + "|" + plain + ")"
	}
	return b.String()
}

// one is a regular expression for ? or [a-c], without the marks.
func (l *letters) one(p access.Piece) string {
	in, beyond, wide := "", []string{}, false
	for _, s := range p.Spans {
		from, to := s[0], s[1]
		for r := from; r <= min(to, utf8.RuneSelf-1); r++ {
			switch {
			case r == '/' || r == 0: // in no name
			case !strings.ContainsRune(`]^-\[`, r):
				in += string(r)
			case !p.Not: // it means something between [ and ]
				beyond = append(beyond, literally(string(r)))
			}
		}
		switch {
		case to < utf8.RuneSelf:
		case from == to:
			beyond = append(beyond, literally(string(from)))
		default:
			wide = true // from ä to ö: which those are takes a table
		}
	}
	switch {
	case p.Spans == nil:
		return l.ascii + "|" + l.beyond
	case p.Not && l == inText: // [^é] is as good as ? here
		return "[^/" + in + "]|" + l.beyond
	case p.Not:
		return "[^/" + in + l.not + "]|" + l.beyond
	}
	// With a mark on it, it may be one letter on the disk, and the door lets none of those through (access.Glob).
	all := []string{}
	if in != "" {
		all = append(all, "["+in+"]")
	}
	if wide {
		all = append(all, l.beyond)
	}
	return strings.Join(append(all, beyond...), "|")
}

// literally is a regular expression for text and nothing else.
func literally(text string) string {
	var b strings.Builder
	for _, r := range text {
		if strings.ContainsRune(`\.+*?()|[]{}^$`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// quote is text as a string in the rules.
func quote(text string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}

func names(filter string, all []string) string {
	quoted := make([]string, len(all))
	for i, name := range all {
		quoted[i] = "(" + filter + " " + quote(name) + ")"
	}
	return strings.Join(quoted, " ")
}
