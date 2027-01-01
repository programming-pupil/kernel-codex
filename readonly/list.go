package readonly

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// List is which commands only look. Make one with Parse, or take Known. The zero List
// has none on it, and every command is asked about.
type List struct {
	programs map[string]*program // by name, or by name and what has to come first
	names    []string            // of programs, in the order of their first lines
}

// program is one line of the list.
type program struct {
	options   map[string]value // by name, with the - or --
	number    bool             // -5
	any       bool             // *: nothing is an option
	first     bool             // +: nothing is, from the first operand on
	operands  []kind
	more      bool            // the last of them any number of times
	unless    map[string]bool // options with which the first of them is left out
	wholeWord bool            // -name: -ab is not -a -b
}

// value is what an option takes.
type value struct {
	kind     kind // "": nothing
	optional bool // behind a = or not at all
}

// kind is what a word is to a program.
type kind string

const (
	aText   kind = "text"
	aNumber kind = "N"
	aGlob   kind = "glob"
	aLines  kind = "lines"
	aFormat kind = "format"
	aDate   kind = "date"
	aName   kind = "name"
	aFile   kind = "file"
	aTree   kind = "tree"
	aRev    kind = "rev"    // what git takes for a commit, or for a file
	aPretty kind = "pretty" // what git prints of a commit, or sorts by
)

var kinds = []kind{aText, aNumber, aGlob, aLines, aFormat, aDate, aName, aFile, aTree, aRev, aPretty}

// Known is Default, parsed.
var Known = func() *List {
	l, err := Parse(Default)
	if err != nil {
		panic(err) // a test parses it too
	}
	return l
}()

// Parse reads a list as Default is written. A program that has two lines has what
// the last one says: a program that embeds kcodex puts its own below Default.
func Parse(table string) (*List, error) {
	l := &List{programs: map[string]*program{}}
	var rows [][]string
	for line := range strings.Lines(table) {
		if line = strings.TrimSpace(line); line == "" || line[0] == '#' {
			continue
		}
		cells := strings.Split(line, "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if last := len(rows) - 1; cells[0] == "" && last >= 0 { // goes on with the options of the line above
			rows[last][1] += " " + cells[1]
			rows[last] = append(rows[last], cells[2:]...)
			continue
		}
		rows = append(rows, cells)
	}
	var errs []error
	for _, cells := range rows {
		p, err := parseProgram(cells)
		if err != nil {
			errs = append(errs, fmt.Errorf("%q: %w", cells[0], err))
			continue
		}
		name := strings.Join(strings.Fields(cells[0]), " ")
		if l.programs[name] == nil {
			l.names = append(l.names, name)
		}
		l.programs[name] = p
	}
	return l, errors.Join(errs...)
}

func parseProgram(cells []string) (*program, error) {
	if len(cells) < 3 || len(cells) > 4 {
		return nil, errors.New("want: program | options | what follows | the options without the first of that")
	}
	if cells[0] == "" || strings.Contains(cells[0], "/") {
		return nil, errors.New("want the name of a program")
	}
	p := &program{options: map[string]value{}, unless: map[string]bool{}}
	for _, o := range strings.Fields(cells[1]) {
		switch o {
		case "*":
			p.any = true
			continue
		case "+":
			p.first = true
			continue
		case "-#":
			p.number = true
			continue
		}
		name, k, takes := strings.Cut(o, "=")
		v := value{kind: kind(k)}
		if n, ok := strings.CutSuffix(name, "["); ok && strings.HasSuffix(k, "]") {
			name, v = n, value{kind(cmp.Or(strings.TrimSuffix(k, "]"), string(aText))), true}
		}
		switch {
		case len(name) < 2 || name[0] != '-':
			return nil, fmt.Errorf("%q is no option", o)
		case takes && !slices.Contains(kinds, v.kind):
			return nil, fmt.Errorf("%q: a value is none of what there is", o)
		}
		p.wholeWord = p.wholeWord || len(name) > 2 && name[1] != '-'
		p.options[name] = v
	}
	for _, w := range strings.Fields(cells[2]) {
		w, more := strings.CutSuffix(w, "…")
		if p.more || !slices.Contains(kinds, kind(w)) {
			return nil, fmt.Errorf("%q: cannot follow", w)
		}
		p.operands, p.more = append(p.operands, kind(w)), more
	}
	if len(cells) == 4 {
		for _, o := range strings.Fields(cells[3]) {
			if _, ok := p.options[o]; !ok {
				return nil, fmt.Errorf("%q is none of its options", o)
			}
			p.unless[o] = true
		}
	}
	return p, nil
}

// Names are the programs on it, as somebody has to write them to have them run: for the
// model, which cannot tell otherwise what it will be asked about. nil has none.
func (l *List) Names() []string {
	if l == nil {
		return nil
	}
	var names []string
	for _, name := range l.names {
		if i := strings.LastIndexByte(name, ' '); i > 0 && l.programs[name[:i]] != nil {
			continue // rg has --files too
		}
		if p := l.programs[name]; len(p.operands) > 0 && p.operands[0] == aLines {
			name += " -n"
		}
		names = append(names, name)
	}
	return names
}

// find is the line for a command, and how many of its words are its name.
func (l *List) find(args []string) (*program, int) {
	if l == nil {
		return nil, 0
	}
	for n := min(len(args), mostWords); n > 1; n-- {
		if p := l.programs[strings.Join(args[:n], " ")]; p != nil {
			return p, n
		}
	}
	return l.programs[args[0]], 1
}

// mostWords is how many words the name of a line may have: git stash list.
const mostWords = 3

// word is one word of a command, and what it is to the program.
type word struct {
	text string
	kind kind
	opt  string // the option whose value it is; "": none
	// behind: whoever wrote it meant an option, or its value. It stands behind an operand, and some programs of
	// macOS take it for one more.
	behind bool
}

// names says whether w is one of what the command is about: what rg searches, and ls lists, unless it names
// none. An option is not, wherever it stands: rg key -i searches the folder it runs in.
func (w word) names() bool { return w.opt == "" && !w.behind }

// option is one word of a command with options in it, and the word behind it that the last of
// them takes, if it does: -pU 5 is -p and -U.
type option struct{ words, names []string }

// apart takes args apart, of which read knew every word: the options, and the rest, with a --
// in front if there was one.
func (p *program) apart(args []string) (options []option, rest []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return options, append(rest, args[i:]...)
		}
		if len(a) < 2 || a[0] != '-' {
			rest = append(rest, a)
			continue
		}
		o, takes := option{words: []string{a}}, false
		if name, _, has := strings.Cut(a, "="); a[1] == '-' {
			v := p.options[name]
			o.names = []string{name}
			takes = !has && v.kind != "" && !v.optional
		} else if !p.number || !isNumber(a[1:]) {
			for j := 1; j < len(a); j++ {
				name := "-" + a[j:j+1]
				o.names = append(o.names, name)
				if v := p.options[name]; v.kind != "" { // -n5, or -n 5
					takes = !v.optional && j == len(a)-1
					break
				}
			}
		}
		if takes && i+1 < len(args) {
			i++
			o.words = append(o.words, args[i])
		}
		options = append(options, o)
	}
	return options, rest
}

// read says what each word of args, the program's name not among them, is to p. why is
// what p does not know.
func (p *program) read(args []string) (words []word, why string) {
	var operands []string
	given := map[string]bool{}
	options := !p.any
	// On macOS most programs take all that stands behind the first operand for operands,
	// -c too: uniq in -c writes a file of that name there, and counts on Linux. Both have
	// to be right. last is what such a word is then, and behind how many there are.
	var last kind
	if len(p.operands) > 0 {
		last = p.operands[len(p.operands)-1]
	}
	behind := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !options || len(a) < 2 || a[0] != '-' {
			if behind == 0 && options {
				behind = len(args) - i
			}
			operands = append(operands, a)
			options = options && !p.first
			continue
		}
		if behind > 0 && last != "" {
			words = append(words, word{a, last, "", true})
		}
		if a == "--" {
			if p.wholeWord {
				return nil, "-- does not end its options" // find -- . -delete
			}
			options = false
			continue
		}
		if p.number && isNumber(a[1:]) {
			continue
		}
		// take gives the option called name its value: what stands behind it in the
		// same word, or the next word.
		take := func(name string, v value, with string, has bool) string {
			given[name] = true
			if v.kind == "" || v.optional && !has {
				return ""
			}
			if !has {
				if i++; i == len(args) {
					return name + " wants something behind it"
				}
				with = args[i]
				if behind > 0 && last != "" {
					words = append(words, word{with, last, "", true})
				}
			}
			words = append(words, word{with, v.kind, name, false})
			return ""
		}
		if long, with, has := strings.Cut(a, "="); p.wholeWord || a[1] == '-' {
			if p.wholeWord {
				long, has = a, false
			}
			v, ok := p.options[long]
			if !ok || has && v.kind == "" {
				return nil, long + " is not known"
			}
			if why := take(long, v, with, has); why != "" {
				return nil, why
			}
			continue
		}
		for j := 1; j < len(a); j++ { // -abc, -n5
			_, n := utf8.DecodeRuneInString(a[j:])
			name, rest := "-"+a[j:j+n], a[j+n:]
			v, ok := p.options[name]
			if !ok {
				return nil, name + " is not known"
			}
			if v.kind != "" && !v.optional && strings.HasPrefix(rest, "=") {
				return nil, name + "= is read in two ways" // rg takes the = off, others do not
			}
			if why := take(name, v, rest, rest != ""); why != "" {
				return nil, why
			}
			if v.kind != "" {
				break
			}
		}
	}
	follow := p.operands
	for o := range p.unless {
		if given[o] && len(follow) > 0 {
			follow = follow[1:]
			break
		}
	}
	if !p.more && !p.first && behind > len(follow) && behind > len(operands) {
		return nil, "an option behind a file is another file on macOS"
	}
	for i, o := range operands {
		var k kind
		switch {
		case i < len(follow):
			k = follow[i]
		case p.more && len(follow) > 0:
			k = follow[len(follow)-1]
		case len(follow) == 0:
			return nil, "nothing is known to follow it"
		default:
			return nil, fmt.Sprintf("no more than %d may follow it", len(follow)) // uniq: the second is written
		}
		words = append(words, word{o, k, "", false})
	}
	return words, ""
}

func isNumber(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
