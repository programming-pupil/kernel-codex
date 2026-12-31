package session

import (
	"cmp"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/spend"
)

// Lesson 108: a conversation that began with one provider goes on with another, whose server
// does not read all that is in it. The history stays as it is, as with the pictures (Lesson
// 60), the thoughts (Lesson 103) and the tools (Lessons 65 and 85), each of which has a view of
// it. Those say what this model, in this turn, is to have of it. What the server can read is
// another question, with one answer for whatever goes to it: a turn's requests, a warmup, a
// summary, the one written on the side. So it is not one more view, in each of the places
// that ask a model, but around the model itself (model.Translated).

// speaks is m as c's requests ask it: what the server does not read is written another way.
func (c *Config) speaks(m model.Model) model.Model {
	server := c.server
	if server == nil { // no session has c yet
		server = dialect.Knowing(c.NotRead)
	}
	return &model.Translated{Model: m, Server: server}
}

// learning is what the session knows of its server, not to begin with. What the server says
// later the user hears of, whatever was sent: a turn's request, a warmup, a summary.
func (s *Session) learning(not dialect.Set) *dialect.Memory {
	m := dialect.Knowing(not)
	m.Learned = func(k dialect.Set, n int, err error) {
		s.events.push(Event{Msg: TurnEvent{engine.NotRead{Kind: k, N: n, Err: err}}})
	}
	return m
}

// moved tells the user, once, that the conversation goes on with another provider than the one
// that answered last, and what becomes of it there, before that is asked for anything: the
// turn's first request, or a summary. ts are the tools of the requests. It is about what the
// session has so far: what comes from now on is this provider's own.
func (tc *turnContext) moved(ts []codexapi.Tool) {
	last, _ := tc.last.get()
	here := tc.cfg.elsewhere()
	if last.by.model == "" || last.by.provider == here {
		return
	}
	ev := engine.Moved{From: cmp.Or(last.by.provider, spend.OpenAI), To: cmp.Or(here, spend.OpenAI)}
	all := tc.history.ForPrompt()
	sent := forTools{History: tc.cfg.thoughts(tc.history, tc.unread), req: tc.req}.ForPrompt()
	count := func(items []codexapi.Item, is func(codexapi.Item) bool) (n int) {
		for _, it := range items {
			if is(it) {
				n++
			}
		}
		return n
	}
	lookup := func(it codexapi.Item) bool { return it.Type == "tool_search_call" }
	ev.Thoughts = count(all, isSealedThought) - count(sent, isSealedThought)
	ev.Lookups = count(all, lookup) - count(sent, lookup)
	not := tc.cfg.server.Not() | model.CapabilitiesOf(tc.cfg.Engine.Model).NotRead
	_, _, ev.Rewritten = not.Write(dialect.Request{Input: sent, Tools: ts})
	ev.Thoughts += ev.Rewritten[dialect.PlainThoughts] // left out, and not in other words
	delete(ev.Rewritten, dialect.PlainThoughts)
	tc.emit(TurnEvent{ev})
}
