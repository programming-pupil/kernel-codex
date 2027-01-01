// Package approval is what a person is asked before a call runs that
// changes something, and what they said (Lesson 110).
//
// So far kcodex gave the model a shell, or did not. With one, whatever the
// model wrote ran: it cleared a build cache in the middle of a command that
// had begun as a look around. This package has the words for the third way:
// show it to somebody first.
//
//   - Request is one call to be agreed to: what will run, to the letter, where,
//     and whether it has to be asked for at all (Need).
//   - Answer is what came of it, and who said so.
//   - Request.Keys is what "from now on" covers: the same thing, in the same
//     place, and the same program behind the name (Programs).
//   - Show makes visible what a terminal would hide.
//   - Answer.Refusal is what the model reads of a call that did not run.
//
// Two things are settled before anybody is asked: what only looks runs (package readonly),
// and what a rule is about does as the rule says (package execpolicy).
//
// It asks nobody itself: the session does (package session), through whoever
// embeds kcodex.
package approval

import (
	"cmp"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/whereis"
)

// Need says whether a call has to be agreed to. The zero value asks: a tool
// that does not say what it is, is asked about.
type Need int

const (
	// Ask: if there is anybody to ask. If not, the call runs: it is a tool of
	// the program's own that says nothing of itself, or one the user turned on
	// knowing what it does.
	Ask Need = iota
	// Must: nobody agreed, and it does not run.
	Must
	// Free: it changes nothing outside the conversation, or a rule lets it run. If it has a
	// Kind, that it ran without anybody being asked is written down.
	Free
	// Forbidden: a rule, or the permissions (Request.Shut), say that it does not run, and nobody can say otherwise: not the
	// user as they are asked, for they are not; not -yolo. Who wrote the rule can, in its
	// file, and then it is there for all to read. Lesson 115.
	Forbidden
)

// Kind is what sort of thing is to be agreed to: how it is shown.
type Kind string

const (
	Tool    Kind = ""        // a call of some tool: its name and its arguments
	Command Kind = "command" // a shell command
	Keys    Kind = "keys"    // input to a program that runs
	Patch   Kind = "patch"   // changes to files
)

// Request is a call that is to be agreed to.
type Request struct {
	Need Need   `json:"-"`
	Kind Kind   `json:"kind,omitempty"`
	Tool string `json:"tool"` // its name, as the model calls it
	// Text is what will run, to the letter: the command, the patch, the
	// input, the arguments. Show it with Show: it may hold anything.
	Text string `json:"text"`
	Dir  string `json:"dir,omitempty"`  // where
	Home string `json:"home,omitempty"` // where the session works: Dir may be anywhere
	// Of a command: the shell, and how it is started.
	Shell string `json:"shell,omitempty"`
	Login bool   `json:"login,omitempty"`
	TTY   bool   `json:"tty,omitempty"`
	// Into is the command of the program that gets the keys.
	Into string `json:"into,omitempty"`
	// Paths are the files a patch writes, absolute.
	Paths []string `json:"paths,omitempty"`
	// Runs are the files that are the programs Text runs, or names (Programs).
	Runs []File `json:"runs,omitempty"`
	// Unclear: it may run a file of which Text does not plainly say which it is,
	// so nobody can tell later whether it is the same. "From now on" is not to
	// be had.
	Unclear bool `json:"unclear,omitempty"`
	// Parts are the commands Text is made of, and why each has to be asked about, or
	// that it only looks (package readonly). nil: nobody took it apart. Lesson 111.
	Parts []readonly.Part `json:"parts,omitempty"`
	// Rules are the rules that decided it, the strictest first, as Policy.Stops has them: those
	// that forbid it, or have it asked about each time, and those that may be about it
	// (Hit.Doubt); or, of a command that is Free, those that let it run. Lesson 115.
	Rules []execpolicy.Hit `json:"rules,omitempty"`
	// Ruled: there are rules that let some commands run. What the model reads of one that did
	// not says so.
	Ruled bool `json:"-"`
	// With is what a command that only looks gets in its environment besides, each
	// NAME=value: nobody is asked about it, and it is not in Text (gitrepo.Calm, Lesson 112).
	With []string `json:"with,omitempty"`
	// Reason is why, in the model's words. Nobody has checked them: whoever
	// shows them says whose they are.
	Reason string `json:"reason,omitempty"`
	// Same, if not "", is what has to be the same for "from now on" to cover a
	// call, in the place of Text: for a picture, not each prompt anew.
	Same string `json:"same,omitempty"`
	// Else is what the model can do without asking, in the place of it, in words for the
	// model: said where nobody is there to ask. Lesson 114.
	Else string `json:"-"`
	// Own are the files among those it changes, or names, that kcodex itself goes by: its
	// settings, its rules for commands. Then it is Once, too. Lesson 116.
	Own []string `json:"own,omitempty"`
	// Beyond are those of Paths that the permissions do not let be written, unless somebody agrees,
	// and why: that is what they agree to, and no more. Lesson 118.
	Beyond []access.Verdict `json:"beyond,omitempty"`
	// Shut are files that a command reads, or names, or comes by, and that are not to be read, whoever agrees: if
	// it surely reads one, it is Forbidden, by the permissions and not by a rule; else whoever is asked is told,
	// for what it does with it is not in its words. Lesson 118.
	Shut []readonly.Shut `json:"shut,omitempty"`
	// Once: "from now on" is not to be had.
	Once bool `json:"once,omitempty"`
	// Keep are the rules that a yes from now on, for good, would keep: with all of them the
	// command runs, and whatever else begins as they say. Whoever asks shows them. None: that
	// yes is not to be had, and NoKeep, if it is not "", is why. Lesson 116.
	Keep   []remember.Offer `json:"keep,omitempty"`
	NoKeep string           `json:"no_keep,omitempty"`
	// Script is the call that is a script, if it is the script that makes
	// this one (Lesson 70).
	Script string `json:"script,omitempty"`
	// Changed are files of Runs that are not what they were when the user
	// agreed to this before, or while they thought about it.
	Changed []string `json:"changed,omitempty"`
	// Origins are pieces of it that the user never said, and where they were first said.
	// The session fills them in as it asks: what the model reads of the call never has
	// them, for the words are a stranger's. Lesson 114.
	Origins []Origin `json:"origins,omitempty"`
}

// Outside is what of it is not below Home, or Dir, if there is no Home: the Paths
// of a patch, for what it calls docs/a.md may be anywhere, if docs is a link, and
// its text does not say so; or Dir, where it runs, if it has no Paths.
func (r Request) Outside() []string {
	home := whereis.Real(cmp.Or(r.Home, r.Dir))
	at := r.Paths
	if len(at) == 0 && r.Dir != "" {
		at = []string{whereis.Real(r.Dir)}
	}
	var out []string
	for _, p := range at {
		if rel, err := filepath.Rel(home, p); err != nil || !filepath.IsLocal(rel) {
			out = append(out, p)
		}
	}
	return out
}

// Is says whether r is the call that o was: whether whoever agreed to o has
// agreed to r. Not what is said about it, but what will run. One that is Free by now is, if it is
// still the same command: they may have said yes from now on, to whatever a script has in it.
func (r Request) Is(o Request) bool {
	if r.Need == Free {
		r.Need = o.Need
		return r.sameWords(o)
	}
	return r.sameWords(o) && len(r.changed(o)) == 0
}

func (r Request) sameWords(o Request) bool {
	return r.Need == o.Need && r.Kind == o.Kind && r.Tool == o.Tool && r.Text == o.Text && r.Dir == o.Dir && r.Shell == o.Shell &&
		r.Login == o.Login && r.TTY == o.TTY && r.Into == o.Into && slices.Equal(r.Paths, o.Paths)
}

// changed are the files that r runs and that are not what o ran, and those it
// does not run any more.
func (r Request) changed(o Request) []string {
	was := map[string]string{}
	for _, f := range o.Runs {
		was[f.Path] = f.Sum
	}
	var paths []string
	for _, f := range r.Runs {
		if was[f.Path] != f.Sum {
			paths = append(paths, f.Path)
		}
		delete(was, f.Path)
	}
	for _, f := range o.Runs {
		if _, gone := was[f.Path]; gone {
			paths = append(paths, f.Path)
		}
	}
	return paths
}

// Since is r, asked about because o, which was agreed to, is not r any more: if
// that is for the files it runs alone, they are r.Changed.
func (r Request) Since(o Request) Request {
	if r.sameWords(o) {
		r.Changed = r.changed(o)
	}
	return r
}

// Keys are what an answer "from now on" is remembered under, and what a later
// call has to have all of; none: nothing is remembered, every call is asked
// for.
//
// A command is the same if it is written the same (but for the space around
// it), in the same directory, with the same shell, and the program it names is
// the same file, to the byte: whoever agreed to "sh fix.sh" agreed to what
// fix.sh said then. A patch has a key for each file: who lets the model change
// two files lets it change either. Codex's keys are these, without the
// programs (core/src/tools/approvals.rs, cache_keys).
func (r Request) Keys() []string {
	if r.Once || r.Unclear {
		return nil
	}
	key := func(parts any) string {
		b, _ := json.Marshal(parts) // strings and bools: it cannot fail
		return string(b)
	}
	if r.Kind == Patch {
		var ks []string
		for _, p := range r.Paths {
			k := []string{string(Patch), p}
			for _, v := range r.Beyond {
				if v.Path == p { // who said yes before it was so has not said yes to this
					k = append(k, v.Because())
				}
			}
			ks = append(ks, key(k))
		}
		return ks
	}
	what := r.Same
	if what == "" {
		what = strings.TrimSpace(r.Text)
	}
	type program struct{ Path, Sum string }
	ps := []program{}
	for _, f := range r.Runs {
		ps = append(ps, program{f.Path, f.Sum})
	}
	return []string{key(struct {
		Kind             Kind
		Tool, What       string
		Dir, Shell, Into string
		Login, TTY       bool
		Runs             []program
	}{r.Kind, r.Tool, what, r.Dir, r.Shell, r.Into, r.Login, r.TTY, ps})}
}

// Decision is what was decided, in Codex's words (ReviewDecision).
type Decision string

const (
	// Approved: this once.
	Approved Decision = "approved"
	// ApprovedForSession: and whatever has the same Keys, while this session
	// is open.
	ApprovedForSession Decision = "approved_for_session"
	// ApprovedFromNowOn: and whatever begins as Request.Keep says, in this session and in those
	// to come. It is kept in a file, where the user can read it, and take it out. Which rules
	// that are, the answer does not say: they are those the user was shown, and no others.
	// Codex's approved_execpolicy_amendment has one with it. Lesson 116.
	ApprovedFromNowOn Decision = "approved_from_now_on"
	// Denied: it does not run, and the turn goes on.
	Denied Decision = "denied"
	// Abort: it does not run, and the turn stops: the user has something to
	// say.
	Abort Decision = "abort"
)

// Allows says whether the call may run. What is no decision allows nothing.
func (d Decision) Allows() bool {
	return d == Approved || d == ApprovedForSession || d == ApprovedFromNowOn
}

// By is who decided.
type By string

const (
	ByUser    By = "user"    // whoever was asked, now
	BySession By = "session" // the user, before: ApprovedForSession
	ByPolicy  By = "policy"  // the approval policy is never
	ByNobody  By = "nobody"  // there is nobody to ask
	ByTimeout By = "timeout" // nobody answered in time
	ByStop    By = "stop"    // the turn was stopped before anybody did
	// ByReadOnly: nobody had to, for it only looks (Lesson 111).
	ByReadOnly By = "read_only"
	// ByRule: a rule of the user's did, before, or of whoever looks after the machine
	// (Lesson 115).
	ByRule By = "rule"
	// ByPermissions: the permissions do not let it, and nobody is asked: they could not say otherwise, or nobody is
	// asked about anything (Lesson 118).
	ByPermissions By = "permissions"
)

// Answer is what came of a Request.
type Answer struct {
	Decision Decision `json:"decision"`
	// Note is what the user says to it, for the model: "leave dist alone".
	Note string `json:"note,omitempty"`
	By   By     `json:"by,omitempty"` // the session sets it: who answers does not say who they are
	// Kept is where the rules are kept now, if Decision is ApprovedFromNowOn: a file, as a rule.
	// The session sets it too.
	Kept string `json:"kept,omitempty"`
	// After is how long the call waited for it.
	After time.Duration `json:"-"`
}

// Let is ctx for the call that r is about, which runs now: the tool that runs it sees what
// was decided about, as it was then (Lesson 112).
func Let(ctx context.Context, r Request) context.Context { return context.WithValue(ctx, letKey{}, r) }

// Of is what Let put in ctx; the zero Request: nobody decided anything.
func Of(ctx context.Context) Request {
	r, _ := ctx.Value(letKey{}).(Request)
	return r
}

type letKey struct{}
