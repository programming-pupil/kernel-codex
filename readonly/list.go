package readonly

import (
	"errors"
	"fmt"
	"slices"
	"strings"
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
)

var kinds = []kind{aText, aNumber, aGlob, aLines, aFormat, aDate, aName, aFile, aTree}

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
		if n, ok := strings.CutSuffix(name, "["); ok && k == "]" {
			name, v = n, value{aText, true}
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
		word, _, two := strings.Cut(name, " ")
		if two && l.programs[word] != nil {
			continue // rg has --files too
		}
		if p := l.programs[name]; len(p.operands) > 0 && p.operands[0] == aLines {
			name += " -n"
		}
		names = append(names, name)
	}
	return names
}
