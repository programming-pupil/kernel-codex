package rulereview

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/shellsplit"
)

// Why is what there is to say of a rule.
type Why int

const (
	// Of the first three nothing changes for any command when the rule goes. That is not
	// counted, for no list of old commands has all there are: it follows from how the door
	// judges, and a random walk tries it (TestTakeWalk).
	Stopped Why = iota + 1 // another rule forbids all that it is about, or has it asked about each time: the strictest counts
	Covered                // another one lets all of it run, and comes first
	NoSay                  // it is in the file that is kcodex's, and kcodex does not go by it: somebody wrote it there

	Gone  // it runs a script that is not there any more. Whoever puts one there under that name has it run
	Wide  // it lets more run than it is used for
	Quiet // what it is about has not come up for long
)

// Changes says whether something may be asked about that was not, when such a rule goes.
func (w Why) Changes() bool { return w > NoSay }

// How long nothing has to have come up, and in how many sessions, until a rule is Quiet. To take
// out one that was needed costs a question, which has the same yes from now on below it; to
// keep one that is not needed costs nothing until the day it does. So it need not be long.
const (
	quietDays     = 30
	quietSessions = 10
)

// goneDays is how long what a rule is about has not come up until a script that is not there is Gone: the day before
// somebody may have cleaned up what the next one builds.
const goneDays = 7

// Take is a rule that could go, and why.
type Take struct {
	*Rule
	Why Why
	By  *Rule // the other one, if it is Stopped or Covered

	// Let is how many commands it let run, in the sessions that are left, and Last when, for the last time.
	Let  int
	Last time.Time

	// File is the script that is Gone, and Looked how many folders were looked in.
	File   string
	Looked int

	// Up is when what it is about came up last, whoever let it run then; zero: in none of the sessions that are left.
	// Since then, or since the rule is there, there were Sessions more, if it is Quiet.
	Up       time.Time
	Sessions int

	// Of one that is Wide: rules that let run what it was used for, and no more than they say. And
	// what it let run besides, for which there is none: that would be asked about.
	Instead []Instead
	Besides []Instead
	Nos     []Line // what it would let run, and the user said no to
}

// Instead is a rule for some of what another let run: Words, and how often that was, the last
// time at Last. Of what there is no rule for, Words is what it begins with.
type Instead struct {
	Words []string
	Let   int
	Last  time.Time
}

// takes says of each rule that lets commands run what there is to say, if there is something. Rules that
// forbid, or have the user asked, are never among them: that nothing of the kind came up is
// what they are for.
func (v *Review) takes() (all []*Take) {
	found := map[*Rule]*Take{}
	for _, r := range v.Rules {
		if r.Decision != execpolicy.Allow && r.Scope != Saved {
			continue
		}
		t := &Take{Rule: r, Up: v.up(r)}
		t.Let, t.Last = v.let(r)
		if t.Why = v.why(t); t.Why != 0 {
			found[r] = t
		}
	}
	// One that covers another has to stay, so it is none of those above, and none that is covered
	// itself: of two that say the same, the one that is asked first stays.
	covers := func(by, r *Rule) bool {
		if by.Scope == Saved && len(by.Pattern) != len(r.Pattern) { // it lets less run than it says: make does not let make test (Table.Allowed)
			return false
		}
		if by == r || by.Decision != execpolicy.Allow || found[by] != nil || !by.reaches(r, v.Root) || !by.Covers(r.Rule) {
			return false
		}
		same := r.reaches(by, v.Root) && r.Covers(by.Rule)
		return !same || slices.Index(v.Rules, by) < slices.Index(v.Rules, r)
	}
	covered := map[*Rule]*Take{}
	for _, r := range v.Rules {
		if t := found[r]; r.Decision != execpolicy.Allow || t != nil && t.Why == Stopped {
			continue
		}
		for _, by := range v.Rules {
			if covers(by, r) && !slices.ContainsFunc(v.Rules, func(o *Rule) bool { return covers(o, by) }) {
				t := &Take{Rule: r, Why: Covered, By: by}
				t.Let, t.Last = v.let(r)
				covered[r] = t
				break
			}
		}
	}
	maps.Copy(found, covered)
	for _, r := range v.Rules {
		if t := found[r]; t != nil {
			all = append(all, t)
		}
	}
	return all
}

// why is the first of the reasons there is for t's rule to go, but for that it is Covered; 0: there is none.
func (v *Review) why(t *Take) Why {
	if t.By = v.stoppedBy(t.Rule); t.By != nil {
		return Stopped
	}
	if t.Scope == Saved && !v.says(t.Rule) {
		return NoSay
	}
	last := t.Up
	if t.Scope == Saved {
		last = later(last, t.Since)
	}
	if v.Now.Sub(last) >= goneDays*24*time.Hour {
		if t.File, t.Looked = v.gone(t.Rule); t.File != "" {
			return Gone
		}
	}
	switch {
	case v.wide(t):
		return Wide
	case v.quiet(t):
		return Quiet
	}
	return 0
}

// up is when what r is about came up last.
func (v *Review) up(r *Rule) (last time.Time) {
	for _, c := range v.commands {
		if r.about(c, v.Paths) {
			last = later(last, c.last)
		}
	}
	return last
}

// let is how many commands r let run, and when for the last time. A rule is known by its words: in which line
// of which file it stood then does not matter.
func (v *Review) let(r *Rule) (n int, last time.Time) {
	for _, l := range v.ruled(r) {
		n++
		last = later(last, l.At)
	}
	return n, last
}

// hit is a command that a rule let run.
type hit struct {
	text string
	Line
}

func (v *Review) ruled(r *Rule) (hits []hit) {
	words, all := r.String(), r.Scope == User || r.Scope == Machine
	for _, l := range v.Past.Lines {
		if !l.Ruled() || !all && !v.Here(l.Request.Home) {
			continue
		}
		for _, h := range l.Request.Rules {
			if h.Rule == words && h.Decision == execpolicy.Allow {
				hits = append(hits, hit{h.Text, l})
			}
		}
	}
	return hits
}

// most is how many choices a rule may have to be looked at.
const most = 100

// stoppedBy is a rule because of which nothing of what r is about runs without a question; nil:
// there is none. It is enough to ask about the words of r, if the other rule is sure to be about them: what
// follows them in a command does not take that back. A doubt it may: xargs sh runs who knows what, and
// xargs sh -c 'echo a' an echo.
func (v *Review) stoppedBy(r *Rule) *Rule {
	lines, ok := r.Commands(most)
	if !ok || r.AnyCase || r.Decision != execpolicy.Allow { // git is not GIT, to one that forbids git push
		return nil
	}
	var by *Rule
	stops := &execpolicy.Policy{Paths: v.Paths}
	for _, s := range v.Rules {
		if s.Decision != execpolicy.Allow && s.Scope != Saved && s.reaches(r, v.Root) {
			stops.Rules = append(stops.Rules, s.Rule)
		}
	}
	for _, args := range lines {
		hits := stops.Stops(execpolicy.Words(args))
		sure := slices.IndexFunc(hits, func(h execpolicy.Hit) bool { return h.Doubt == "" })
		if sure < 0 {
			return nil
		}
		if i := slices.IndexFunc(v.Rules, func(s *Rule) bool { return s.At() == hits[sure].At && s.String() == hits[sure].Rule }); by == nil {
			by = v.Rules[i]
		}
	}
	return by
}

// gone is the script that r runs, if it is not there in any folder that there is reason to look in: the
// project's, and those where such a command came up, or a session worked. Of one that has a choice, all of
// them have to be gone. Where such a command may have come up in a folder that nobody can know, as behind cd $APP, nothing
// is. looked is how many of the folders are there.
func (v *Review) gone(r *Rule) (file string, looked int) {
	lines, ok := r.Commands(most)
	if !ok {
		return "", 0
	}
	dirs := []string{v.Root}
	add := func(dir string) {
		if dir != "" && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	for _, c := range v.commands {
		if r.about(c, v.Paths) {
			if c.lost {
				return "", 0
			}
			for _, d := range c.dirs {
				add(d)
			}
		}
	}
	for _, s := range v.Past.Sessions {
		for _, h := range s.Homes {
			if r.Scope == User || r.Scope == Machine || v.Here(h) {
				add(h)
			}
		}
	}
	for _, args := range lines {
		f := v.Table.File(args)
		if f == "" {
			return "", 0
		}
		for _, dir := range dirs {
			at := f
			if !filepath.IsAbs(f) {
				at = filepath.Join(dir, f)
			}
			if !v.Gone(at) {
				return "", 0
			}
		}
		if file == "" {
			file = f
		}
	}
	return file, len(slices.DeleteFunc(dirs, v.Gone))
}

// says says whether r, which stands in the file that is kcodex's, lets anything run (Table.Allowed). What it
// does not let run of all that it says is no reason to take it out.
func (v *Review) says(r *Rule) bool {
	lines, ok := r.Commands(most)
	return r.Decision == execpolicy.Allow && (!ok || r.AnyCase || slices.ContainsFunc(lines, func(args []string) bool {
		cut, why := v.Table.Cut(args)
		return why == "" && len(cut.Words) == len(args)
	}))
}

// quiet says whether what t's rule is about has not come up for long, whoever let it run then. Of a rule
// that others go by too it says nothing: their sessions are not here.
func (v *Review) quiet(t *Take) bool {
	if t.Scope != User && t.Scope != Saved || t.Since.IsZero() {
		return false
	}
	since := later(t.Since, t.Up)
	sessions := v.sessions
	if t.Scope == User {
		sessions = v.Past.Sessions
	}
	for _, s := range sessions {
		if s.From.After(since) {
			t.Sessions++
		}
	}
	return v.Now.Sub(since) >= quietDays*24*time.Hour && t.Sessions >= quietSessions
}

// wide says whether t's rule, which somebody wrote, lets more run than it was used for, and the table knows
// what could stand in its place: npm, where npm test ran, and npm run build. One that is as long as
// what it was used for is not; nor is one for a program the table knows nothing of: who wrote
// that meant it.
func (v *Review) wide(t *Take) bool {
	if t.Scope == Saved || v.Table.Whole(t.Rule.Rule) {
		return false
	}
	count := func(all []Instead, words []string, h hit) []Instead {
		i := slices.IndexFunc(all, func(n Instead) bool { return slices.Equal(n.Words, words) })
		if i < 0 {
			i = len(all)
			all = append(all, Instead{Words: words})
		}
		all[i].Let++
		all[i].Last = later(all[i].Last, h.At)
		return all
	}
	known := len(t.Pattern) == 1 && !slices.ContainsFunc(t.Pattern[0], func(w string) bool { return !v.Table.Knows(w) })
	for _, h := range v.ruled(t.Rule) {
		l := shellsplit.Split(h.text)
		if l.Rest != nil || len(l.Commands) != 1 {
			return false // it ran, so it was understood then: the program has changed since
		}
		cut, why := v.Table.Cut(l.Commands[0].Args)
		switch what, unlisted := remember.Unlisted(why); {
		case why == "" && len(cut.Words) <= len(t.Pattern):
			return false
		case why == "":
			t.Instead = count(t.Instead, cut.Words, h)
		case unlisted:
			t.Besides = count(t.Besides, strings.Fields(what), h)
		default: // it is on the list, and not with that option, or not with a key in it
			t.Besides = count(t.Besides, l.Commands[0].Args, h)
		}
	}
	if len(t.Instead) == 0 && (len(t.Besides) == 0 || !known) {
		t.Besides = nil
		return false
	}
	for _, all := range [][]Instead{t.Instead, t.Besides} {
		slices.SortStableFunc(all, func(a, b Instead) int { return b.Let - a.Let })
	}
	d := v.door(v.Rules)
	for _, l := range v.here {
		if l.No() && d.runs(l.kind) && slices.ContainsFunc(d.again(l.kind).Rules, func(h execpolicy.Hit) bool { return h.At == t.At() && h.Rule == t.String() }) {
			t.Nos = append(t.Nos, l.Line)
		}
	}
	return true
}
