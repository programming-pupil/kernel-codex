package session

import (
	"fmt"

	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 97: the server finds a request of a turn too long. kcodex looks before each
// (makeRoom), but a guess can be short, a window smaller than the catalog says, a body too
// large in bytes for a proxy in between.
//
// Codex ends the turn with the error then, and notes that the window is full: the next
// turn compacts before it starts (core/src/session/turn.rs, openai/codex#7808). The user
// has to say "go on". Only its reviewer, which has nobody to say so, compacts and tries
// again, once. Claude Code and opencode do that in any turn; and so does kcodex.

// rejection is a request that the server found too long.
type rejection struct {
	err  error // its words
	long model.TooLong
	size int64 // how big the request was, as kcodex counts
}

// refused takes note that the server found the turn's last request too long, with err. nil:
// makeRoom is to make the conversation short, or to stop the turn if that was just done and
// was no help. An error ends the turn here: it is off to make it short unasked.
func (tc *turnContext) refused(err error) error {
	if tc.cfg.AutoCompact.Off {
		return fmt.Errorf("%w (make the conversation short, or turn auto_compaction on, and go on)", err)
	}
	long, _ := model.AsTooLong(err)
	tc.short.refused = &rejection{err, long, tc.size(tc.cfg.model(), nil).Total()}
	return nil
}

// keeps is how many tokens of the user's words stay beside a summary, for m to go on with.
// It is a part of what m takes: and if its server has just refused a request, that is less
// than the catalog has it, whoever writes the summary.
func (tc *turnContext) keeps(m models.Info) int64 {
	window := m.UsableContextWindow()
	for _, r := range []*rejection{tc.short.refused, tc.short.unproven} {
		if r == nil {
			continue
		}
		if n := atMost(r.size, r.long); n > 0 && (window <= 0 || n < window) {
			window = n
		}
	}
	return compact.Room(window)
}

// proven takes note that the turn's model took a request: if it refused a longer one
// before, and another summed that up, now it is known how much it takes (Lesson 97).
func (tc *turnContext) proven() {
	r := tc.short.unproven
	if r == nil {
		return
	}
	tc.short.unproven = nil
	tc.cfg.windows.refused(tc.cfg.Engine.ModelName, r.size, r.long)
	tc.tellWindow()
}

// stop is the error for a turn that cannot go on, with what takes the room in the request:
// parts, the largest first.
func (r *rejection) stop(parts []Part) error {
	if r.long.Bytes || len(parts) == 0 {
		return fmt.Errorf("the server finds the request too long, and to make the conversation short does not help: %w", r.err)
	}
	return fmt.Errorf("the server finds the request too long, and to make the conversation short does not help. What takes the room, about: %s. %s. The server said: %w", partsText(parts), advice[parts[0].What], r.err)
}
