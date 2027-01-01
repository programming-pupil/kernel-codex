package session

import (
	"cmp"
	"fmt"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/remember"
)

// Lesson 116: the user says yes from now on, and not to this command alone. What begins as it
// does, they have read in the question (approval.Request.Keep); the answer cannot say more than
// that. It is kept first, and then it counts: what could not be written down was no yes from now
// on, for the next session would ask again.

// notTheirs is why what has words in it that the user never said is not to be had from now on. They
// may have good reason to let it run once. Once they have said it themselves, it is theirs.
const notTheirs = "some of it you never said yourself"

// keep has the rules kept that a, the user's answer to r, says yes to, and says where. If that
// cannot be done, it is a yes to this once, and a Warning says so: the command was agreed to,
// whatever became of the file. So does Codex (core/src/session/handlers.rs).
func (tc *turnContext) keep(a approval.Answer, r approval.Request, callID string) approval.Answer {
	words := make([][]string, len(r.Keep))
	for i, k := range r.Keep {
		words[i] = k.Words
	}
	place, err := tc.cfg.Remember.Keep(words, remember.From{Session: tc.sessionID, Call: callID})
	if err != nil {
		tc.emit(TurnEvent{engine.Warning{Message: fmt.Sprintf("your yes counts for this once only, for it could not be kept: %v", err)}})
		a.Decision = approval.Approved
		return a
	}
	a.Kept = place
	return a
}

func (c *Config) keeps() *remember.Table { return cmp.Or(c.Keeps, remember.Known) }

// keptBy are the rules by which r runs, a command that stood in line while the user said yes from
// now on to one before it; nil: it does not. r.Keep are all the rules it wants for.
func (tc *turnContext) keptBy(r approval.Request) (hits []execpolicy.Hit) {
	if len(r.Keep) == 0 {
		return nil
	}
	rules, table := tc.cfg.Remember.Rules(), tc.cfg.keeps()
	for _, k := range r.Keep {
		h, ok := table.Allowed(rules, k.Words, remember.Line(k.Words))
		if !ok {
			return nil
		}
		hits = append(hits, h)
	}
	return hits
}
