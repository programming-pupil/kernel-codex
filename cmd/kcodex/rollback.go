package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/state"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 46: kcodex sessions rollback drops the last turns of a session
// kept in the kcodex home (threadstore's Rollback); exec resume goes on
// from what is left. Codex has it in its TUI, as Esc Esc and Enter on a
// message of yours, which reverts the thread to before that turn
// (thread/revert) and puts your message back in the box to edit; and in
// its app-server, for any client. codex exec has none.

// runSessionsRollback runs "kcodex sessions rollback".
func runSessionsRollback(store *threadstore.Local, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sessions rollback", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, sessionsUsage) }
	turns := fs.Int("turns", 0, "drop the last `N` turns (1 if neither -turns nor -before)")
	before := fs.String("before", "", "drop turn `TURN` and every turn after it")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	if *turns == 0 && *before == "" {
		*turns = 1
	}
	if *turns < 0 || *turns > 0 && *before != "" {
		fmt.Fprintln(stderr, "kcodex: sessions rollback: -turns N, a number above 0, or -before TURN: not both")
		return 2
	}
	target := fs.Arg(0)
	id, name := target, ""
	if !ids.Valid(target) {
		found, title, err := resolveSession(store, target, []bool{false})
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		if found == "" {
			fmt.Fprintf(stderr, "kcodex: No active session found matching '%s'.\n", target)
			return 1
		}
		id, name = found, title
	}
	// What it drops, to say so: the turns from the cut on, as kept now.
	p := threadstore.RollbackParams{ID: id, Turns: *turns, Before: *before}
	saved, err := store.Load(id)
	var cut int
	if err == nil {
		cut, err = threadstore.RollbackCut(saved.Lines, p)
	}
	if err == nil {
		_, err = store.Rollback(p)
	}
	if errors.Is(err, threadstore.ErrNotFound) {
		fmt.Fprintf(stderr, "kcodex: No active session found matching '%s'.\n", target)
		return 1
	}
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	label := id
	if name != "" {
		label = fmt.Sprintf("%s (%s)", name, id)
	}
	starts := threadstore.TurnStarts(saved.Lines)
	var dropped []string
	for i, t := range starts {
		if t.At < cut {
			continue
		}
		end := len(saved.Lines)
		if i+1 < len(starts) {
			end = starts[i+1].At
		}
		dropped = append(dropped, fmt.Sprintf("  turn %s  %s", t.ID, state.RowOf(saved.Lines[t.At:end]).Title))
	}
	fmt.Fprintf(stdout, "Rolled back session %s: dropped %d of its %d turns.\n", label, len(dropped), len(starts))
	for _, d := range dropped {
		fmt.Fprintln(stdout, d)
	}
	fmt.Fprintln(stdout, "What they did to your files stays done.")
	return 0
}
