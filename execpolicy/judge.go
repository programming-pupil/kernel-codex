package execpolicy

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/shellsplit"
)

// Hit is a rule that is about a command.
type Hit struct {
	Text     string   `json:"text"` // the command, as it stands in the line
	Rule     string   `json:"rule"` // Rule.String
	Decision Decision `json:"decision"`
	Why      string   `json:"why,omitempty"`
	At       string   `json:"at,omitempty"` // Rule.At
	// Doubt, if not "", is why it cannot be told whether the rule is about the command.
	Doubt string `json:"doubt,omitempty"`
}

func (r *Rule) hit(text, doubt string) Hit {
	return Hit{Text: text, Rule: r.String(), Decision: r.Decision, Why: r.Why, At: r.At(), Doubt: doubt}
}

// Allow is the rule that lets a command run whose words are args, all of them known; nil:
// there is none. It says nothing of the other rules: Stops has to be asked as well.
func (p *Policy) Allow(args []string) *Rule {
	if p == nil || len(args) == 0 {
		return nil
	}
	for _, r := range p.Rules {
		if r.Decision == Allow && r.begins(args, slices.Contains(p.Paths[path.Base(args[0])], args[0])) {
			return r
		}
	}
	return nil
}

// Allowed is Allow, as a Hit: text is the command as it is written.
func (p *Policy) Allowed(args []string, text string) (Hit, bool) {
	if r := p.Allow(args); r != nil {
		return r.hit(text, ""), true
	}
	return Hit{}, false
}

// Why a command may be one that a rule is about.
const (
	Gaps      = "part of it is known only once it runs"
	Options   = "there are options in between"
	Elsewhere = "the option is there, at another place or along with others"
)

// Stops are the rules that forbid a command of line, or want the user asked about it, and those
// that may: the strictest first, and the sure ones before those in doubt.
func (p *Policy) Stops(line string) []Hit {
	if !p.Has(Prompt, Forbidden) {
		return nil
	}
	var hits []Hit
	for _, c := range shellsplit.Hunt(line) {
		for _, r := range p.Rules {
			if r.Decision == Allow {
				continue
			}
			if doubt, ok := r.about(c); ok && !slices.ContainsFunc(hits, func(h Hit) bool { return h.At == r.At() && h.Rule == r.String() && (h.Doubt == "" || doubt != "") }) {
				hits = append(hits, r.hit(c.Text, doubt))
			}
		}
	}
	slices.SortStableFunc(hits, func(a, b Hit) int {
		return cmp.Or(b.Decision.strict()-a.Decision.strict(), doubts(a)-doubts(b))
	})
	return hits
}

func doubts(h Hit) int {
	if h.Doubt != "" {
		return 1
	}
	return 0
}

// about says whether the command c may be one that r is about, and, if it is not sure, why.
// It goes by the program's name, in whatever directory the program lies, and whether it is
// written git or GIT: to the file system of a Mac that is the same file.
//
// A program takes an option wherever it stands: git push origin --force is git push --force.
// So an option that the rule wants is looked for in all the words, up to a --.
func (r *Rule) about(c shellsplit.Found) (doubt string, ok bool) {
	if c.Any != "" {
		return c.Any, true
	}
	ws := c.Words
	switch r.fits(0, ws[0]) {
	case maybe:
		doubt = Gaps
		if ws[0].Bare { // $x may be all of git push
			return doubt, true
		}
	case no:
		return "", false
	}
	ws = ws[1:]
	all, looked := ws, 0
	for i := 1; i < len(r.Pattern); i++ {
		fits := no
		if len(ws) > 0 {
			fits = r.fits(i, ws[0])
		}
		if fits == no && looked < i {
			looked = i
			if why := r.option(i, all); why != "" {
				doubt = cmp.Or(doubt, why)
				continue
			}
		}
		if len(ws) == 0 {
			return "", false
		}
		w := ws[0]
		switch {
		case fits == maybe && w.Bare:
			return Gaps, true
		case fits == maybe:
			doubt = Gaps
		case fits == yes:
		case strings.HasPrefix(w.Text, "-"): // git -C dir push
			if doubt == "" {
				doubt = Options
			}
			if ws = ws[1:]; len(ws) > 1 && !strings.Contains(w.Text, "=") && !strings.HasPrefix(ws[0].Text, "-") && r.fits(i, ws[0]) == no {
				ws = ws[1:]
			}
			i--
			continue
		default:
			return "", false
		}
		ws = ws[1:]
	}
	return doubt, true
}

// option looks for an option that r wants at i anywhere in ws: -f, or the letters of -rf in
// -vrf, or in -r and -f. It says why that is in doubt; "": it is not there.
func (r *Rule) option(i int, ws []shellsplit.Word) (doubt string) {
	want := Rule{Pattern: [][]string{nil, slices.DeleteFunc(slices.Clone(r.Pattern[i]), func(w string) bool { return !strings.HasPrefix(w, "-") })}, AnyCase: r.AnyCase}
	letters := map[rune]bool{}
	for _, w := range ws {
		if w.Text == "--" {
			break
		}
		name := w
		name.Text, _, _ = strings.Cut(w.Text, "=") // --force=yes
		switch max(want.fits(1, w), want.fits(1, name)) {
		case yes:
			return Elsewhere
		case maybe:
			return Gaps
		}
		if short(w.Text) {
			for _, c := range w.Text[1:] {
				letters[c] = true
			}
		}
	}
	if slices.ContainsFunc(want.Pattern[1], func(w string) bool {
		return short(w) && len(w) <= len("-vrf") && !strings.ContainsFunc(w[1:], func(c rune) bool { return !letters[c] })
	}) {
		return Elsewhere
	}
	return ""
}

// short says whether the letters in w are options each, as in -rf, and not one of its own as
// --force is. To find, -delete is one; there are not many like it, and they are longer.
func short(w string) bool { return len(w) > 1 && w[0] == '-' && w[1] != '-' }

type fit int

const (
	no fit = iota
	maybe
	yes
)

// fits says whether w is the word that stands at i in r.
func (r *Rule) fits(i int, w shellsplit.Word) fit {
	best := no
	for _, want := range r.Pattern[i] {
		switch name := w.Name(); {
		case i == 0 && !strings.Contains(want, "/") && !strings.Contains(name, shellsplit.Gap):
			if strings.EqualFold(want, name) {
				return yes
			}
		case w.Known():
			if r.among([]string{want}, w.Text) {
				return yes
			}
		case i == 0 && !strings.Contains(want, "/") && (shellsplit.Word{Text: name}).Could(want), w.Could(want):
			best = maybe
		case w.Bare: // the first word of it begins as it does, and what comes behind may be any
			if known, _, _ := strings.Cut(w.Text, shellsplit.Gap); strings.HasPrefix(want, known) || i > 0 && strings.HasPrefix(known, "-") {
				best = maybe
			}
		}
	}
	return best
}
