package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 40: kcodex exec asked to quit in the middle of a turn, by
// SIGTERM, as a service manager, a container's stop or a CI runner asks,
// suspends the turn instead of throwing it away: the turn stops where it
// is, its file says what it said then, with no end, and exec leaves a
// note of it (rollout.SaveSuspended), then exits with 75. kcodex exec
// resume, with no prompt, goes on with that turn (Recover). Ctrl+C stays
// what it was: the user stops the turn, and it is over.
//
// Codex's exec listens for Ctrl+C only (exec/src/lib.rs): SIGTERM kills
// it where it is, and the turn is lost. Codex's app-server daemon,
// asked to quit, stops taking new turns, notes the turns it stops in
// loaded-threads.json, and the next daemon goes on with them; its core
// can suspend a turn for its host to go on with (suspend_turn_and_shutdown,
// recover_turn_if_idle). kcodex exec does the host's part.

// exitSuspended is exec's exit status for a turn suspended: EX_TEMPFAIL
// of sysexits.h, a failure to try again later: run exec resume, and the
// turn goes on.
const exitSuspended = 75

// suspendOnTerm suspends the turn sess runs once SIGTERM comes; a second
// SIGTERM kills exec as usual. A turn it cannot suspend, none running or
// no file to go on from, is stopped instead, with interrupt, as Ctrl+C
// stops it. Call the func it returns once the turn's Run has returned: it
// stops listening, and says which turn was suspended, "" if none, with
// why it was not, if it was asked to and could not.
func suspendOnTerm(sess *kc.Session, interrupt func()) (done func() (string, error)) {
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	type result struct {
		turn string
		err  error
	}
	got, quit := make(chan result, 1), make(chan struct{})
	go func() {
		select {
		case <-term:
			signal.Stop(term) // the next one kills exec
			turn, err := sess.Suspend(context.Background())
			if turn == "" {
				interrupt()
			}
			got <- result{turn, err}
		case <-quit:
			got <- result{}
		}
	}()
	return func() (string, error) {
		close(quit)
		r := <-got
		signal.Stop(term)
		return r.turn, r.err
	}
}

// saveSuspended leaves the note of turn, suspended in session id, in the
// home of sessionsDir, for exec resume. The session's file is closed by
// now, its writer lock free: whoever reads the note can take it.
func saveSuspended(sessionsDir, id, turn string) error {
	return rollout.SaveSuspended(rollout.SuspendedDir(sessionsDir),
		rollout.Suspended{ThreadID: id, TurnID: turn, SuspendedAt: time.Now().UTC()})
}

// suspendedTurn is the turn exec resume goes on with, "" if none: the one
// the note of saved's session says was suspended, if it is still the one
// the file leaves open (kcodex.OpenTurn), and if no prompt was given. Any
// note there is is taken: it is for this run only. What stands in the way
// gets a warning on stderr.
func suspendedTurn(sessionsDir string, saved *rollout.Saved, prompted bool, stderr io.Writer) string {
	n, ok, err := rollout.TakeSuspended(rollout.SuspendedDir(sessionsDir), saved.Meta.ID)
	switch {
	case err != nil:
		fmt.Fprintln(stderr, "kcodex: warning:", err)
		return ""
	case !ok:
		return ""
	case n.TurnID != kc.OpenTurn(saved):
		fmt.Fprintf(stderr, "kcodex: warning: turn %s was suspended, but the session has gone on since: it cannot go on\n", n.TurnID)
		return ""
	case prompted:
		fmt.Fprintf(stderr, "kcodex: warning: turn %s was suspended: the prompt starts a new turn instead, and it stays unfinished\n", n.TurnID)
		return ""
	}
	return n.TurnID
}
