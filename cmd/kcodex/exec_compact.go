package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/programming-pupil/kernel-codex/engine"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 95: kcodex exec compact makes the conversation of a session short
// (kcodex.Session.Compact), and ends. It is exec resume with another turn: the
// session is found, held and set up as there, tools and all, for the request is
// to start as the session's others did. Codex has /compact in its TUI, and
// nothing in codex exec.

// mayCompact says what stands in the way of making saved's conversation short:
// there is no session, or one with a turn suspended, in the middle of its work,
// which would never be done then. What is lost by it that somebody may count on
// gets a warning on stderr.
func mayCompact(sessionsDir string, saved *rollout.Saved, stderr io.Writer) error {
	if saved == nil {
		return errors.New("exec compact: -last: no session ran here (-all: anywhere)")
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
		return fmt.Errorf("exec compact: turn %s is suspended: kcodex exec resume %s goes on with it; after that", n.TurnID, saved.Meta.ID)
	}
	if n := len(kc.OpenQuestions(saved)); n > 0 {
		fmt.Fprintf(stderr, "kcodex: warning: the session has %s not answered: once the conversation is short, kcodex does not ask again\n", plural(n, "question"))
	}
	return nil
}

// noSummary says that a reply was none, and what is done about it.
func noSummary(ev engine.NoSummary) string {
	s := "no summary: " + ev.Why
	if ev.Again {
		s += "; asking again"
	}
	return s
}

// compacted says what became of the conversation, and what the model knows of it
// from here on: the summary, all of it, for what is missing in it is gone.
func (p *execPrinter) compacted(ev engine.Compacted) {
	fmt.Fprintf(p.w, "%s about %s tokens → about %s\n", p.style("context compacted:", bold),
		thousands(int(ev.Before.Total())), thousands(int(ev.After.Total())))
	said := plural(ev.Said, "message") + " of yours kept word for word"
	if ev.Left > 0 {
		said += fmt.Sprintf(", %d older not", ev.Left)
	}
	fmt.Fprintln(p.w, p.style(said, dim))
	fmt.Fprintf(p.w, "%s\n%s\n", p.style("summary", italic, magenta), harmless(strings.TrimSpace(ev.Summary)))
}
