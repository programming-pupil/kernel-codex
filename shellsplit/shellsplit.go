// Package shellsplit takes a command line apart into the programs it runs and
// what each of them gets, without running it (Lesson 111).
//
// It knows very little of the shell, on purpose. What it says will run is taken
// as proof that nothing else will, so a character it is not sure of ends the
// reading: Split says where, and why, and whoever asked goes by that. To know
// too little costs a question; to get it wrong runs a program nobody was asked
// about.
//
// What it knows means the same to sh, bash and zsh, whatever options the user's
// startup files set there: words, '…', "…" with nothing in it for the shell to
// do, && || ; | and the end of a line, and output that is thrown away. The
// tests have real shells run what it read, and compare.
//
// Codex has two of these (shell-command/src/bash.rs), on a parser for bash
// (tree-sitter). parse_shell_lc_plain_commands gives up as this one does.
// parse_shell_lc_literal_commands goes on and picks out what it can: it looks
// for commands that do harm, where to miss one is the mistake, and "must not be
// used to prove that a command is safe".
package shellsplit

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Op is what stands between two commands. The end of a line is Then.
type Op string

const (
	And  Op = "&&"
	Or   Op = "||"
	Then Op = ";"
	Pipe Op = "|"
)

// Command is one program, or one of the shell's own commands, and what it gets.
type Command struct {
	Args  []string // as it gets them: no quotes any more
	Text  string   // as they are written, with what is thrown away
	After Op       // what stands before it; "": it is the first
	// Pattern, if not "", says that there is a word in it like HEAD^, without quotes. All
	// shells leave that alone but zsh with the option extendedglob: there it is a pattern,
	// and stands for the files whose names begin with HEAD. Who lets such a command run has
	// to see to it that these may stand there too. Lesson 112.
	Pattern string
}

// Unread is where Split stopped.
type Unread struct {
	Text string // from the command it is in to the end of the line
	Why  string // what stopped it
}

// Line is a command line, taken apart.
type Line struct {
	Commands []Command // those before Rest
	Rest     *Unread   // nil: there is nothing that was not understood
}

// Split takes line apart.
func Split(line string) Line {
	s := scanner{line: line}
	var l Line
	for after := Op(""); ; {
		s.blanks(true)
		start := s.at
		if s.end() && (after == "" || after == Then) {
			if after == "" {
				l.Rest = &Unread{Why: "there is no command"}
			}
			return l
		}
		s.pattern = ""
		c := Command{After: after, Args: s.command()}
		c.Pattern = s.pattern
		if s.why != "" {
			l.Rest = &Unread{Text: line[start:], Why: s.why}
			return l
		}
		c.Text = strings.TrimRight(line[start:s.at], " \t")
		l.Commands = append(l.Commands, c)
		if after = s.op(); after == "" {
			return l
		}
	}
}

// scanner goes through line once. why is set by the first thing it does not
// understand, and nothing it returns counts from then on.
type scanner struct {
	line string
	at   int
	why  string
	// pattern is Command.Pattern; mark is what a ~ or ^ in the word in hand does, if it is no isRev.
	pattern, mark string
}

func (s *scanner) end() bool             { return s.at == len(s.line) }
func (s *scanner) next(what string) bool { return strings.HasPrefix(s.line[s.at:], what) }

func (s *scanner) skip(what string) bool {
	if !s.next(what) {
		return false
	}
	s.at += len(what)
	return true
}

func (s *scanner) fail(why string) {
	if s.why == "" {
		s.why = why
	}
}

// blanks goes past spaces and tabs, and the ends of lines too, if they mean
// nothing here.
func (s *scanner) blanks(lines bool) {
	for !s.end() && (s.line[s.at] == ' ' || s.line[s.at] == '\t' || lines && s.line[s.at] == '\n') {
		s.at++
	}
}

// op is what comes after a command; "": nothing, it was the last.
func (s *scanner) op() Op {
	for _, o := range []Op{And, Or, Then, Pipe} { // && before &, || before |: see done
		if s.skip(string(o)) {
			return o
		}
	}
	if s.skip("\n") {
		return Then
	}
	return ""
}

// done says whether a word is at its end here.
func (s *scanner) done() bool {
	return s.end() || strings.IndexByte(" \t\n;|&", s.line[s.at]) >= 0
}

// language are words that begin something other than a command, where a command
// would stand.
var language = map[string]bool{
	"if": true, "then": true, "elif": true, "else": true, "fi": true, "for": true, "foreach": true, "select": true, "while": true,
	"until": true, "repeat": true, "do": true, "done": true, "case": true, "esac": true, "function": true, "time": true, "coproc": true,
	"nocorrect": true, "noglob": true, "end": true,
}

// command reads the words of one command, up to what ends it.
func (s *scanner) command() (args []string) {
	for s.why == "" {
		s.blanks(false)
		switch {
		case s.end(), s.next("\n"), s.next(";"), s.next("|"), s.next("&&"):
			if len(args) == 0 {
				s.fail("a command is missing")
			}
			return args
		case s.next("&"):
			s.fail("& has it run on in the background")
			return nil
		}
		if s.thrownAway() {
			if len(args) == 0 { // zsh runs cat
				s.fail("there is no command before the >")
			}
			continue
		}
		start := s.at
		arg := s.word()
		raw := s.line[start:s.at]
		if len(args) == 0 && language[raw] {
			s.fail(raw + " is the shell's own language, not a command")
		}
		if s.mark != "" && !isRev.MatchString(raw) {
			s.fail(s.mark)
		}
		if strings.Contains(raw, "^") && s.mark != "" {
			s.pattern = whys['^']
		}
		if setsVariable.MatchString(raw) { // behind the command too, with set -k
			s.fail("name=… sets a variable")
		}
		args = append(args, arg)
	}
	return nil
}

// isRev is a word with a ~ or a ^ in it of which it is known what a shell makes of it. HEAD~1
// is no more than that to any. For HEAD^ see Pattern: what is before is a plain name, and
// behind it comes no /, for that would be a pattern for directories.
var isRev = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]*(~[A-Za-z0-9_./:~-]*|[~^][A-Za-z0-9_.:~^-]*)$`)

var setsVariable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)

// nowhere are the redirections that write nothing anywhere: to /dev/null, and of
// one output into the other. Any other file is one that is written.
var nowhere = []string{"2>/dev/null", "2> /dev/null", ">/dev/null", "> /dev/null", "1>/dev/null", "1> /dev/null",
	"2>&1", ">&2", "1>&2", "</dev/null", "< /dev/null"}

// thrownAway goes past one of nowhere, if it stands here. Only where a word would
// begin: in a2>/dev/null the 2 is of the word.
func (s *scanner) thrownAway() bool {
	at := s.at
	for _, r := range nowhere {
		if s.skip(r) {
			if s.done() {
				return true
			}
			s.at = at
		}
	}
	return false
}

// word reads one word, and returns what the command gets of it.
func (s *scanner) word() string {
	var b strings.Builder
	start := s.at
	s.mark = ""
	for s.why == "" && !s.done() {
		switch s.line[s.at] {
		case '\'':
			b.WriteString(s.single())
		case '"':
			b.WriteString(s.double())
		default:
			b.WriteString(s.bare(start))
		}
	}
	return b.String()
}

// whys are what the characters do, outside quotes, that are not for a word.
var whys = map[rune]string{
	'$': "$ puts something in that is not known before it runs", '`': "`…` runs a command in it",
	'\\': "\\ outside quotes", '*': "* stands for files", '?': "? stands for files", '[': "[ ] stand for files",
	']': "[ ] stand for files", '{': "{ } stand for several words", '}': "{ } stand for several words", '~': "~ is another directory",
	'(': "( ) are commands of their own", ')': "( ) are commands of their own", '#': "# begins a comment", '!': "! means something to the shell",
	'^': "^ means something to the shell", '>': "> writes to a file", '<': "< reads from a file",
	'\r': "there is a ‹cr› in it, which a terminal does not show",
}

// bare reads one character of a word that began at start, outside quotes.
func (s *scanner) bare(start int) string {
	r, n := utf8.DecodeRuneInString(s.line[s.at:])
	switch {
	case r == utf8.RuneError && n <= 1:
		s.fail("there is something in it that is no text")
		return ""
	case r == '=':
		// zsh puts the file of a program in for =name, and, if an option says
		// so, for what is behind the = or the : of a=name too. ""=name is the same
		// to it: quotes do not count for what a word begins with.
		if s.at == start || strings.IndexByte(`=:"'`, s.line[s.at-1]) >= 0 {
			s.fail("= at the beginning means something to zsh")
			return ""
		}
	case strings.ContainsRune("_-./,:@%+", r), unicode.IsLetter(r), unicode.IsDigit(r):
	case (r == '~' || r == '^') && s.at > start:
		s.mark = whys[r]
	case s.next("<<"):
		s.fail("<< hands it the lines below")
		return ""
	default:
		why, ok := whys[r]
		if !ok {
			why = "there is a character in it that means nothing to kcodex"
		}
		s.fail(why)
		return ""
	}
	s.at += n
	return s.line[s.at-n : s.at]
}

// single reads '…'. What is in there is as it is written. But if another '…'
// follows at once, zsh, with an option (rcquotes), takes the two marks in the
// middle for one that is meant.
func (s *scanner) single() string {
	s.at++
	text, _, ok := strings.Cut(s.line[s.at:], "'")
	if !ok {
		s.fail("a ' is never closed")
		return ""
	}
	s.at += len(text) + 1
	if s.next("'") {
		s.fail("two ' next to each other mean different things to different shells")
	}
	return s.quoted(text)
}

// double reads "…", if the shell puts nothing in there, and takes nothing out.
func (s *scanner) double() string {
	s.at++
	from := s.at
	for ; !s.end(); s.at++ {
		switch s.line[s.at] {
		case '"':
			s.at++
			return s.quoted(s.line[from : s.at-1])
		case '$', '`':
			s.fail(whys[rune(s.line[s.at])])
			return ""
		case '\\': // kept before any other character, and no mark of its own
			if s.at++; s.end() || strings.IndexByte("$`\"\\\n", s.line[s.at]) >= 0 {
				s.fail("\\ in \"…\" before a character that means something there")
				return ""
			}
		}
	}
	s.fail("a \" is never closed")
	return ""
}

// quoted is text, which stood in quotes, unless there is something in it that
// nobody would see, or that is no text.
func (s *scanner) quoted(text string) string {
	if !utf8.ValidString(text) {
		s.fail("there is something in it that is no text")
	}
	if i := strings.IndexFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }); i >= 0 {
		s.fail("there is a control character in it, which a terminal does not show")
	}
	return text
}
