package approval

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/programming-pupil/kernel-codex/gitrepo"
)

// File is a program that a command names, as it was when the user was asked.
type File struct {
	Path string    `json:"path"`
	Size int64     `json:"size"`
	Time time.Time `json:"time,omitzero"` // when it was changed last
	Sum  string    `json:"sha256"`        // of what is in it
	// Named: it stands in the command, and may do no more than that ("git add
	// deploy.sh"). If not, the command runs it.
	Named bool `json:"named,omitempty"`
}

// biggest is how much of a file is read for its sum; a bigger one goes by its
// size and its time.
const biggest = 8 << 20

// Programs are the files that command, run in dir, names as the programs to run:
// ./deploy.sh, or the fix.sh of "sh fix.sh". The words are agreed to, and the
// file runs: "sh fix.sh" agreed to for the session, and fix.sh written anew, is
// another command, though not a letter of it has changed.
//
// unclear: it runs a file, or may, and which one cannot be told from the words:
// "sh $F", "cat fix.sh | sh", "cd $D && ./up". There is no end to the ways to
// write that, so what is not understood is not guessed at: Request.Unclear, and
// nobody can say "from now on" to it.
//
// A program that runs others without a word of it in the command is neither: make
// reads the Makefile, npm its scripts, go test compiles whatever is there, fix.sh
// calls another script, run.py imports one. Nor is an interpreter that is not in the
// list below. Whoever agrees to those agrees to all that the model writes into them.
// Only a sandbox holds that in (Lesson 116). This is no judge of what a command does,
// either: what it says nothing of may well delete (Lesson 111).
func Programs(dir, command string) (fs []File, unclear bool) {
	if len(command) > longest {
		return nil, true
	}
	var f found
	f.read(command, dir, 0)
	return f.files, f.unclear
}

type found struct {
	files   []File
	unclear bool
	lists   int // read so far: what is in quotes may be read twice, and what is in that twice again
}

func (f *found) add(path string, runs bool) {
	if i := slices.IndexFunc(f.files, func(f File) bool { return f.Path == path }); i >= 0 {
		f.files[i].Named = f.files[i].Named && !runs
	} else if file, ok := read(path); ok {
		file.Named = !runs
		f.files = append(f.files, file)
	}
}

// A command longer than that, or with more commands in one another, or more of them
// that stand between parentheses or quotes, is not read.
const longest, deepest, most = 64 << 10, 40, 1000

func (f *found) read(command, dir string, depth int) {
	r := reader{found: f, s: command, dir: dir, depth: depth}
	r.list(0)
}

// reader goes through a command as a shell would, as far as that is needed to see
// where a command starts, and which words are its own.
type reader struct {
	*found
	s     string
	i     int
	dir   string // where the next command runs; "": that cannot be told
	depth int
	tick  bool       // in `…`
	after string     // what stands between this command and the one before: && || | & ; or ""
	moved bool       // the cd before ran only if what is in front of it went well
	block int        // in so many of if … fi, { … }
	docs  []*heredoc // begun on this line; what is in them comes below it
}

type word struct {
	s    string // without its quotes
	open bool   // the shell puts something in: $x, $(…), *, ~
}

type heredoc struct {
	end   string
	plain bool // nothing in it is filled in
	shell bool // it is the program of a shell, that runs in dir
	code  bool // it is the program of another interpreter
	dir   string
}

type command struct {
	words []word
	docs  []*heredoc
	in    *word // what stands behind a <
}

// list reads commands up to end, which is ) or `, or 0: to the end.
func (r *reader) list(end byte) {
	r.lists++
	if r.depth++; r.depth > deepest || r.lists > most {
		r.unclear, r.i = true, len(r.s)
		return
	}
	defer func() { r.depth-- }()
	var c command
	for r.i < len(r.s) {
		b := r.s[r.i]
		switch {
		case end != 0 && b == end:
			r.i++
			r.ends(&c, "")
			r.unclear = r.unclear || len(r.docs) > 0
			return
		case b == '\n':
			r.i++
			r.ends(&c, "\n")
			r.bodies()
		case strings.IndexByte(";&|)", b) >= 0: // a ) that nothing opened: case x) …
			sep := string(b)
			if r.i++; r.i < len(r.s) && r.s[r.i] == b && b != ')' {
				r.i++ // && ||
				sep += sep
			}
			r.ends(&c, sep)
		case b == '(':
			r.i++
			r.ends(&c, "")
			r.sub(')')
		case strings.IndexByte(" \t\r", b) >= 0:
			r.i++
		case strings.HasPrefix(r.s[r.i:], "\\\n"):
			r.i += 2
		case b == '#':
			line, _, _ := strings.Cut(r.s[r.i:], "\n")
			r.i += len(line)
		case strings.HasPrefix(r.s[r.i:], "<<") && !strings.HasPrefix(r.s[r.i:], "<<<"):
			r.i += 2
			for r.i < len(r.s) && strings.IndexByte("- \t", r.s[r.i]) >= 0 {
				r.i++
			}
			from := r.i
			d := &heredoc{end: r.word().s}
			d.plain = strings.ContainsAny(r.s[from:r.i], `'"\`)
			c.docs, r.docs = append(c.docs, d), append(r.docs, d)
		case b == '<', b == '>':
			for r.i++; r.i < len(r.s) && strings.IndexByte("<>&|", r.s[r.i]) >= 0; {
				r.i++ // >>, 2>&1, >|
			}
			for r.i < len(r.s) && strings.IndexByte(" \t", r.s[r.i]) >= 0 {
				r.i++
			}
			if w := r.word(); b == '<' && w.s != "" {
				c.in = &w
			}
		default:
			w := r.word()
			if r.i < len(r.s) && strings.IndexByte("<>", r.s[r.i]) >= 0 && strings.Trim(w.s, "0123456789") == "" {
				continue // the 2 of 2>
			}
			c.words = append(c.words, w)
		}
	}
	r.ends(&c, "")
	r.unclear = r.unclear || end != 0 || len(r.docs) > 0 // something does not end
}

// sub reads what runs in a shell of its own: a cd in there ends with it.
func (r *reader) sub(end byte) {
	was := *r
	*r = reader{found: r.found, s: r.s, i: r.i, dir: r.dir, depth: r.depth, tick: end == '`'}
	r.list(end)
	was.i = r.i
	*r = was
}

// word reads one. What a $(…) in it says runs too, and stays in the word, as it
// is written.
func (r *reader) word() (w word) {
	var b strings.Builder
	for ; r.i < len(r.s); r.i++ {
		switch c := r.s[r.i]; {
		case strings.IndexByte(" \t\r\n;&|()<>", c) >= 0, c == '`' && r.tick:
			w.s = b.String()
			return w
		case c == '\\':
			if r.i++; r.i < len(r.s) && r.s[r.i] != '\n' {
				b.WriteByte(r.s[r.i])
			}
		case c == '\'':
			b.WriteString(r.until('\''))
		case c == '"':
			w.open = r.quoted(&b) || w.open
		case c == '$' && strings.HasPrefix(r.s[r.i:], "$'"):
			w.open = true // \n, \x41: not read
			for r.i += 2; r.i < len(r.s) && r.s[r.i] != '\''; r.i++ {
				if r.s[r.i] == '\\' {
					r.i++
				}
			}
		case c == '$', c == '`':
			w.open = true
			r.fill(&b)
		default:
			w.open = w.open || strings.IndexByte("*?[{", c) >= 0 || c == '~' && b.Len() == 0
			b.WriteByte(c)
		}
	}
	r.i, w.s = min(r.i, len(r.s)), b.String()
	return w
}

// until is what comes after the character at i, up to the next quote, where i is
// then.
func (r *reader) until(quote byte) string {
	from := r.i + 1
	n := strings.IndexByte(r.s[from:], quote)
	if n < 0 {
		r.unclear, n = true, len(r.s)-from
	}
	r.i = from + n
	return r.s[from:r.i]
}

// quoted reads "…", from its first quote to its last, and says whether anything is
// filled in.
func (r *reader) quoted(b *strings.Builder) (open bool) {
	for r.i++; r.i < len(r.s); r.i++ {
		switch c := r.s[r.i]; c {
		case '"':
			return open
		case '\\':
			if r.i++; r.i < len(r.s) && r.s[r.i] != '\n' {
				if strings.IndexByte("$`\"\\", r.s[r.i]) < 0 {
					b.WriteByte('\\')
				}
				b.WriteByte(r.s[r.i])
			}
		case '$', '`':
			open = true
			r.fill(b)
		default:
			b.WriteByte(c)
		}
	}
	r.unclear = true
	return open
}

// fill reads what the shell fills in, from its $ or ` to its last character. That
// of $x is the $: the name goes on as the word does.
func (r *reader) fill(b *strings.Builder) {
	from, rest := r.i, r.s[r.i:]
	switch {
	case rest[0] == '`':
		r.i++
		r.sub('`')
		r.i--
	case isSum(rest):
		r.i += strings.Index(rest, "))") + 1
	case strings.HasPrefix(rest, "$("):
		r.i += 2
		r.sub(')')
		r.i--
	case strings.HasPrefix(rest, "${"):
		n := strings.IndexByte(rest, '}')
		if n < 0 {
			r.unclear, n = true, len(rest)-1
		}
		r.unclear = r.unclear || strings.Contains(rest[:n], "$(") || strings.Contains(rest[:n], "`")
		r.i += n
	}
	r.i = min(r.i, len(r.s)-1)
	b.WriteString(r.s[from : r.i+1])
}

// isSum says whether s begins with $((1+2)), and not with the two shells of $((./up)).
func isSum(s string) bool {
	sum, _, ok := strings.Cut(s, "))")
	sum, sums := strings.CutPrefix(sum, "$((")
	return ok && sums && strings.Trim(sum, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_ \t$+-*/%<>=!&|^~?:,") == ""
}

// bodies reads what is in the heredocs that the line above began.
func (r *reader) bodies() {
	docs := r.docs
	r.docs = nil
	for _, d := range docs {
		from, to := r.i, -1
		for to < 0 && r.i < len(r.s) {
			line, _, _ := strings.Cut(r.s[r.i:], "\n")
			if strings.TrimLeft(line, "\t") == d.end {
				to = r.i
			}
			r.i = min(r.i+len(line)+1, len(r.s))
		}
		if to < 0 {
			r.unclear, to = true, len(r.s)
		}
		switch text := r.s[from:to]; {
		case d.shell:
			r.read(text, d.dir, r.depth)
		case !d.plain && (strings.Contains(text, "$(") || strings.Contains(text, "`")), d.code && speaks(text):
			r.unclear = true
		}
	}
}

// ends takes in a command that has ended, with sep.
func (r *reader) ends(c *command, sep string) {
	if sep == "\n" && len(c.words) == 0 {
		return // after an && too
	}
	all := *c
	*c = command{}
	r.run(all, sep)
	if r.moved && sep != "&&" { // [ -d sub ] && cd sub; ./up
		r.dir, r.moved = "", false
	}
	r.after = sep
}

func (r *reader) run(c command, sep string) {
	for _, w := range c.words {
		r.block += blocks[w.s]
		if _, ok := blocks[w.s]; !ok {
			break
		}
	}
	for _, w := range c.words {
		if name, _, _ := strings.Cut(w.s, "="); isAssignment(w.s) && slices.Contains(loads, name) {
			r.unclear = true
		}
	}
	ws := program(c.words)
	if len(ws) == 0 {
		return
	}
	if slices.ContainsFunc(c.words, func(w word) bool { return bare(w.s) == "xargs" }) {
		c.in, c.docs = nil, nil // xargs reads it, and makes words of it
	}
	switch name := bare(ws[0].s); {
	case name == "cd":
		r.cd(ws[1:])
		switch {
		case r.block > 0, r.after == "||", r.after == "|", sep == "|", sep == "&": // it may not run, or moves nobody else
			r.dir = ""
		case r.after == "&&":
			r.moved = true
		}
		return
	case name == "pushd", name == "popd":
		r.dir = ""
		return
	case name == "eval", name == "trap": // its words are a command
		r.unclear = true
		return
	case slices.Contains(readers, name) && !slices.ContainsFunc(ws, func(w word) bool { return strings.HasPrefix(w.s, "--pre") }): // rg --pre
		return
	}
	scripted := false // the words after an interpreter are its own, or its script's
	for i, w := range ws {
		first := i == 0 || slices.Contains([]string{"-exec", "-execdir", "-ok"}, ws[i-1].s) // find
		switch {
		case scripted:
		case isInterpreter(w.s, first):
			scripted = true
			r.interpret(ws[i:], c, first)
		case strings.ContainsAny(w.s, " \t\n"): // a command in one word: env -S "sh fix.sh"
			r.unclear = r.unclear || speaks(w.s)
		case i > 0 && ws[i-1].s == "-f" && strings.HasSuffix(ws[0].s, "awk"):
			r.input(command{in: &w}, false, true)
		}
		switch {
		case !strings.Contains(w.s, "/") && !w.open:
			// Found by $PATH: the user's own, most likely.
		case w.open, !filepath.IsAbs(w.s) && r.dir == "":
			r.unclear = r.unclear || first
		case ofSystem(w.s):
		case isProgram(r.path(w.s)):
			r.add(r.path(w.s), first)
		default: // not there, yet: an earlier command may put it there
			r.unclear = r.unclear || first
		}
	}
}

func (r *reader) path(w string) string {
	if filepath.IsAbs(w) {
		return filepath.Clean(w)
	}
	return filepath.Join(r.dir, w)
}

func (r *reader) cd(ws []word) {
	switch {
	case len(ws) != 1, ws[0].open, ws[0].s == "", strings.HasPrefix(ws[0].s, "-"), !filepath.IsAbs(ws[0].s) && r.dir == "":
		r.dir = ""
	default:
		r.dir = r.path(ws[0].s)
	}
}

// interpret is about ws, an interpreter and the words after it: which of them is
// the file it runs, unless the program is in the command itself.
func (r *reader) interpret(ws []word, c command, runs bool) {
	name := kind(ws[0].s)
	shell := strings.HasSuffix(name, "sh")
	takes, last := false, "" // takes: the word may be the flag's in front of it
	for i, w := range ws[1:] {
		rest := ws[i+2:]
		switch {
		case w.s == "-", shell && w.s == "-s":
			r.input(c, shell, runs)
			return
		case w.s == "--version":
			return
		case name == "python" && w.s == "-m":
			r.module(rest, runs)
			return
		case inline(name, w.s):
			switch {
			case len(rest) == 0:
				r.unclear = true
			case shell:
				r.read(rest[0].s, r.dir, r.depth)
			default:
				r.unclear = r.unclear || speaks(rest[0].s)
			}
			return
		case strings.HasPrefix(w.s, "-"):
			r.unclear = r.unclear || strings.Contains(w.s, "/") // --import=./a.mjs
			takes = takesWord(name, w.s)
			continue
		case r.there(w):
			r.add(r.path(w.s), runs && !takes)
			if !takes {
				return
			}
			last = r.path(w.s)
		case !takes && name != "deno" && name != "bun": // these have words of their own first: run
			r.unclear = true
			return
		}
		takes = false
	}
	if last != "" {
		r.add(last, runs)
		return
	}
	r.input(c, shell, runs)
}

// speaks says whether text, a program or a command in quotes, has the name of an
// interpreter in it, or of a file from here: it may run that, or load it.
func speaks(text string) bool {
	return slices.ContainsFunc(strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("./_-", r)
	}), func(w string) bool {
		return strings.HasPrefix(w, "./") || strings.HasPrefix(w, "../") || isInterpreter(w, false)
	})
}

// there says whether w is a file, where the command runs.
func (r *reader) there(w word) bool {
	return !w.open && w.s != "" && (filepath.IsAbs(w.s) || r.dir != "") && isFile(r.path(w.s))
}

// input: an interpreter reads its program from what comes in.
func (r *reader) input(c command, shell, runs bool) {
	switch {
	case c.in != nil && r.there(*c.in):
		r.add(r.path(c.in.s), runs)
	case c.in != nil, len(c.docs) == 0:
		r.unclear = true
	default:
		d := c.docs[len(c.docs)-1]
		d.shell, d.code, d.dir = shell, !shell, r.dir
	}
}

// module is what python3 -m runs: a file, if it is one of the project's. An
// installed one (pytest) is as make is.
func (r *reader) module(ws []word, runs bool) {
	if len(ws) == 0 || ws[0].open || r.dir == "" {
		r.unclear = true
		return
	}
	m := r.path(strings.ReplaceAll(ws[0].s, ".", "/"))
	for _, p := range []string{m + ".py", m + "/__main__.py"} {
		if isFile(p) {
			r.add(p, runs)
			return
		}
	}
}

// inline says whether flag has the program after it, in the command.
func inline(name, flag string) bool {
	if len(flag) < 2 || flag[0] != '-' {
		return false
	}
	first, last := flag[1:2], flag[len(flag)-1:]
	switch {
	case first == "-":
		return flag == "--eval" || flag == "--print"
	case strings.HasSuffix(name, "sh"):
		return strings.Contains(flag, "c")
	case name == "python":
		return !strings.Contains("WX", first) && strings.Contains(flag, "c")
	case name == "php":
		return last == "r"
	}
	return first == "e" || !strings.Contains("MmIrC", first) && strings.Contains("eEp", last) // node -p, perl -ne, not ruby -rset
}

// takesWord says whether the word after flag may belong to it: it is not what is
// run, then, or not all of it.
func takesWord(name, flag string) bool {
	if long, ok := strings.CutPrefix(flag, "--"); ok {
		return slices.Contains([]string{"require", "import", "loader", "experimental-loader", "env-file", "rcfile", "init-file", "preload", "config", "tsconfig"}, long)
	}
	letters := "rIClS"
	switch {
	case strings.HasSuffix(name, "sh"):
		letters = "oO"
	case name == "python":
		letters = "WX"
	}
	return strings.Contains(letters, flag[len(flag)-1:])
}

// loads are the variables that say which file a name is, or what runs before the
// program does.
var loads = []string{"PATH", "ENV", "BASH_ENV", "ZDOTDIR", "NODE_OPTIONS", "PERL5OPT", "RUBYOPT", "LD_PRELOAD", "LD_LIBRARY_PATH", "DYLD_INSERT_LIBRARIES", "DYLD_LIBRARY_PATH"}

// blocks are the words in front of a command that begin something, or end it.
var blocks = map[string]int{"if": 1, "while": 1, "until": 1, "for": 1, "select": 1, "case": 1, "{": 1, "then": 0, "elif": 0, "else": 0, "do": 0, "!": 0, "fi": -1, "done": -1, "esac": -1, "}": -1}

// readers do nothing with their words but read them, write them or move them.
var readers = []string{"[", "[[", "test", "echo", "printf", "true", "false", "which", "type", "cat", "ls", "head", "tail", "wc", "file", "stat", "du",
	"grep", "egrep", "fgrep", "rg", "diff", "cmp", "rm", "cp", "mv", "ln", "mkdir", "touch", "chmod"}

// program is ws without what may stand in front of the program: FOO=1, then, env,
// timeout 9. None: it is no command.
func program(ws []word) []word {
	for len(ws) > 0 {
		switch name := bare(ws[0].s); {
		case isAssignment(ws[0].s):
		case slices.Contains([]string{"!", "{", "}", "if", "then", "elif", "else", "while", "until", "do"}, name):
		case slices.Contains([]string{"for", "case", "select", "function", "done", "fi", "esac"}, name),
			name == "command" && len(ws) > 1 && (ws[1].s == "-v" || ws[1].s == "-V"): // as which
			return nil
		case slices.Contains([]string{"env", "time", "exec", "command", "builtin", "nohup", "setsid", "nice", "timeout", "stdbuf", "caffeinate", "xargs", "sudo", "doas"}, name):
			for len(ws) > 1 && (strings.HasPrefix(ws[1].s, "-") || isAssignment(ws[1].s) || ws[1].s != "" && ws[1].s[0] >= '0' && ws[1].s[0] <= '9') {
				ws = ws[1:]
			}
		default:
			return ws
		}
		ws = ws[1:]
	}
	return nil
}

func isAssignment(w string) bool {
	name, _, ok := strings.Cut(w, "=")
	return ok && name != "" && strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_+") == ""
}

// ofSystem says whether w is where nobody but the system writes.
func ofSystem(w string) bool {
	return slices.Contains([]string{"/bin", "/sbin", "/usr/bin", "/usr/sbin"}, filepath.Dir(filepath.Clean(w)))
}

// bare is w, without its directory if it is the system's: /usr/bin/env is env.
func bare(w string) string {
	if ofSystem(w) {
		return filepath.Base(w)
	}
	return w
}

// kind is the name of an interpreter, without its directory and its version.
func kind(w string) string { return strings.TrimRight(filepath.Base(w), "0123456789.") }

func isInterpreter(w string, first bool) bool {
	if w == "." || w == "source" {
		return first
	}
	return slices.Contains([]string{"sh", "bash", "zsh", "dash", "ksh", "fish", "python", "node", "tsx", "ts-node", "ruby", "perl", "php", "deno", "bun",
		"lua", "osascript", "Rscript", "julia", "tclsh", "expect", "pwsh"}, kind(w))
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// isProgram says whether the file path can be run as it is.
func isProgram(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0
}

// AddFound is fs, and what a repository has git start: the file where that is written, and
// the program, if it is a file by its path. Whoever agrees to git status there agrees to
// these, as they are: one letter more in .git/config, and they are asked again. git hands what
// it starts to a shell, so it is read as a command is: sh ./x.sh runs x.sh, and of sh $X nobody
// can say what it runs. Lesson 112.
func AddFound(fs []File, f gitrepo.Found) (all []File, unclear bool) {
	in := found{files: fs}
	in.add(f.File, f.Key == gitrepo.Hook)
	if len(f.Starts) > longest {
		return in.files, true
	}
	if f.Starts != "" {
		in.read(f.Starts, f.Dir, 0)
	}
	return in.files, in.unclear
}

func read(path string) (File, bool) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return File{}, false
	}
	f := File{Path: path, Size: st.Size(), Time: st.ModTime()}
	if st.Size() > biggest {
		f.Sum = fmt.Sprintf("size %d at %d", st.Size(), st.ModTime().UnixNano())
		return f, true
	}
	b, err := os.ReadFile(path)
	if err != nil {
		f.Sum = "unreadable"
		return f, true
	}
	sum := sha256.Sum256(b)
	f.Sum = hex.EncodeToString(sum[:])
	return f, true
}
