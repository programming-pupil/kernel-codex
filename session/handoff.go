package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/handoff"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 109: the session writes down what another one needs, that the user opens for the next
// job (package handoff). It is a turn, as making the conversation short is, and it goes the
// same way up to the text: the request is the conversation's next one, so the server has it in
// its cache; it is made to fit; if the model has been changed, the one that answered last may
// have to write it, or it is written of what the session's file has.
//
// There the likeness ends. Nothing takes the place of anything. The conversation is after it
// what it was before, item for item, whether it came to something or not: the user may go on
// here, hand off once more for another job, or never open the other one.

const kindHandoff taskKind = "handoff"

// apart says whether the task is no part of the conversation: it asks the model something
// about it, and nothing is said in it. Stopped, it leaves no word of that behind.
func (k taskKind) apart() bool { return k == kindCompact || k == kindHandoff }

var (
	// ErrNothingToHandOff: nothing was said or done in the session yet. A new one is as good.
	ErrNothingToHandOff = errors.New("nothing was said yet that another session could need")
	// ErrNoJob: to pick what is needed, one has to know what for.
	ErrNoJob = errors.New("a hand-off is for a job: say what is to be done next")
)

const notHandedOff = "nothing was handed off, and the conversation is as it was: %w"

// StartHandoff starts a turn that writes down what another session needs to do job, in the
// user's words, if no turn is running, and answers as StartTurn does. engine.HandedOff has it;
// a TurnComplete with an error says that there is none.
func (s *Session) StartHandoff(ctx context.Context, job string) (TurnStart, error) {
	if job = strings.TrimSpace(job); job == "" {
		return TurnStart{}, ErrNoJob
	}
	return s.submitInputAs(ctx, s.nextID(), &turnInput{mode: ifIdle, task: handoffTask{job: job}})
}

type handoffTask struct{ job string }

func (handoffTask) kind() taskKind { return kindHandoff }

func (t handoffTask) run(ctx context.Context, tc *turnContext, _ string) (engine.Result, error) {
	b, n, err := t.write(ctx, tc)
	if err != nil {
		return engine.Result{Requests: n}, fmt.Errorf(notHandedOff, err)
	}
	tc.emit(TurnEvent{engine.HandedOff{Brief: b}})
	return engine.Result{Requests: n}, nil
}

// write returns how many requests it sent, too.
func (t handoffTask) write(ctx context.Context, tc *turnContext) (_ *handoff.Brief, sent int, _ error) {
	from, said := tc.whatWasDone()
	before := 0 // that was not said here
	if b := tc.cfg.HandedOff; b != nil {
		before = len(b.Said)
	}
	if len(said) == before && !compact.Worth(tc.history.ForPrompt()) {
		return nil, 0, ErrNothingToHandOff
	}
	if w := tc.warm; w != nil { // as before a summary
		tc.warm = nil
		if err := w.wait(ctx, tc.cfg.prewarmWait()); err != nil {
			return nil, 0, err
		}
		tc.last.warmed(w)
	}
	m := tc.cfg.model()
	program, err := tc.cfg.Access.For(m)
	if err != nil {
		return nil, 0, err
	}
	tc.asks = program
	tc.req = tc.tools(tc.history.ForPrompt()) // for the size
	tc.moved(tc.req.now)
	how := shortening{notes: &compact.Notes{Kind: fragment.HandoffPrompt, Prompt: handoff.Prompt(t.job, said),
		Lacks: func(text string) string {
			_, lacks := handoff.Read(text, len(said))
			return lacks
		}}}
	// What they said last may have no answer: they stopped the turn, and want something else.
	// Asked with that at the end, the model answers it (compact.Settled). It is in the list.
	all := tc.history.ForPrompt()
	how.since = len(all) - len(compact.Settled(all))
	for {
		size := tc.size(m, nil)
		last, _ := tc.last.get()
		_, at := compact.When{Counts: tc.cfg.AutoCompact.Counts}.Line(m).Passed(size.Total(), last.first)
		why := tc.handover(m, size.Total(), at > 0)
		ws, err := tc.writers(m, &how, why)
		if err != nil {
			return nil, how.sent, err
		}
		ev := engine.HandingOff{Size: size, Said: len(said), Why: why, From: ws[0].of.source()}
		if ws[0].by != tc {
			ev.By = ws[0].model
		}
		tc.emit(TurnEvent{ev})
		if err = tc.sumUp(ctx, &how, why, ws); err == nil {
			break
		}
		if _, un := tc.unopened(m); !un || why == engine.Sealed || ctx.Err() != nil {
			return nil, how.sent, err
		} // so it turned out, and it is written again, of what was said (Lesson 103)
	}
	r, _ := handoff.Read(how.wrote, len(said)) // it was asked before
	b := &handoff.Brief{Job: t.job, From: from, Wrote: r.Wrote}
	b.Said, b.Left = r.Take(said)
	for i := range b.From.Files {
		b.From.Files[i].Look()
	}
	b.Check(b.From.Dir)
	return b, how.sent, ctx.Err()
}

// whatWasDone is what kcodex knows of the session by itself, and all that the user has said:
// in it, and before that in the one it was opened from, as far as it was taken over.
//
// Both are in the session's file, and what was said is in the conversation only as long as
// that has not been made short. If there is no file, the conversation has to do.
func (tc *turnContext) whatWasDone() (handoff.From, []handoff.Said) {
	from := handoff.From{Session: tc.sessionID, Dir: tc.cfg.Cwd}
	for _, c := range tc.terminals.Handed() {
		if c.Running {
			from.Running = append(from.Running, c.Command)
		}
	}
	var said []handoff.Said
	if b := tc.cfg.HandedOff; b != nil {
		said = slices.Clone(b.Said)
	}
	items := tc.history.ForPrompt()
	saved, err := tc.past()
	switch {
	case err == nil:
		items = EverSaid(saved)
		from.Files, from.Untold = rollout.Changed(saved.Lines)
	case errors.Is(err, errNoFile):
		from.Untold = true
	default:
		from.Untold = true
		tc.emit(TurnEvent{engine.Warning{Message: fmt.Sprintf("the session's file cannot be read (%v): what you said, and which files were changed, is known only as far as the conversation still has it", err)}})
	}
	return from, append(said, handoff.SaidIn(items)...)
}

// EverSaid is all that was said in a session, as its file has it: also what a summary took the
// place of since, and what was rolled back.
func EverSaid(saved *rollout.Saved) (items []codexapi.Item) {
	for _, l := range saved.Lines {
		var it codexapi.Filed
		if l.Type == rollout.ResponseItemLine && json.Unmarshal(l.Payload, &it) == nil {
			items = append(items, codexapi.Item(it))
		}
	}
	return items
}

// past is what is kept of the session, its last lines too.
func (s *Session) past(p *permit) (*rollout.Saved, error) {
	if s.rec == nil {
		return nil, errNoFile
	}
	err := context.Canceled // the turn was left behind
	p.do(func() { err = s.rec.Flush() })
	if err != nil {
		return nil, err
	}
	return s.reread()
}

// opened is what the model is told, before the user's words, of the session this one was
// opened from: as far as items has it not. Lesson 109.
func (tc *turnContext) opened(items []codexapi.Item) []codexapi.Item {
	return tc.cfg.HandedOff.Untold(items, tc.cfg.UntrustedAsMessages)
}
