package shellsplit

import (
	"bytes"
	"cmp"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Hunt is the other way to read a command line (Lesson 115): Split stops at what it is not
// sure of, Hunt goes on. It is for whoever looks for a command that must not run, where to
// miss one is the mistake. So it looks where a command may hide: behind a $, in a loop, in
// $(…), in what is between quotes for sh -c, behind sudo, env and xargs, and in the lines
// that are fed to a shell. And where it cannot tell what will run, it says that: Found.Any.
//
// What it finds may be there. That is no proof of anything: never let a line run because of
// what Hunt says, or because it says nothing. Nor does it see what a program does once it
// runs: make, python3 -c and a script from a file run what they want.
func Hunt(line string) []Found {
	h := &hunt{}
	h.lines(line, 0)
	if h.fed && !h.lost { // (sh) <<< 'git push': there is something for it to read
		h.all = append(h.all, h.hungry...)
	}
	return h.all
}

// Found is a command that may run.
type Found struct {
	Words []Word
	Text  string // as it is written; … stands in it for what the shell outside has filled in
	// Behind are the programs that start it, outermost first: sudo, xargs, sh.
	Behind []string
	// Any, if not "", is why it may be any command, or several: Words says nothing then.
	Any string
}

// Why there may be any command.
const (
	TooMuch = "the line is too long to be read, or there is too much in it"
	Open    = "a quote or a bracket in it is never closed, or a << has no end"
	Fed     = "it runs what it reads, and the line does not say what that is"
)

// shown is text for a Found: in sh -c "git $x", sh reads a git with a Gap behind it.
func shown(text string) string { return strings.ReplaceAll(text, Gap, "…") }

// Word is a word of it, without its quotes.
type Word struct {
	Text string // Gap stands in it for what the shell fills in
	Bare bool   // what it fills in may be any words, or none: a $x outside quotes
	sets bool   // in front of a command, it sets a variable
	own  bool   // there is no quote in it: it may be a word of the shell's own language
	file bool   // <(…): a file with what the commands in there print
}

// Gap is in a Word what is not known before the command runs.
const Gap = "\x00"

// Known says whether all of w is known.
func (w Word) Known() bool { return !strings.Contains(w.Text, Gap) }

// Name is the program's, without the directory it is in, and without the = with which zsh
// looks for it. With a Gap in it, it is not known.
func (w Word) Name() string { return strings.TrimPrefix(path.Base(w.Text), "=") }

// Could says whether w may turn out to be the word s.
func (w Word) Could(s string) bool {
	parts := strings.Split(w.Text, Gap)
	first, last := parts[0], parts[len(parts)-1]
	if len(parts) == 1 {
		return first == s
	}
	if len(s) < len(first)+len(last) || !strings.HasPrefix(s, first) || !strings.HasSuffix(s, last) {
		return false
	}
	s = s[len(first) : len(s)-len(last)]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(s, p)
		if i < 0 {
			return false
		}
		s = s[i+len(p):]
	}
	return true
}

// Lines longer than that, commands deeper in one another, more of them, and more characters
// to go through, for some are read many times over, are not read: what is left of the line may
// be any command then.
const longest, deepest, most, work = 64 << 10, 20, 2000, 1 << 20

type hunt struct {
	all    []Found
	behind []string
	spent  int
	lost   bool
	fed    bool    // there is a | or a < in the line: some of its programs read what it says
	hungry []Found // the shells that read, with nothing in front of them that says what
}

// any is a Found that may be anything.
func (h *hunt) any(text, why string) Found {
	return Found{Words: []Word{{Text: Gap, Bare: true}}, Text: shown(text), Behind: slices.Clone(h.behind), Any: why}
}

// lose gives up: there may be anything in what is left.
func (h *hunt) lose(text string) {
	if !h.lost {
		h.lost = true
		h.all = append(h.all, h.any(text, TooMuch))
	}
}

// spend says whether there is enough left to go through n more characters of text.
func (h *hunt) spend(n int, text string) bool {
	if h.spent += n; h.spent > work || len(h.all) > most || len(h.behind) > deepest {
		h.lose(text)
	}
	return !h.lost
}

// lines reads text, which a shell reads.
func (h *hunt) lines(text string, depth int) {
	if depth > deepest || len(text) > longest {
		h.lose(text)
	}
	if h.spend(len(text), text) {
		(&huntReader{hunt: h, s: text, depth: depth}).list(false)
	}
}

// huntReader goes through a line as a shell would.
type huntReader struct {
	*hunt
	s     string
	i     int
	depth int
	cases int     // open: case … esac
	sums  bool    // it is what stands in ((…))
	data  bool    // it is what stands in a=(…): words, and no commands
	docs  []*doc  // begun on this line: what is in them comes below it
	last  *simple // the command before, if it ends with a |
}

// doc is what a command reads that is behind a <<, in the lines below.
type doc struct {
	end   string
	tabs  bool // <<-: there may be tabs before the end
	shell bool // a shell reads it, as commands
	asIs  bool // <<'END': nothing is filled in
}

// simple is one command as it is read.
type simple struct {
	from  int // where it begins in s
	words []Word
	docs  []*doc
	here  []string // what is behind <<<
	file  bool     // < file

	before *simple // what is in front of it with a |

	looked int // how many of words asks has seen, and what it is then
	is     test
}

// test is how far a [[ … ]] has come.
type test int

const (
	soon   test = iota // its first word may come yet
	within             // it is one, with no ]] yet
	over               // it was one, or is another command
)

func (r *huntReader) at(what string) bool { return strings.HasPrefix(r.s[r.i:], what) }

// list reads commands up to a ), if inside is so, or to where the text ends.
func (r *huntReader) list(inside bool) {
	if r.depth > deepest {
		r.lose(r.s[r.i:])
		r.i = len(r.s)
		return
	}
	c := simple{from: r.i}
	for r.i < len(r.s) {
		if r.lost { // whoever called for this has read enough, too
			r.i = len(r.s)
			return
		}
		b := r.s[r.i]
		switch {
		case strings.IndexByte("()|&<>\n", b) >= 0 && c.asks() && !r.at("<(") && !r.at(">("): // [[ $x =~ ^(a|b)$ ]]
			r.i++
		case inside && b == ')' && r.cases+c.cases() <= 0: // and not the one of case $x in a) …
			r.ends(&c, "")
			r.i++
			return
		case b == '\n':
			r.ends(&c, "\n")
			r.i++
			r.bodies()
			c.from = r.i
		case r.at("<("), r.at(">("), r.at("=("): // its own commands, and a file's name
			c.words = append(c.words, Word{Text: Gap, file: true})
			r.fed = true
			r.i += 2
			r.inner(false)
		case r.at("((") && r.sum():
			r.ends(&c, "")
			c.from = r.i
		case strings.IndexByte(";&|()", b) >= 0 && !r.at("&>"):
			sep, data := string(b), b == '(' && setsAll.MatchString(r.s[c.from:r.i])
			if b == '(' && !data && !r.at("()") && slices.ContainsFunc(c.words, func(w Word) bool { return !w.front() }) { // zsh: git (push|a) is for files
				c.words = append(c.words, Word{Text: Gap, Bare: true})
			}
			r.ends(&c, sep)
			if r.i++; r.i < len(r.s) && r.s[r.i] == b && b != ')' && b != '(' { // && || ;;
				r.last = nil
				r.i++
			} else if sep == "|" {
				r.fed = true
				if r.at("&") { // |&
					r.i++
				}
			}
			if b == '(' {
				r.docs = append(r.docs, r.inner(data)...)
			}
			c.from = r.i
		case strings.IndexByte(" \t\r", b) >= 0:
			r.i++
		case r.at("\\\n"):
			r.i += 2
		case b == '#' && !r.sums:
			line, _, _ := strings.Cut(r.s[r.i:], "\n")
			r.i += len(line)
		case b == '<', b == '>', r.at("&>"):
			r.redirect(&c)
		default:
			from := r.i
			w := r.word()
			if r.i == from { // no character of a word
				r.i++
				continue
			}
			if r.i < len(r.s) && strings.IndexByte("<>", r.s[r.i]) >= 0 && strings.Trim(r.s[from:r.i], "0123456789") == "" {
				continue // the 2 of 2>
			}
			w.sets, w.own = setsPart.MatchString(r.s[from:r.i]), r.s[from:r.i] == w.Text
			c.words = append(c.words, w)
		}
	}
	if inside {
		r.open(c.from)
	}
	r.ends(&c, "")
	r.bodies()
}

// setsPart is for what sets a variable, or a part of one: a[1]=b.
var setsPart = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\[.*?\])?\+?=`)

// setsAll is for the a= of a=(b c).
var setsAll = regexp.MustCompile(`(^|\s)[A-Za-z_][A-Za-z0-9_]*\+?=$`)

// open is for what should have been closed before the text ended. Then the line is broken, or
// it was read another way than a shell reads it: what should not be in the quotes, is.
func (r *huntReader) open(from int) {
	if text := r.s[from:]; r.spend(len(text), text) {
		r.all = append(r.all, r.any(text, Open))
	}
}

// cases is how many case … esac c begins; less than 0: it ends one.
func (c *simple) cases() (n int) {
	begins := true // a command, here
	for _, w := range c.words {
		switch {
		case begins && w.own && w.Text == "case":
			n++
			begins = false
		case begins && w.own && w.Text == "esac":
			n--
		default:
			begins = begins && w.front() || w.brace()
		}
	}
	return n
}

// asks says whether c is a [[ with no ]] yet: no other command begins in there.
func (c *simple) asks() bool {
	for ; c.looked < len(c.words); c.looked++ { // each word once: it is asked at every bracket
		switch w := c.words[c.looked]; {
		case c.is == soon && w.front():
		case c.is == soon && w.own && w.Text == "[[":
			c.is = within
		case c.is == soon, w.own && w.Text == "]]":
			c.is = over
		}
	}
	return c.is == within
}

// inner reads commands between brackets, or only words. It returns what the lines below are for.
func (r *huntReader) inner(data bool) []*doc {
	in := &huntReader{hunt: r.hunt, s: r.s, i: r.i, depth: r.depth + 1, data: data}
	in.list(true)
	r.i = min(in.i, len(r.s))
	return in.docs
}

// sum goes past ((1 << 2)), if that is what begins here: << has nothing to do with the lines
// below there. The rest of it is read all the same: there may be a $(…) in it, and to some
// shells it is commands. But if not all that it opens is closed in it, it is no sum to any:
// ((a); (b)).
func (r *huntReader) sum() bool {
	open := 0
	for i := r.i + 2; i < len(r.s); i++ {
		switch c := r.s[i]; c {
		case '\\':
			i++
		case '\'', '"':
			text, _, _ := strings.Cut(r.s[i+1:], string(c))
			i += len(text) + 1
		case '(':
			open++
		case ')':
			if open--; open >= 0 {
				continue
			}
			text, sum := r.s[r.i+2:i], strings.HasPrefix(r.s[i:], "))")
			if r.spend(len(text), text) && sum {
				r.i = i + 2
				(&huntReader{hunt: r.hunt, s: text, depth: r.depth + 1, sums: true}).list(false)
			}
			return sum
		}
	}
	r.spend(len(r.s)-r.i, r.s[r.i:])
	return false
}

// ticks reads commands between ` and `. They have a \ before a ` of their own.
func (r *huntReader) ticks() {
	var b strings.Builder
	from := r.i
	for r.i++; r.i < len(r.s) && r.s[r.i] != '`'; r.i++ {
		if r.s[r.i] == '\\' && r.i+1 < len(r.s) {
			if r.i++; strings.IndexByte("$`\\", r.s[r.i]) < 0 {
				b.WriteByte('\\')
			}
		}
		b.WriteByte(r.s[r.i])
	}
	if r.i++; r.i > len(r.s) {
		r.i = len(r.s)
		r.open(from)
	}
	(&huntReader{hunt: r.hunt, s: b.String(), depth: r.depth + 1}).list(false)
}

// redirect goes past < > >> 2>&1 and the like, with what is behind it.
func (r *huntReader) redirect(c *simple) {
	from := r.i
	for r.i < len(r.s) && strings.IndexByte("<>&|", r.s[r.i]) >= 0 {
		r.i++
	}
	op, tabs := r.s[from:r.i], false
	if strings.HasPrefix(op, "<<") && !strings.HasPrefix(op, "<<<") && r.at("-") {
		r.i++
		tabs = true
	}
	for r.i < len(r.s) && strings.IndexByte(" \t", r.s[r.i]) >= 0 {
		r.i++
	}
	if r.at("<(") || r.at(">(") {
		r.i += 2
		r.inner(false)
		c.file, r.fed = c.file || op[0] == '<', true
		return
	}
	word := r.i
	w := r.word()
	switch {
	case strings.HasPrefix(op, "<<<"):
		c.here = append(c.here, w.Text)
	case strings.HasPrefix(op, "<<") && !r.sums:
		d := &doc{end: w.Text, tabs: tabs, asIs: strings.ContainsAny(r.s[word:r.i], `'"\`)}
		c.docs, r.docs = append(c.docs, d), append(r.docs, d)
	case op[0] == '<' && w.Text != "/dev/null":
		c.file = true
	default:
		return
	}
	r.fed = true
}

// bodies reads what is fed to the commands of the line above.
func (r *huntReader) bodies() {
	docs := r.docs
	r.docs = nil
	for _, d := range docs {
		from, to := r.i, -1
		for goesOn := false; r.i < len(r.s) && to < 0; {
			line, _, _ := strings.Cut(r.s[r.i:], "\n")
			at := r.i
			r.i = min(r.i+len(line)+1, len(r.s))
			if d.tabs {
				line = strings.TrimLeft(line, "\t")
			}
			if line == d.end && !goesOn {
				to = at
			}
			goesOn = !d.asIs && (len(line)-len(strings.TrimRight(line, `\`)))%2 == 1 // it is one line with the next
		}
		if to < 0 {
			to = len(r.s)
			r.open(from)
		}
		text := r.s[from:to]
		if !d.asIs { // this shell fills it in, before another reads it
			r.filled(text)
		}
		if d.shell {
			r.deeper("sh", text)
		}
	}
}

// filled reads the $(…) and `…` in text that is no command itself: a shell fills them in.
func (r *huntReader) filled(text string) {
	if !r.spend(len(text), text) {
		return
	}
	in := &huntReader{hunt: r.hunt, s: text, depth: r.depth + 1}
	for in.i < len(in.s) {
		if c := in.s[in.i]; c == '$' || c == '`' {
			in.gap(true)
			continue
		} else if c == '\\' {
			in.i++
		}
		in.i++
	}
}

// word reads one. What is in a $(…) is read as commands, and is a Gap in the word.
func (r *huntReader) word() (w Word) {
	var b bytes.Buffer
	brace, square := -1, -1 // where in b they were opened
	for r.i < len(r.s) {
		switch c := r.s[r.i]; {
		case strings.IndexByte(" \t\r\n;&|()<>", c) >= 0:
			w.Text = b.String()
			return w
		case c == '\\':
			if r.i++; r.i < len(r.s) {
				if r.s[r.i] != '\n' {
					b.WriteByte(r.s[r.i])
				}
				r.i++
			}
		case c == '\'':
			text, _, closed := strings.Cut(r.s[r.i+1:], "'")
			if !closed {
				r.open(r.i)
			}
			b.WriteString(text)
			r.i = min(r.i+len(text)+2, len(r.s))
		case c == '"', r.at(`$"`):
			if c == '$' {
				r.i++
			}
			w.Bare = r.double(&b) || w.Bare
		case r.at("$'"):
			from := r.i
			if r.i += 2; !r.escaped(&b) {
				r.open(from)
			}
		case c == '$' && r.plain():
			b.WriteByte(c)
			r.i++
		case c == '$', c == '`':
			r.gap(false)
			b.WriteString(Gap)
			w.Bare = true
		case c == 0: // a Gap already, of a word that is read again as a line
			b.WriteString(Gap)
			w.Bare = true
			r.i++
		// {a,b} is two words, [ab] one letter of a file's name; { and [ and [[ alone are
		// commands, and {} is for find and xargs.
		case c == '}' && brace >= 0 && b.Len() > brace+1:
			b.Truncate(brace)
			b.WriteString(Gap)
			w.Bare = true
			brace, square = -1, -1
			r.i++
		case c == ']' && square >= 0 && b.Len() > square+1:
			b.Truncate(square)
			b.WriteString(Gap)
			brace, square = -1, -1
			r.i++
		case c == '{' && brace < 0:
			brace = b.Len()
			b.WriteByte(c)
			r.i++
		case c == '[' && square < 0:
			square = b.Len()
			b.WriteByte(c)
			r.i++
		case c == '*', c == '?', c == '~' && b.Len() == 0: // files that are called so, one or more; a directory
			b.WriteString(Gap)
			r.i++
		default:
			b.WriteByte(c)
			r.i++
		}
	}
	w.Text = b.String()
	return w
}

// double reads "…", and says whether there may be more than one word in it: "$@".
func (r *huntReader) double(b *bytes.Buffer) (several bool) {
	start := r.i
	for r.i++; r.i < len(r.s); {
		switch c := r.s[r.i]; c {
		case '"':
			r.i++
			return several
		case '\\':
			if r.i++; r.i < len(r.s) {
				if strings.IndexByte("$`\"\\\n", r.s[r.i]) < 0 {
					b.WriteByte('\\')
				}
				if r.s[r.i] != '\n' {
					b.WriteByte(r.s[r.i])
				}
				r.i++
			}
		case '$', '`':
			from := r.i
			r.gap(true)
			b.WriteString(Gap)
			several = several || strings.Contains(r.s[from:r.i], "@")
		case 0:
			b.WriteString(Gap)
			several = true
			r.i++
		default:
			b.WriteByte(c)
			r.i++
		}
	}
	r.open(start)
	return several
}

// escaped reads the rest of $'…': \x67it is git there. It says whether there is a ' at the end.
func (r *huntReader) escaped(b *bytes.Buffer) (closed bool) {
	for r.i < len(r.s) && r.s[r.i] != '\'' {
		if r.s[r.i] != '\\' || r.i+1 == len(r.s) {
			b.WriteByte(r.s[r.i])
			r.i++
			continue
		}
		digits := func(from, most, base int) int {
			n := 0
			for n < most && r.i+from+n < len(r.s) {
				if _, err := strconv.ParseUint(r.s[r.i+from+n:r.i+from+n+1], base, 8); err != nil {
					break
				}
				n++
			}
			return n
		}
		from, n, base := 2, 0, 16
		switch c := r.s[r.i+1]; c {
		case 'x':
			n = digits(2, 2, 16)
		case 'u':
			n = digits(2, 4, 16)
		case 'U':
			n = digits(2, 8, 16)
		default:
			if from, base = 1, 8; c >= '0' && c <= '7' {
				n = digits(1, 3, 8)
			}
		}
		if n > 0 {
			v, _ := strconv.ParseUint(r.s[r.i+from:r.i+from+n], base, 32)
			if c := r.s[r.i+1]; c == 'u' || c == 'U' {
				b.Write(utf8.AppendRune(nil, rune(v)))
			} else {
				b.WriteByte(byte(v))
			}
			r.i += from + n
			continue
		}
		if i := strings.IndexByte("ntrabfve", r.s[r.i+1]); i >= 0 {
			b.WriteByte("\n\t\r\a\b\f\v\x1b"[i])
		} else {
			b.WriteByte(r.s[r.i+1])
		}
		r.i += 2
	}
	closed = r.i < len(r.s)
	r.i = min(r.i+1, len(r.s))
	return closed
}

// plain says whether the $ here is no more than that: the last of ^a$.
func (r *huntReader) plain() bool {
	return r.i+1 == len(r.s) || strings.IndexByte(" \t\n;&|)]}/.,:%\\", r.s[r.i+1]) >= 0
}

// gap goes past what the shell fills in, from its $ or ` on, and reads the commands in it.
// quoted: it is between " and ", where a ' is a letter as any other.
func (r *huntReader) gap(quoted bool) {
	switch {
	case r.at("`"):
		r.ticks()
	case r.at("$("):
		if r.i++; !r.at("((") || !r.sum() {
			r.i++
			r.inner(false)
		}
	case r.at("${"): // ${x:-'}'} has a } in it
		var none bytes.Buffer
		from := r.i
		for r.i += 2; r.i < len(r.s) && r.s[r.i] != '}'; {
			switch c := r.s[r.i]; {
			case c == '\\':
				r.i += 2
			case c == '\'' && !quoted:
				text, _, _ := strings.Cut(r.s[r.i+1:], "'")
				r.i += len(text) + 2
			case c == '"':
				r.double(&none)
			case c == '$', c == '`':
				r.gap(quoted)
			default:
				r.i++
			}
		}
		if r.i++; r.i > len(r.s) {
			r.i = len(r.s)
			r.open(from)
		}
	default: // $x: the name goes, for it is no part of what the word turns out to be
		letter := func(i int) bool { return i < len(r.s) && (r.s[i] == '_' || r.s[i]|0x20 >= 'a' && r.s[i]|0x20 <= 'z') }
		if r.i++; r.i < len(r.s) && strings.IndexByte("=~^", r.s[r.i]) >= 0 && letter(r.i+1) { // zsh: $=x
			r.i++
		}
		from := r.i
		for letter(r.i) || r.i < len(r.s) && r.s[r.i] >= '0' && r.s[r.i] <= '9' {
			r.i++
		}
		if r.i == from && r.i < len(r.s) && strings.IndexByte("@*#?!$", r.s[r.i]) >= 0 {
			r.i++
		}
		for r.at(":") && letter(r.i+1) { // zsh: $x:t is the last part of a path
			r.i += 2
		}
	}
}

// ends takes in a command, with sep behind it.
func (r *huntReader) ends(c *simple, sep string) {
	done := *c
	*c = simple{}
	r.cases = max(0, r.cases+done.cases())
	if sep == "\n" && len(done.words) == 0 {
		return // behind a | the command may be on the next line
	}
	done.before, r.last = r.last, nil
	if len(done.words) == 0 || r.data {
		return
	}
	text, ws := strings.TrimSpace(r.s[done.from:r.i]), done.words
	r.command(ws, text, &done)
	// To zsh there may be more in it: if [[ -d a ]] { git push } else { … }. To bash those are
	// words as any other. For each word: where the program's name is, if a command begins
	// there, and where the next } is.
	name, end := make([]int, len(ws)+1), make([]int, len(ws)+1)
	name[len(ws)], end[len(ws)] = len(ws), len(ws)
	for i, w := range slices.Backward(ws) {
		name[i], end[i] = i, end[i+1]
		if w.front() {
			name[i] = name[i+1]
		}
		if w.own && w.Text == "}" {
			end[i] = i
		}
	}
	read := map[[2]int]bool{{name[0], len(ws)}: true}
	for from, w := range ws {
		if w.brace() {
			from++
		} else if from > 0 {
			continue
		}
		if at := [2]int{name[from], end[from]}; at[0] < at[1] && !read[at] {
			read[at] = true
			one := done
			r.command(ws[from:at[1]], text, &one)
		}
	}
	if sep == "|" {
		r.last = &done
	}
}

// deeper reads text as commands that by starts.
func (r *huntReader) deeper(by, text string) {
	was := r.behind
	r.behind = append(slices.Clone(was), by)
	r.lines(text, r.depth+1)
	r.behind = was
}

// front says whether w stands in front of a command: if, !, a=1.
func (w Word) front() bool { return w.sets || w.own && slices.Contains(inFront, w.Text) }

// brace says whether w is one behind which zsh begins another command.
func (w Word) brace() bool { return w.own && (w.Text == "{" || w.Text == "}" || w.Text == "]]") }

// inFront are the shell's own words that stand in front of a command.
var inFront = []string{"!", "{", "}", "if", "then", "elif", "else", "fi", "while", "until", "do", "done", "esac", "time", "coproc", "nocorrect", "noglob"}

// command notes the command ws, and what it starts in its turn. c is where it was read.
func (r *huntReader) command(ws []Word, text string, c *simple) {
	if r.lost {
		return
	}
	for len(ws) > 0 && ws[0].front() {
		timed := ws[0].Text == "time"
		r.fed = r.fed || ws[0].Text == "coproc"
		ws = ws[1:]
		for timed && len(ws) > 0 && (ws[0].Text == "-p" || ws[0].Text == "--") {
			ws = ws[1:]
		}
	}
	if len(ws) > 1 && ws[0].Text == "-" { // zsh runs what is behind it
		defer r.command(ws[1:], text, c)
	}
	if len(ws) == 0 {
		return
	}
	if strings.Contains(ws[0].Name(), Gap) { // "$x" may be sudo, or a shell: then the command is in what is behind it
		ws = slices.Clone(ws)
		ws[0].Bare = true
	}
	c.words = ws
	if ws[0].own {
		switch ws[0].Text {
		case "for", "foreach", "select", "case", "function": // for x in a b
			return
		case "repeat": // repeat 3 …
			if len(ws) > 2 && r.spend(len(ws), text) {
				r.command(ws[2:], text, c)
			}
			return
		}
	}
	if !r.spend(len(text)+len(ws), text) {
		return
	}
	r.all = append(r.all, Found{Words: ws, Text: shown(text), Behind: slices.Clone(r.behind)})
	name := ws[0].program()
	switch {
	case IsShell(name):
		r.shell(ws, text, c)
		return
	case name == ".", name == "source":
		if len(ws) > 1 && ws[1].input() {
			r.reads(name, ws[1], text, c)
		}
		return
	case name == "eval":
		r.deeper(name, joined(ws[1:]))
		return
	case name == "trap" && len(ws) > 2: // trap 'git push' EXIT
		for _, w := range ws[1:] {
			r.deeper(name, w.Text)
		}
		return
	case name == "alias": // alias p='git push'
		for _, w := range ws[1:] {
			if _, put, ok := strings.Cut(w.Text, "="); ok {
				r.deeper(name, put)
			}
		}
		return
	case name == "su", name == "runuser": // su -c "…" me, me -c "…"
		told := false
		for i, w := range ws[1:] {
			put, ok := strings.CutPrefix(w.Text, "--command=")
			if !ok && i+2 < len(ws) && (w.Text == "--command" || w.letters() != "" && strings.HasSuffix(w.Text, "c")) {
				put, ok = ws[i+2].Text, true
			}
			if ok {
				r.deeper(name, put)
				told = true
			}
		}
		if !told {
			r.reads(name, Word{}, text, c)
		}
		return
	case name == "command" && len(ws) > 1 && (ws[1].Text == "-v" || ws[1].Text == "-V"): // it asks where that is
		return
	case name == "find", name == "gfind", name == "fd", name == "fdfind":
		for i, w := range ws {
			if r.lost {
				return
			}
			if i > 0 && slices.Contains([]string{"-exec", "-execdir", "-ok", "-okdir", "-x", "-X", "--exec", "--exec-batch"}, w.Text) {
				rest, in := ws[i+1:], *c
				for j, w := range rest { // up to \; or {} +
					if w.Text == ";" || w.Text == "+" && j > 0 && rest[j-1].Text == "{}" {
						rest = rest[:j]
						break
					}
				}
				r.start(name, filling(rest, "{}", false), text, &in)
			}
		}
		return
	}
	takes, ok := starters[name]
	if !ok {
		return
	}
	said, rest := options(takes, ws[1:])
	if slices.Contains(fileFirst, name) && len(rest) > 0 {
		var more []option
		more, rest = options(takes, rest[1:])
		said = append(said, more...)
	}
	switch name {
	case "watch": // a shell reads it
		r.deeper(name, joined(rest))
		return
	case "env": // env -S "git push"
		put := ""
		for _, o := range said {
			if o.name == "-S" || o.name == "--split-string" {
				put += o.value + " "
			}
		}
		if put != "" {
			r.deeper(name, put+joined(rest))
			return
		}
	case "flock", "script":
		for _, o := range said {
			if o.name == "-c" || o.name == "--command" {
				r.deeper(name, o.value)
				return
			}
		}
	case "xargs": // it adds words to the command, from what it reads
		for _, o := range said {
			if !r.spend(len(rest), text) {
				return
			}
			switch o.name {
			case "-I", "--replace", "-i":
				rest = filling(rest, cmp.Or(o.value, "{}"), false)
			case "-J":
				rest = filling(rest, o.value, true)
			}
		}
		if len(rest) > 0 {
			rest = append(slices.Clone(rest), Word{Text: Gap, Bare: true})
		}
		c = &simple{}
	}
	// With no command to start, some start a shell.
	if len(rest) == 0 && (name == "script" || name == "chroot" || name == "sudo" && slices.ContainsFunc(said, func(o option) bool { return slices.Contains([]string{"-s", "-i", "--shell", "--login"}, o.name) })) {
		r.reads(name, Word{}, text, c)
	}
	r.start(name, rest, text, c)
}

// program is w's Name as the file system of a Mac has it: there, SH is sh.
func (w Word) program() string { return strings.ToLower(w.Name()) }

// filling is ws with a Gap where mark is, for which the program puts something else; several
// words, if several is so.
func filling(ws []Word, mark string, several bool) []Word {
	ws = slices.Clone(ws)
	for i, w := range ws {
		if strings.Contains(w.Text, mark) {
			ws[i].Text, ws[i].Bare = strings.ReplaceAll(w.Text, mark, Gap), w.Bare || several
		}
	}
	return ws
}

// start notes ws, which by starts. c is by's: what that reads, the command does.
func (r *huntReader) start(by string, ws []Word, text string, c *simple) {
	if len(ws) == 0 || !r.spend(len(ws), text) {
		return
	}
	was := r.behind
	r.behind = append(slices.Clone(was), by)
	r.command(ws, text, c)
	r.behind = was
}

var shells = []string{"sh", "bash", "zsh", "dash", "ash", "ksh", "mksh", "rbash", "csh", "tcsh", "fish"}

// IsShell says whether name is that of a shell: what it reads are commands.
func IsShell(name string) bool { return slices.Contains(shells, strings.ToLower(name)) }

// shell is about a shell that the line starts: it runs what it is told to behind -c, or what
// is in a file, or what it reads.
func (r *huntReader) shell(ws []Word, text string, c *simple) {
	name, told, reads, unsure := ws[0].program(), false, false, false
	i := 1
	for ; i < len(ws); i++ {
		w := ws[i].Text
		if w == "-" || w == "--" {
			i++
			break
		}
		if ws[i].Bare && w[0] == Gap[0] || !ws[i].Known() && ws[i].Could("-c") && i+1 < len(ws) { // $x may be all its options
			unsure = true
			continue
		}
		if len(w) < 2 || w[0] != '-' && w[0] != '+' {
			break
		}
		if strings.HasPrefix(w, "--") {
			if w == "--rcfile" || w == "--init-file" {
				i++
			}
			continue
		}
		told, reads = told || strings.Contains(w, "c"), reads || strings.Contains(w, "s")
		if o := strings.IndexAny(w, "oO"); o > 0 { // it takes a word: bash -euo pipefail -c …
			i++
			unsure = unsure || o < len(w)-1 // the o of -oc does to bash, that of -oerrexit has it already, to zsh
		}
	}
	switch {
	case unsure:
		for _, w := range ws[1:] {
			if w.letters() == "" {
				r.deeper(name, w.Text)
			}
		}
	case told:
		if i < len(ws) {
			r.deeper(name, ws[i].Text)
		}
		return
	case i < len(ws) && !reads: // a file
		if ws[i].input() {
			r.reads(name, ws[i], text, c)
		}
		return
	}
	r.reads(name, Word{}, text, c)
}

// input says whether the file w is what a program reads anyway, or what others in the line
// write.
func (w Word) input() bool {
	return w.file || w.Text == "/dev/stdin" || strings.HasPrefix(w.Text, "/dev/fd/") || strings.HasPrefix(w.Text, "/proc/self/fd/")
}

// reads is about a shell that runs what it reads, which is file, if it is told of one. What is
// behind a << or a <<< stands in the line, and what an echo puts in. What comes from anywhere
// else may be anything: curl … | sh.
func (r *huntReader) reads(name string, file Word, text string, c *simple) {
	known, unknown := false, file.file
	for in := c; in != nil && !unknown; {
		for _, d := range in.docs {
			d.shell, known = true, true
		}
		for _, line := range in.here {
			r.deeper(name, line)
			known = true
		}
		unknown = in.file
		if in = in.before; in == nil {
			break
		}
		switch ws := in.words; ws[0].program() {
		case "cat": // it comes through that as it is, if it is not told of a file
			unknown = unknown || slices.ContainsFunc(ws[1:], func(w Word) bool { return w.letters() == "" && w.Text != "-" })
			continue
		case "tee":
			continue
		case "echo":
			for len(ws) > 1 && echoes.MatchString(ws[1].Text) {
				ws = ws[1:]
			}
			line := joined(ws[1:])
			r.deeper(name, line)
			if strings.Contains(line, `\`) { // some echo \n as the end of a line, others as it is
				r.deeper(name, unescaped(line))
			}
			known = true
		case "printf":
			if len(ws) > 1 && ws[1].Text == "--" {
				ws = ws[1:]
			}
			if len(ws) > 1 {
				format, rest := verb.ReplaceAllString(ws[1].Text, Gap), " "+joined(ws[2:])
				r.deeper(name, unescaped(format)+rest)
				if strings.Contains(format, `\'`) { // to bash that is a '
					r.deeper(name, unescaped(strings.ReplaceAll(format, `\'`, "'"))+rest)
				}
			}
			known = true
		default:
			unknown = true
		}
		break
	}
	switch f := r.any(text, Fed); {
	case unknown:
		r.all = append(r.all, f)
	case !known:
		r.hungry = append(r.hungry, f)
	}
}

// echoes are the options of echo.
var echoes = regexp.MustCompile(`^-[neE]+$`)

// verb is what printf puts something else for.
var verb = regexp.MustCompile(`%[-+ #0-9.*]*[a-zA-Z]`)

// unescaped is text as it is in $'…'.
func unescaped(text string) string {
	var b bytes.Buffer
	for i, part := range strings.Split(text, "'") {
		if i > 0 {
			b.WriteByte('\'')
		}
		(&huntReader{s: part}).escaped(&b)
	}
	return b.String()
}

// joined is what ws are as one line.
func joined(ws []Word) string {
	all := make([]string, len(ws))
	for i, w := range ws {
		all[i] = w.Text
	}
	return strings.Join(all, " ")
}

// starters start the command that stands behind their own words. For each, the options that
// take the next word for themselves.
var starters = map[string][]string{
	"sudo":     {"-u", "-g", "-h", "-p", "-C", "-D", "-R", "-T", "-U", "-r", "-t", "--user", "--group", "--host", "--prompt", "--chdir", "--chroot", "--close-from", "--other-user", "--role", "--type", "--command-timeout"},
	"doas":     {"-u", "-C"},
	"env":      {"-u", "-C", "-P", "-S", "-a", "--unset", "--chdir", "--split-string", "--argv0"},
	"command":  nil,
	"builtin":  nil,
	"exec":     {"-a"},
	"nohup":    nil,
	"setsid":   nil,
	"nice":     {"-n", "--adjustment"},
	"ionice":   {"-c", "-n", "--class", "--classdata"},
	"time":     {"-f", "-o", "--format", "--output"},
	"gtime":    {"-f", "-o", "--format", "--output"},
	"timeout":  {"-k", "-s", "--kill-after", "--signal"},
	"gtimeout": {"-k", "-s", "--kill-after", "--signal"},
	"stdbuf":   {"-i", "-o", "-e", "--input", "--output", "--error"},
	"xargs":    {"-I", "-n", "-P", "-L", "-s", "-E", "-d", "-a", "-R", "-S", "-J", "--max-args", "--max-procs", "--max-lines", "--max-chars", "--delimiter", "--arg-file"},
	"flock":    {"-w", "-E", "-c", "--timeout", "--conflict-exit-code", "--command"},
	"busybox":  nil,
	"watch":    {"-n", "-q", "--interval", "--equexit"},
	"arch":     {"-arch"},
	"script":   {"-t", "-T", "-c", "-I", "-O", "-B", "-E", "-m", "-o", "--command"},
	"chroot":   nil,
	"strace":   {"-e", "-o", "-p", "-s", "-u", "-E", "-a", "-b", "-I", "-O", "-S", "-P", "-X"},
	"unbuffer": nil,

	"caffeinate": {"-t", "-w"},
}

// fileFirst are those that want a file in front of the command.
var fileFirst = []string{"flock", "script", "chroot"}

// option is one that a starter is given.
type option struct{ name, value string }

// options takes apart ws, the words behind a starter's name: the options, of which those in
// takes have the next word for themselves, and the command it starts. What sets a variable in
// front of that, and the seconds it waits, are neither.
func options(takes []string, ws []Word) (said []option, rest []Word) {
	for i := 0; i < len(ws); i++ {
		w := ws[i].Text
		next := func() (value string) {
			if i++; i < len(ws) {
				value = ws[i].Text
			}
			return value
		}
		switch {
		case w == "--":
			return said, ws[i+1:]
		case slices.Contains(takes, w):
			said = append(said, option{w, next()})
		case strings.HasPrefix(w, "--"):
			name, value, _ := strings.Cut(w, "=")
			said = append(said, option{name, value})
		case ws[i].letters() != "": // -tI {} is -t -I {}
			for j := 1; j < len(w); j++ {
				o := option{"-" + w[j:j+1], w[j+1:]}
				took := slices.Contains(takes, o.name)
				if took && o.value == "" {
					o.value = next()
				}
				if said = append(said, o); took {
					break
				}
			}
		case w == "-", setsVariable.MatchString(w), seconds.MatchString(w):
		default:
			return said, ws[i:]
		}
	}
	return said, nil
}

// letters are those of w, if each is an option of its own: rf of -rf.
func (w Word) letters() string {
	if len(w.Text) > 1 && w.Text[0] == '-' && w.Text[1] != '-' {
		return w.Text[1:]
	}
	return ""
}

// seconds are what timeout waits for, or how nice nice is.
var seconds = regexp.MustCompile(`^([0-9]+\.?[0-9]*|\.[0-9]+)[smhd]?$`)
