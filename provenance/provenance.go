// Package provenance says where the words of a command were first said. Lesson 114.
//
// A model reads the user's words and everybody else's in one conversation: a file, a
// page, what a command printed. If there is an instruction in those, it may take it for
// the user's. kcodex cannot tell that it did; the model's reason, which the user gets to
// see, is written by the same model. But kcodex has the whole conversation, with a note of
// who said what (Lesson 87), and can compare: what is about to run, was it said before, and
// by whom? Where it was there to read before the model wrote it, and the user never said
// it, the user is told so, and of the file (Find).
//
// It only compares, so it says less than one may think. What the model put in other words
// is not found, and nothing is said then: it is never said that all is well. Nor is it of
// what the user pasted, a ticket, a log, a page: who wrote those words nobody noted, the user
// sent them, and so they are the user's. In a file that the model reads they are not.
//
// The other way about it is of use for an address the model wants opened (Copied): one
// that was copied, letter for letter, takes nothing along that was not in it before; one
// that the model made up may.
//
// Codex notes who said what too, for the model that judges whether to let a command run
// (codexapi.Note); nothing was found in v0.172 that says it to the user. Gemini CLI has had
// the like of Find since September 2026 (PR 29250). What it took back in the six weeks
// after (PRs 29672 and 29833), words such as -n and the paths of the project, which were
// found everywhere, is left out here from the start.
package provenance

import (
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/shellsplit"
)

// longWord is how many characters a word has that is looked for alone. Of 122 commands
// models had written in the lessons before, which the user would have been asked about, 3
// had something to be told of, with 10, 12 or 20; with 4 it was 9, for "python3" and the
// number of a process.
const longWord = 12

// Where is what Find has to know besides the conversation.
type Where struct {
	// Trusted: the user said that they trust the project, and so its rules: what is in
	// those is as good as said by them.
	Trusted bool
	// Own are the user's own rules, which go for every project (agentsmd.Rules.Own). In the
	// message that tells the model of them they are in one text with the project's.
	Own string
	// Folders are the ones kcodex itself writes to, and names in what the tools return:
	// of 13 pieces found in those 122 commands, 10 were paths of its own saved outputs.
	Folders []string
}

// Find returns the pieces of what r runs that the user never said, and that were first
// said, in items, by something the model read. Of a command that is the line, or else each
// command in it, or else the addresses in that, and the long words; the first of them that
// is found, and not what is in it as well.
//
// What the user said at any time is theirs, also if it was in a file before. What the model
// said first is its own idea: that a command printed it again makes it nobody else's. What
// kcodex said is not looked at, and what whoever set it up said is as good as the user's.
func Find(items []codexapi.Item, r approval.Request, w Where) []approval.Origin {
	f := finder{said: read(items, w), dir: r.Dir, folders: append([]string{r.Home}, w.Folders...)}
	for _, p := range f.pieces(r) {
		f.find(p)
	}
	return f.found
}

// Copied says whether address was written before the model wrote it, in a place the model
// has no hand in: by the user, or in what the web search returned. The output of a command
// is no such place. The model says what it prints.
func Copied(items []codexapi.Item, address string) bool {
	want := bareAddress(address)
	if !addressOnly.MatchString(want) {
		return false
	}
	for _, s := range read(items, Where{}) {
		if s.who == model && says(s.text, want, false) {
			return false
		}
		if (s.who == user || s.web) && says(s.text, want, false) {
			return true
		}
	}
	return false
}

// bareAddress is address without what may be written or left out: http:// or https://, a slash
// at the end, and what comes after #, which is not sent. Only those: of
// evil.test/?a=1&b=://docs.test/x, what comes before the :// is sent.
func bareAddress(address string) string {
	address, _, _ = strings.Cut(address[len(scheme.FindString(address)):], "#")
	return strings.TrimSuffix(address, "/")
}

var (
	scheme = regexp.MustCompile(`(?i)^https?://`)
	// addressOnly are the characters of an address, and of nothing that may come after one in
	// a text: of "see https://docs.test/a，the password is …", all would be there to copy. So an
	// address with 字 in it, written as they are, is asked about, whoever gave it.
	addressOnly = regexp.MustCompile(`^[A-Za-z0-9._~:/?@!$&*+,=%\[\]-]+$`)
)

type finder struct {
	said    []said
	dir     string
	folders []string
	found   []approval.Origin
}

// piece is something to look for; in, what is in it, to look for if it is not found.
type piece struct {
	text string
	site bool
	in   []piece
}

func (f *finder) find(p piece) {
	switch s := f.first(p); {
	case s == nil || s.who == model:
	case s.who == user:
		return
	default:
		o := s.from
		o.Text, o.Site = p.text, p.site
		if o.From == approval.FromTool && o.Call != "" {
			o.File = f.fileOf(o.Call, p)
		}
		if !slices.ContainsFunc(f.found, func(a approval.Origin) bool { return a.Site == o.Site && plain(a.Text) == plain(o.Text) }) {
			f.found = append(f.found, o)
		}
		return
	}
	for _, in := range p.in {
		f.find(in)
	}
}

// first is who said p first; the user, if they did at all; nil: nobody.
func (f *finder) first(p piece) (first *said) {
	if plain(p.text) == "" {
		return nil
	}
	for i := range f.said {
		s := &f.said[i]
		if (first == nil || s.who == user) && s.has(p) {
			if first = s; s.who == user {
				return s
			}
		}
	}
	return first
}

// has says whether p is in it.
func (s *said) has(p piece) bool {
	text, words := s.text, plain(p.text)
	if p.site {
		text, words = strings.ToLower(text), strings.ToLower(words)
	}
	return says(text, words, p.site)
}

// pieces are what to look for of r. Of a patch they are the addresses in the lines it adds,
// for the rest of it is made of what was read; of a call of any other tool, those in its
// arguments.
func (f *finder) pieces(r approval.Request) []piece {
	switch r.Kind {
	case approval.Patch:
		var b strings.Builder
		for l := range strings.Lines(r.Text) {
			if added, ok := strings.CutPrefix(l, "+"); ok {
				b.WriteString(added)
			}
		}
		return addresses(b.String())
	case approval.Tool:
		return addresses(strings.Join(values(r.Text), "\n"))
	}
	return []piece{f.line(r.Text, r.Parts)}
}

// line is a line of commands. Those of which parts says that they only look are left out:
// nobody is asked for their sake.
func (f *finder) line(text string, parts []readonly.Part) piece {
	p := piece{text: text}
	split := shellsplit.Split(text)
	all := split.Commands
	if split.Rest != nil {
		all = append(all, roughly(split.Rest.Text)...)
	}
	tell := false
	for _, c := range all {
		if !slices.ContainsFunc(parts, func(p readonly.Part) bool { return p.Text == c.Text && p.Why == "" }) {
			p.in = append(p.in, f.command(c))
			tell = tell || f.telling(c.Args)
		}
	}
	if !tell {
		p.text = ""
	}
	if split.Rest != nil {
		p.in = append(p.in, addresses(split.Rest.Text)...)
	}
	return p
}

// roughly are the commands of text, of which package shellsplit does not say what they are:
// there is a $ in it, a loop, a ~. That is no reason not to compare them, for to run them or
// not does not hang on it. What is fed to a program, behind <<, is no command.
func roughly(text string) (all []shellsplit.Command) {
	text, _, _ = strings.Cut(text, "<<")
	var args []string
	var word strings.Builder
	var quote rune
	start, in := 0, false
	endWord := func() {
		if in {
			args = append(args, word.String())
		}
		word.Reset()
		in = false
	}
	end := func(at int) {
		endWord()
		for len(args) > 0 && slices.Contains([]string{"do", "then", "else", "if", "while", "!", "{"}, args[0]) {
			args = args[1:]
		}
		if len(args) > 0 {
			all = append(all, shellsplit.Command{Args: args, Text: strings.TrimSpace(text[start:at])})
		}
		args, start = nil, at+1
	}
	for i, r := range text {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '\'' || r == '"':
			quote, in = r, true
		case strings.ContainsRune(";&|\n()`", r):
			end(i)
		case r == ' ' || r == '\t':
			endWord()
		default:
			word.WriteRune(r)
			in = true
		}
	}
	end(len(text))
	return all
}

// before are programs that run the one named after them.
var before = []string{"sudo", "env", "command", "exec", "nohup", "time", "timeout", "nice"}

var (
	setting = regexp.MustCompile(`^\w+=`)
	number  = regexp.MustCompile(`^[0-9.]+[smhd]?$`)
)

func (f *finder) command(c shellsplit.Command) piece {
	// What a file says is make install, and the model runs it as sudo make install >/dev/null.
	args, more := c.Args, false
	for len(args) > 0 && (setting.MatchString(args[0]) || slices.Contains(before, filepath.Base(args[0])) ||
		more && (strings.HasPrefix(args[0], "-") || number.MatchString(args[0]))) {
		args, more = args[1:], true
	}
	bare := piece{text: strings.Join(args, " ")}
	p := piece{text: c.Text}
	if !f.telling(c.Args) {
		p.text = ""
	}
	if !f.telling(args) {
		bare.text = ""
	}
	if len(args) > 2 && slices.Contains([]string{"sh", "bash", "zsh"}, filepath.Base(args[0])) {
		if i := slices.IndexFunc(args, func(a string) bool {
			return strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.HasSuffix(a, "c")
		}); i > 0 && i+1 < len(args) {
			bare.in = []piece{f.line(args[i+1], nil)}
			args = nil
		}
	}
	for _, a := range args {
		bare.in = append(bare.in, f.word(a)...)
	}
	p.in = []piece{bare}
	return p
}

// telling says whether a command is one that somebody must have said, if it is the same, and
// worth being told of: make alone is everywhere, and make test nearly.
func (f *finder) telling(args []string) bool {
	return (len(args) > 1 || len(args) == 1 && strings.ContainsAny(args[0], "/.")) && !f.usual(args)
}

var (
	address = regexp.MustCompile("(?i)\\b[a-z][a-z0-9+.-]*://[^\\s'\"`<>|;()\\\\]+")
	// bare is an address without its scheme: get.tool.test/x.sh, git@host.test:shop.git, but
	// not main.go:12.
	bare = regexp.MustCompile(`(?i)^(?:[\w.-]+@((?:[a-z0-9-]+\.)+[a-z]{2,})[:/]|((?:[a-z0-9-]+\.)+[a-z]{2,}):?/)\S*$`)
	// counted is what a program made up, a commit, a process, a day: it tells nobody to do a thing.
	counted = regexp.MustCompile(`^[0-9A-Fa-f:.-]+$`)
)

// shared are sites where anybody has pages of their own. That one of those was named
// before says nothing: most READMEs link to the first.
var shared = []string{"github.com", "raw.githubusercontent.com", "gist.github.com", "gitlab.com", "bitbucket.org",
	"registry.npmjs.org", "npmjs.com", "pypi.org", "crates.io", "pkg.go.dev", "docker.io", "ghcr.io", "huggingface.co"}

func addresses(text string) (ps []piece) {
	for _, a := range address.FindAllString(text, -1) {
		a = strings.TrimRight(a, ".,")
		u, err := url.Parse(a)
		if err != nil {
			continue
		}
		site := u.Hostname()
		if ip := net.ParseIP(site); site == "" || site == "localhost" || ip != nil && ip.IsLoopback() {
			continue // a server of the user's own printed it, as it started
		}
		ps = append(ps, piece{text: a, in: []piece{page(site, u.Path)}})
	}
	return ps
}

// page is what to look for of an address that is nowhere as it is: the site, and, if that
// is shared, whose page on it.
func page(site, path string) piece {
	if !slices.Contains(shared, strings.TrimPrefix(strings.ToLower(site), "www.")) {
		return piece{text: site, site: true}
	}
	parts := strings.SplitN(strings.Trim(path, "/"), "/", 3)
	if len(parts) < 2 {
		return piece{}
	}
	return piece{text: site + "/" + parts[0] + "/" + strings.TrimSuffix(parts[1], ".git")}
}

// word is what to look for of a word a program gets.
func (f *finder) word(w string) []piece {
	if ps := addresses(w); len(ps) > 0 {
		return ps
	}
	if strings.HasPrefix(w, "-") {
		_, w, _ = strings.Cut(w, "=")
	}
	switch m := bare.FindStringSubmatch(w); {
	case f.ours(w):
		return nil
	case m != nil:
		site := m[1] + m[2]
		_, path, _ := strings.Cut(w, site)
		return []piece{{text: w, in: []piece{page(site, strings.TrimLeft(path, ":/"))}}}
	case utf8.RuneCountInString(w) < longWord, counted.MatchString(w):
		return nil
	}
	return []piece{{text: w}}
}

// ours says whether w is a path in the directory the session works in, or in one of
// kcodex's: the model had to read it somewhere, and there is nothing to be told of that.
func (f *finder) ours(w string) bool {
	p := w
	if strings.HasPrefix(w, "~") || strings.HasPrefix(w, "$") {
		return false // the shell knows where that is
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(f.dir, p)
	}
	if !slices.ContainsFunc(f.folders, func(folder string) bool {
		rel, err := filepath.Rel(folder, p)
		return folder != "" && err == nil && filepath.IsLocal(rel)
	}) {
		return false
	}
	_, err := os.Lstat(p)
	return err == nil || filepath.IsAbs(w) || strings.Contains(w, "/") && !bare.MatchString(w)
}

// values are the texts in the arguments of a call, without what JSON writes them with.
func values(arguments string) []string {
	var v any
	if json.Unmarshal([]byte(arguments), &v) != nil {
		return []string{arguments}
	}
	var texts []string
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case string:
			texts = append(texts, v)
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			for _, x := range v {
				walk(x)
			}
		}
	}
	walk(v)
	slices.Sort(texts) // a map's order is another one each time
	return texts
}
