package model

import (
	"context"
	"io"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/dialect"
)

// Translated is a Model whose server may not read all that a conversation has in it: each
// Prompt is written the way it does (package dialect), and the calls in the reply are put
// back into the session's own words. Whoever asks a model for anything, a turn, a summary, a
// warmup, asks it through this, and has nothing to do with what goes out. Lesson 108.
//
// If the server names a thing in the request that it does not know, the same is sent once
// more without things of that kind, and so is all that comes after.
type Translated struct {
	Model  Model
	Server *dialect.Memory
}

// Stream sends p.
func (t *Translated) Stream(ctx context.Context, p Prompt) (Stream, error) {
	var s *translatedStream
	err := t.say(p, func(q Prompt, not dialect.Set, back dialect.Names) error {
		in, err := t.Model.Stream(ctx, q)
		if err != nil {
			return err
		}
		s = &translatedStream{Stream: in, t: t, ctx: ctx, asked: p, sent: q, not: not, back: back}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// say has send send p, translated; and again, for as long as the server says of one more kind
// that it does not know it. There are not many kinds.
func (t *Translated) say(p Prompt, send func(Prompt, dialect.Set, dialect.Names) error) error {
	for {
		not := t.Server.Not() | t.Capabilities().NotRead
		q, back := translate(p, not)
		err := send(q, not, back)
		if err == nil || !t.learn(q, not, err) {
			return err
		}
	}
}

// learn says whether err, the answer to q, says of a kind that it is not read, which q, written
// for not, still had.
func (t *Translated) learn(q Prompt, not dialect.Set, err error) bool {
	k := dialect.Complaint(err, spoken(q))
	if k == 0 || not.Has(k) {
		return false
	}
	_, _, done := k.Write(spoken(q))
	t.Server.Learn(k, done[k], err)
	return true
}

// spoken is as much of p as depends on what the server reads.
func spoken(p Prompt) dialect.Request {
	r := dialect.Request{Input: p.Input, Tools: p.Tools, Lite: p.ResponsesLite, Declared: p.Declared}
	if p.Reasoning != nil {
		r.Effort = p.Reasoning.Effort
	}
	return r
}

// translate is p for a server that does not read what is in not.
func translate(p Prompt, not dialect.Set) (Prompt, dialect.Names) {
	was := spoken(p)
	r, back, _ := not.Write(was)
	p.Input, p.Tools, p.ResponsesLite, p.Declared = r.Input, r.Tools, r.Lite, r.Declared
	if r.Effort != was.Effort {
		var re codexapi.Reasoning
		if p.Reasoning != nil {
			re = *p.Reasoning
		}
		re.Effort = r.Effort
		p.Reasoning = &re
	}
	return p, back
}

// translatedStream is a reply, its calls in the session's own words.
type translatedStream struct {
	Stream
	t       *Translated
	ctx     context.Context
	asked   Prompt // as the session said it
	sent    Prompt // as it went, to a server that does not read not
	not     dialect.Set
	back    dialect.Names
	begun   bool
	another map[string]bool // the ids of the calls that are of another kind to the session
}

// Recv is the next event. Over a WebSocket a refusal is one too, the first: then the request
// is written anew and sent again, as if it had not come.
func (s *translatedStream) Recv() (codexapi.Event, error) {
	for {
		ev, err := s.Stream.Recv()
		if err != nil && !s.begun && s.t.learn(s.sent, s.not, err) {
			next, err := s.t.Stream(s.ctx, s.asked)
			if err != nil {
				return nil, err
			}
			_ = s.Close()
			*s = *next.(*translatedStream)
			continue
		}
		switch e := ev.(type) {
		case codexapi.OutputItemAdded:
			e.Item = s.ours(e.Item)
			ev, s.begun = e, true
		case codexapi.OutputItemDone:
			e.Item = s.ours(e.Item)
			ev, s.begun = e, true
		case codexapi.FunctionCallArgumentsDelta:
			if s.another[e.ItemID] {
				continue // the pieces of {"input": "…"} are no pieces of the text
			}
		}
		return ev, err
	}
}

func (s *translatedStream) ours(it codexapi.Item) codexapi.Item {
	if s.back.Rewrites(it) {
		if s.another == nil {
			s.another = map[string]bool{}
		}
		s.another[it.ID] = true
	}
	return s.back.Back(it)
}

// Capabilities are Model's.
func (t *Translated) Capabilities() Capabilities { return CapabilitiesOf(t.Model) }

// Aside is Model's (Asider), to the same server: what is learned on the side holds here too.
func (t *Translated) Aside() (Model, func()) {
	side, done := Aside(t.Model)
	return &Translated{Model: side, Server: t.Server}, done
}

// FallBack has Model fall back, if it can (FallBacker).
func (t *Translated) FallBack() bool {
	f, ok := t.Model.(FallBacker)
	return ok && f.FallBack()
}

// Prewarm has Model get ready, if it can (Prewarmer).
func (t *Translated) Prewarm(ctx context.Context, p Prompt) (w *Warmed, err error) {
	err = t.say(p, func(q Prompt, _ dialect.Set, _ dialect.Names) error {
		w, err = prewarmOther(ctx, t.Model, q)
		return err
	})
	return w, err
}

// Close closes Model, if it holds anything.
func (t *Translated) Close() error {
	if c, ok := t.Model.(io.Closer); ok {
		return c.Close()
	}
	return nil
}
