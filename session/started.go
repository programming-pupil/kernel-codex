package session

import (
	"slices"
	"sync"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/hostcontext"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// Lesson 99: what the model has going when its conversation is made short.

// started is that, as the program has it now: the commands the model may poll, the
// scripts it may wait for, and what those have stored. It is told where the summary
// is, whoever wanted that and whenever, in the same line of the session's file. So
// it is all from before the summary: nothing is started while the model writes one,
// but by a script that runs meanwhile, whose call goes too.
//
// What the model did not start, or has the end of, is not in it; nor are commands
// for one that is not told of them (Config.TellCommands).
func (tc *turnContext) started() (s worldstate.Started) {
	if tc.cfg.TellCommands {
		for _, i := range tc.terminals.Handed() {
			c := worldstate.StartedCommand{Command: worldstate.Command{ID: i.ID, Exited: !i.Running}, Line: i.Command}
			if dir := tc.terminals.Dir(i.ID); dir != tc.cfg.Cwd {
				c.Dir = dir
			}
			s.Commands = append(s.Commands, c)
		}
	}
	scripts, stored := tc.cells.Kept()
	for _, c := range scripts {
		s.Scripts = append(s.Scripts, worldstate.StartedScript{Cell: c.ID, Source: c.Source, Over: c.Over})
	}
	if m := tc.cfg.model(); len(scripts) > 0 {
		s.NoWait = tc.cfg.toolMode(m) == models.ToolModeDirect || !tc.cfg.Offers(m)("wait")
	}
	s.Stored = stored
	return s
}

// startedNotes are the texts of all that this session told of what was started. The history of
// one that goes on from another's may have one that is not among them: what it speaks of
// was the other's.
type startedNotes struct {
	mu    sync.Mutex
	texts map[string]bool
}

func (t *startedNotes) add(text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.texts == nil {
		t.texts = map[string]bool{}
	}
	t.texts[text] = true
}

func (t *startedNotes) has(text string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.texts[text]
}

// goingOn is s, and the questions that wait in items, for the user. nil: nothing.
func goingOn(s worldstate.Started, items []codexapi.Item) *engine.Going {
	g := &engine.Going{Stored: len(s.Stored), Questions: len(openQuestions(items))}
	for _, c := range s.Commands {
		g.Commands = append(g.Commands, c.ID)
	}
	for _, c := range s.Scripts {
		g.Scripts = append(g.Scripts, c.Cell)
	}
	if len(g.Commands)+len(g.Scripts)+g.Stored+g.Questions == 0 {
		return nil
	}
	return g
}

// tellStarted is what to put after a summary: s, what the model has going. No item:
// nothing.
func (tc *turnContext) tellStarted(s worldstate.Started) []codexapi.Item {
	text := s.Text()
	if text == "" {
		return nil
	}
	it := hostcontext.Untrusted(fragment.StartedEarlier, text, tc.cfg.UntrustedAsMessages)
	tc.startedHere.add(wordsOf(it))
	return []codexapi.Item{it}
}

// startedGone tells the model, after items, that nothing of it is there any more, if it
// was told of something that this session does not have (worldstate.StartedGone).
func (tc *turnContext) startedGone(items []codexapi.Item) []codexapi.Item {
	for _, it := range slices.Backward(items) {
		if key, ok := fragment.HostKey(it); !ok || key != fragment.StartedEarlier {
			continue
		}
		before := worldstate.TheSummary
		if compact.Summarized(items) < 0 { // Lesson 107
			before = worldstate.ThisWindow
		}
		gone := hostcontext.Untrusted(fragment.StartedEarlier, before.StartedGone(), tc.cfg.UntrustedAsMessages)
		if tc.startedHere.has(wordsOf(it)) || wordsOf(it) == wordsOf(gone) {
			return nil
		}
		return []codexapi.Item{gone}
	}
	return nil
}

// wordsOf is what it says, a tool's output or a message.
func wordsOf(it codexapi.Item) string {
	if it.Type == "message" && len(it.Content) > 0 {
		return it.Content[0].Text
	}
	return it.Output
}
