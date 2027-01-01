package tools

import (
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/shellsplit"
)

// Lesson 117: the user goes through their rules, and wants to know what each change would have
// done: which of the questions they had would not have come, and what would have run that they
// said no to. For that an old command is judged once more, by other rules, at the same door as
// when it came: a second door next to it would say something else one day.

// Again is r, a command that somebody decided about before, as it would be decided by the rules that t has
// now: whether it is asked about, by which rules it runs, and what a yes from now on would keep.
// Nothing runs, and nothing is looked up: what package readonly said of its commands is in r, for the
// files it looked at may not be there any more.
//
// It is about the rules alone, and only for a command that somebody, or some rule, decided about, and
// not for one that only looked. Of one that a rule forbade nobody looked what it is made of: it may
// be said to be asked about, and only look. Of what r is besides, Runs and Reason for two, nothing comes back.
func (t Turn) Again(r approval.Request) approval.Request {
	t.Cwd = r.Home
	now, parts := t.ruled(r)
	if now.Need != approval.Must {
		return now
	}
	now.Own = t.ownIn(r.Text, r.Dir)
	now.Once = now.Once || len(now.Own) > 0
	now.Keep, now.NoKeep = t.keep(now, parts)
	return now
}

// Lets is Again, for who wants to know only whether r would run and nobody be asked.
func (t Turn) Lets(r approval.Request) bool {
	t.Cwd = r.Home
	now, _ := t.ruled(r)
	return now.Need == approval.Free
}

// ruled is what the rules say of r, and what readonly said of its commands.
func (t Turn) ruled(r approval.Request) (now approval.Request, parts []readonly.Part) {
	parts = asJudged(r)
	now = approval.Request{Need: approval.Must, Kind: r.Kind, Tool: r.Tool, Text: r.Text, Dir: r.Dir, Home: r.Home, Shell: r.Shell, Login: r.Login, TTY: r.TTY}
	now.Rules = t.Rules.Stops(r.Text)
	if no, ok := forbidden(now.Rules); ok {
		now.Need, now.Rules = approval.Forbidden, no.Rules
		return now, parts
	}
	now.Once = len(now.Rules) > 0
	if !now.Once && len(parts) > 0 && readonly.Free(parts) {
		now.Need = approval.Free
		return now, parts
	}
	if r.Shell == t.Shell.User.Path {
		hits, left := t.allowed(r.Text, r.Dir, parts)
		if hits != nil && !now.Once {
			now.Need, now.Rules = approval.Free, hits
			return now, parts
		}
		now.Parts = left
	}
	return now, parts
}

// OtherShell says whether r was for another shell than the user's: the model may name one. What the
// user has rules for, runs in theirs.
func OtherShell(r approval.Request) bool { return strings.HasSuffix(r.NoKeep, notTheirShell) }

// asJudged is what readonly said of the commands of r, as it was before the rules of then changed
// it (allowed). Of a command that ran by a rule it is not written down, and need not be: each of
// its commands had a rule, or only looked.
func asJudged(r approval.Request) []readonly.Part {
	const ruled = "a rule let it run"
	lets := func(h execpolicy.Hit) bool { return h.Decision == execpolicy.Allow }
	if r.Parts == nil {
		l := shellsplit.Split(r.Text)
		if l.Rest != nil || !slices.ContainsFunc(r.Rules, lets) { // one that was forbidden, nobody looked at
			return nil
		}
		parts := make([]readonly.Part, len(l.Commands))
		for i, c := range l.Commands {
			parts[i].Text = c.Text
			if slices.ContainsFunc(r.Rules, func(h execpolicy.Hit) bool { return h.Text == c.Text && lets(h) }) {
				parts[i].Why = ruled
			}
		}
		return parts
	}
	parts := slices.Clone(r.Parts)
	for i, p := range parts {
		switch {
		case p.Why == notAsItWas:
			parts[i].Why = ""
		case p.Why == "" && p.Rule != "":
			parts[i].Why, parts[i].Rule = ruled, ""
		}
	}
	return parts
}
