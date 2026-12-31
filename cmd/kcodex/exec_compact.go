package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/engine"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 95: kcodex exec compact makes the conversation of a session short
// (kcodex.Session.Compact), and ends. It is exec resume with another turn: the
// session is found, held and set up as there, tools and all, for the request is
// to start as the session's others did. Codex has /compact in its TUI, and
// nothing in codex exec.

// nothingOpen says what stands in the way of cmd, which does something with the whole of
// saved's conversation: there is no session, or one with a turn suspended, in the middle of
// its work, which would never be done then.
func nothingOpen(cmd, sessionsDir string, saved *rollout.Saved) error {
	if saved == nil {
		return errors.New(cmd + ": -last: no session ran here (-all: anywhere)")
	}
	dir := rollout.SuspendedDir(sessionsDir)
	n, ok, err := rollout.TakeSuspended(dir, saved.Meta.ID)
	if err != nil {
		return err
	}
	if ok && n.TurnID == kc.OpenTurn(saved) {
		if err := rollout.SaveSuspended(dir, n); err != nil { // for exec resume
			return err
		}
		return fmt.Errorf("%s: turn %s is suspended: kcodex exec resume %s goes on with it; after that", cmd, n.TurnID, saved.Meta.ID)
	}
	return nil
}

// compacting says that the conversation is made short now, and why: there is nothing
// else to see for some seconds. Lesson 96.
func compacting(ev engine.Compacting) string {
	if ev.Unopened != nil { // Lesson 103
		return reopening(ev)
	}
	all := thousands(int(ev.Size.Total()))
	s := fmt.Sprintf("the conversation has about %s tokens", all)
	if ev.Counted != ev.Size.Total() {
		s = fmt.Sprintf("about %s tokens came to the conversation since it was last made short (%s in all)", thousands(int(ev.Counted)), all)
	}
	switch {
	case ev.Refused != nil: // Lesson 97: the line had nothing to say
		s += ", which the server found too long"
	case ev.Line > 0:
		s += fmt.Sprintf(", and the line is at %s", thousands(int(ev.Line)))
	}
	if s += ": making it short"; ev.Ahead { // Lesson 104
		s = strings.TrimSuffix(s, "making it short") + "waiting for the summary that is being written already"
	}
	switch ev.Phase {
	case engine.BeforeTurn:
		s += " before the turn starts"
	case engine.WithinTurn:
		s += ", then the turn goes on"
	case engine.AfterTurn:
		s += " for the next turn; this one is done"
	}
	switch ev.Why { // Lesson 98
	case engine.SmallerWindow:
		s += fmt.Sprintf(". %s sums it up: it answered last, and takes more", ev.By)
	case engine.TookLess:
		s += fmt.Sprintf(". %s sums it up: it answered last, and has read all of it", ev.By)
	}
	return s
}

// reopening says that a part of the conversation cannot be opened, what is done about it,
// and what it takes. The user has changed something, the model, the provider, a key, and is
// to see what came of it; and it costs more than the conversation has looked like so far.
// Lesson 103.
func reopening(ev engine.Compacting) string {
	un := ev.Unopened
	s := "a part of the conversation cannot be opened: the server made it short"
	if un.Model != "" {
		s += " with " + un.Model
	}
	if un.Said != nil {
		s += fmt.Sprintf(", and says (%v)", un.Said)
	} else {
		s += ", for models of its kind"
	}
	s += ". Making it short again"
	switch ev.Phase {
	case engine.BeforeTurn:
		s += " before the turn starts"
	case engine.WithinTurn:
		s += ", then the turn goes on"
	}
	if ev.By != "" {
		s += ": " + ev.By + " sums it up"
	}
	if ev.From != engine.FromHistory {
		s += fmt.Sprintf(", from %s: about %s tokens, read as new", writtenOf(ev.From), thousands(int(ev.Reads)))
	} else {
		s += ", from what the server made of it"
	}
	return s
}

// writtenOf says what a summary is written of.
func writtenOf(of engine.Source) string {
	switch of {
	case engine.FromSaid:
		return "all that was said, which the session's file has"
	case engine.FromSummary:
		return "the last summary and all that was said since, which the session's file has"
	case engine.FromNewWindow: // Lesson 107
		return "all that was said since the last new context window, which the session's file has"
	}
	return "the conversation as it is"
}

// compactingAhead says that a summary is begun, though the user need not do anything about it,
// nor wait: it is one more request, and the longest so far. Lesson 104.
func compactingAhead(ev engine.CompactingAhead) string {
	return fmt.Sprintf("the conversation has about %s tokens: a summary of it is being written meanwhile, for when it gets too long", thousands(int(ev.Size.Total())))
}

// aheadDropped says that nothing came of it, and that this does no harm. Lesson 104.
func aheadDropped(ev engine.AheadDropped) string {
	s := "no summary was written meanwhile"
	switch {
	case ev.Overtaken:
		return "the summary that was begun meanwhile is not needed any more: the conversation was made short without it"
	case ev.Written:
		s = "the summary that was written meanwhile is of no use"
	}
	return fmt.Sprintf("%s (%v): the conversation is as it was, and is made short when it has to be", s, ev.Err)
}

// writtenAhead says that the summary was not waited for, or how long, and what it does not
// speak of. Lesson 104.
func writtenAhead(a engine.Ahead) string {
	s := "written meanwhile"
	if a.By != "" {
		s += " by " + a.By
	}
	s += ", in " + duration(a.Took)
	if a.Waited >= time.Second {
		s += ", of which you waited " + duration(a.Waited)
	}
	if a.Kept > 0 {
		s += fmt.Sprintf("; what came since stays as it is (%s)", plural(a.Kept, "item"))
	}
	return s
}

// thoughtsLeftOut says that the model goes on without what was thought before. Lesson 103.
func thoughtsLeftOut(ev engine.ThoughtsLeftOut) string {
	s := fmt.Sprintf("the server cannot open what the model thought before (%v): asked again without that, %s. What was said and done is all there",
		ev.Err, plural(ev.N, "item"))
	if ev.All {
		s += ". It is the second time in this turn: the session sends none from now on"
	}
	return s
}

// handedOn says who sums the conversation up in the end, and why not the other. Lesson 98.
func handedOn(ev engine.HandedOn) string {
	of := "as much of it as fits"
	if ev.Of != engine.FromHistory { // Lesson 103
		of = writtenOf(ev.Of) + ", as much as fits"
	} else if ev.Sealed {
		of = "what the server made of it"
	}
	return fmt.Sprintf("%s cannot sum it up (%v): %s does, from %s", ev.From, ev.Err, ev.To, of)
}

// summaryCut says what the request for the summary does without: the summary may know less
// for it, and nobody else is going to say why. Lesson 97.
func summaryCut(ev engine.SummaryCut) string {
	s := "all of it does not fit the window, not even for the summary: it"
	if ev.Refused != nil { // that one, or the turn's before it
		s = "too long for the server: the request for the summary"
	}
	return fmt.Sprintf("%s goes with about %s tokens, without %s. The session keeps all of it", s, thousands(int(ev.Size)), ev.Left)
}

// noSummary says that a reply was none, and what is done about it.
func noSummary(ev engine.NoSummary) string {
	s := "no summary: " + ev.Why
	if ev.Again {
		s += "; asking again"
	}
	return s
}

// notByServer says why the server does not make the conversation short, and who does.
// Lesson 102.
func notByServer(ev engine.NotByServer) string {
	why := strings.TrimSuffix(ev.Err.Error(), ".") // servers end what they say with one, kcodex does not
	s := fmt.Sprintf("not made short by the server: %s. The model writes a summary instead", why)
	if ev.Never {
		s += "; the server is not asked again in this session"
	}
	return s
}

// compacted says what became of the conversation, and what the model knows of it
// from here on: the summary, all of it, for what is missing in it is gone. One nobody
// asked for has its first lines here, and the rest in the session's file (Lesson 96).
func (p *execPrinter) compacted(ev engine.Compacted) {
	what := "context compacted:"
	if ev.New != nil { // Lesson 107
		what = "new context window, and no summary:"
	}
	fmt.Fprintf(p.w, "%s about %s tokens → about %s\n", p.style(what, bold),
		thousands(int(ev.Before.Total())), thousands(int(ev.After.Total())))
	if ev.New != nil {
		fmt.Fprintln(p.w, p.style(leftBehind(*ev.New, !p.ephemeral), yellow))
	}
	said := plural(ev.Said, "message") + " of yours kept word for word"
	if ev.New != nil {
		switch n := ev.New.Answers; n {
		case 0:
		case 1:
			said += ", and the last answer you got"
		default:
			said += fmt.Sprintf(", and the last %d answers you got", n)
		}
	}
	if ev.Left > 0 {
		said += fmt.Sprintf(", %d older not", ev.Left)
	}
	fmt.Fprintln(p.w, p.style(said, dim))
	if ev.Ahead != nil {
		fmt.Fprintln(p.w, p.style(writtenAhead(*ev.Ahead), dim))
	}
	if ev.Going != nil {
		fmt.Fprintln(p.w, p.style(goingOn(*ev.Going), dim))
	}
	if ev.Still != nil {
		for _, line := range stillHas(*ev.Still) {
			fmt.Fprintln(p.w, p.style(line, dim))
		}
	}
	if ev.Of != engine.FromHistory { // Lesson 103
		fmt.Fprintln(p.w, p.style("written of "+writtenOf(ev.Of)+": every model can read it", dim))
	}
	if by := ev.New; by != nil { // Lesson 107
		if note := harmless(strings.TrimSpace(by.Note)); note != "" {
			fmt.Fprintln(p.w, p.style("its note to itself", italic, magenta))
			fmt.Fprintln(p.w, p.style(clip(note, 1_000), dim))
		}
		return
	}
	if by := ev.Sealed; by != nil { // Lesson 102
		who := "only the server can read them, for " + by.Model
		if by.CompHash != "" {
			who += " and models of its kind"
		}
		fmt.Fprintln(p.w, p.style("no summary", italic, magenta))
		fmt.Fprintln(p.w, p.style(fmt.Sprintf("the server made it short: %s characters, and %s. The session's file keeps all that was said", thousands(by.Chars), who), dim))
		return
	}
	summary := harmless(strings.TrimSpace(ev.Summary))
	fmt.Fprintln(p.w, p.style("summary", italic, magenta))
	if ev.Phase == engine.Asked {
		fmt.Fprintln(p.w, summary)
	} else {
		p.lines(summary, 6, dim)
	}
}

// leftBehind says who had a new context window start, and what is not in it; filed: the session has
// a file, and a rollback brings it back. If it was the model, nobody asked the user. Lesson 107.
func leftBehind(w engine.NewWindow, filed bool) string {
	s := "the model asked for it. Left behind: "
	if w.ByUser {
		s = "you started it. Left behind: "
	}
	switch w.Calls {
	case 0:
		s += "what the model said on the way"
	case 1:
		s += "1 call and what came of it"
	default:
		s += thousands(w.Calls) + " calls and what came of them"
	}
	if filed {
		s += "; the session's file still has all of it"
	}
	return s
}

// goingOn says what goes on though the conversation does not say any more how it
// began: the user may wonder whether the server is still up, and the model still knows
// of it. Lesson 99.
func goingOn(g engine.Going) string {
	var s []string
	if n := len(g.Commands); n > 0 {
		s = append(s, plural(n, "command")+" "+numbers(g.Commands))
	}
	if n := len(g.Scripts); n > 0 {
		s = append(s, plural(n, "script")+" "+numbers(g.Scripts))
	}
	if g.Stored > 0 {
		s = append(s, "stored: "+plural(g.Stored, "value"))
	}
	if g.Questions > 0 {
		s = append(s, "not answered yet: "+plural(g.Questions, "question"))
	}
	return "goes on, and the model is told of it: " + strings.Join(s, "; ")
}

// stillHas says what the model need not ask for, or look for, again: the summary, which
// is all there is to read otherwise, may have nothing of it. Lesson 100.
func stillHas(st engine.Still) (lines []string) {
	var s []string
	if n := len(st.Tools); n > 0 {
		s = append(s, plural(n, "tool")+" it found ("+strings.Join(st.Tools, ", ")+")")
	}
	if st.Brought > 0 {
		s = append(s, plural(st.Brought, "thing")+" the program told it")
	}
	if st.Outputs > 0 {
		s = append(s, "where to find "+plural(st.Outputs, "saved output"))
	}
	if st.Pictures > 0 {
		s = append(s, "where to find "+plural(st.Pictures, "picture"))
	}
	if len(s) > 0 {
		lines = append(lines, "the model still has: "+strings.Join(s, "; "))
	}
	if len(st.Lost) > 0 {
		lines = append(lines, "no room for what the program told it before: "+strings.Join(st.Lost, ", ")+". Brought again, it is told again")
	}
	return lines
}

func numbers(ids []int) string {
	return "(" + strings.Trim(strings.ReplaceAll(fmt.Sprint(ids), " ", ", "), "[]") + ")"
}
