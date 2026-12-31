package session

import (
	"context"
	"errors"
	"fmt"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 103: what the server made of the conversation cannot be opened, and what it was
// made of is in the session's file, line for line: a file only grows. This reads it again.
//
// OpenAI says to do that ("use the original conversation history to create a new compaction
// with the selected model", in the guide to error codes), and Codex does not: it has the lines
// in its file as well, and as it resumes a session it goes on from the last compaction,
// whoever made it (core/src/session/rollout_reconstruction.rs).

// original is the conversation as it was said, but for what the server made of it.
type original struct {
	items []codexapi.Item // a call without its output is answered, as Restore has it
	// dropped is how many of the user's messages are not in it (Session.dropped).
	dropped int
	// began is where in items the turn began that asked for it; -1: it did not begin here.
	began int
	// summed: it does not start where the conversation did, but at a summary, the last there
	// was: what is before that, everybody who has read the conversation since has read so.
	summed bool
}

// Why there is no original to go back to.
var (
	errNoFile   = errors.New("the session has no file")
	errNotAsNow = errors.New("the session's file does not say the same as the session")
	errNotThere = errors.New("the session's file does not have what was said before")
)

// original reads the session's file, for turn, by its id.
//
// The file is what the session goes on from when it is resumed. So it is read the same way,
// with one thing left out: a line that says that what the server made took the place of all
// that was there. Whatever else such a line brought along, the user's messages, what the
// model was told of how things are, was there before, or is told anew.
//
// A summary did take the place of what was before it. It is where the original starts: anyone
// can read it, and to go back further would be to read again what it was written to save the
// reading of. Of a conversation that had been made short twice, the summary with what came
// after was as good to go by as all of it, at a third of the price (gpt-6-luna, 2026-12-31).
//
// An old output that was made short (Lesson 101) stays so: all of it is in a file, and the
// short one says which.
func (s *Session) original(turn string, p *permit) (original, error) {
	if s.rec == nil {
		return original{}, errNoFile
	}
	has, err := 0, context.Canceled // the turn was left behind
	p.do(func() {
		has, err = s.history.Len(), s.rec.Flush() // the disk was full, say: then the last lines wait
	})
	if err != nil {
		return original{}, err
	}
	saved, err := s.reread()
	if err != nil {
		return original{}, err
	}
	// It is read once as it is: does the file have the session? It should, and if somebody
	// wrote in it, or a line was lost, the user is not to go on with another conversation.
	if now := restore(saved, "", false); len(now.items) != has {
		return original{}, errNotAsNow
	}
	return originalIn(saved, turn)
}

// reread is what is kept of the session, read back: by the store that keeps it, or, if that
// does not have it, or there is none, from its file.
func (s *Session) reread() (saved *rollout.Saved, err error) {
	err = errNoFile
	if f := s.cfg.Load().Reread; f != nil {
		saved, err = f(s.id)
	}
	if path := s.rec.Path(); err != nil && path != "" {
		return rollout.Load(path)
	}
	return saved, err
}

// originalIn is the original in saved.
func originalIn(saved *rollout.Saved, turn string) (original, error) {
	r := restore(saved, turn, true)
	switch {
	case !r.back: // the server made nothing of it, or not by a line of this file
		return original{}, fmt.Errorf("%w: it does not say where it was made short", errNotThere)
	case r.gap:
		return original{}, errNotThere
	}
	return original{items: r.items, dropped: r.dropped, began: r.began, summed: r.window > 0}, nil
}

// skip takes note, in a restore of the original, of a line that has what the server made, c,
// in the place of items; the line is not gone by. seen is how often the conversation was made
// short before it, as the file has it.
//
// If the line counts more than the file has, or there is nothing before it that anybody said,
// then the beginning is not there: somebody cut it off, or it was never in this file.
func (r *Restored) skip(items []codexapi.Item, c rollout.Compacted, seen int64) {
	r.back = true
	if c.Window > 0 && c.Window != seen+1 || r.window == 0 && !compact.Worth(items) {
		r.gap = true
	}
}

// index is where i of items is in r.items, which has more: the answers to calls that had
// none, each right after its call.
func (r *Restored) index(items []codexapi.Item, answered map[string]bool, i int) int {
	n := i
	for _, it := range items[:min(max(i, 0), len(items))] {
		if it.IsToolCall() && !answered[it.CallID] {
			n++
		}
	}
	return n
}
