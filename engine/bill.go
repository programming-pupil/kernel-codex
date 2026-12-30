package engine

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 89: a turn sends a request, and one Bill comes back for it,
// however it ends. RequestSent opens it, sample closes it, on every way out:
// a request nobody thought of has a Bill too, one that says that nothing is
// known. Codex books a reply where it comes in (record_response_token_usage),
// and what has no usage nowhere: "usage is None", and it returns.

// Ending is how a request ended.
type Ending string

const (
	Whole      Ending = "completed"
	Incomplete Ending = "incomplete"  // the server stopped it: a limit, a filter
	Failed     Ending = "failed"      // it failed on the server
	CutOff     Ending = "cut off"     // the connection broke, or went quiet
	SpokenOver Ending = "spoken over" // input came in, and the rest was not read (Lesson 14)
	Stopped    Ending = "stopped"     // the turn was stopped (Lesson 11)
	NotTaken   Ending = "not taken"   // the server never took it up (model.NotTaken)
)

// Bill is what is known of what request N cost; N is 0 for a warmup.
type Bill struct {
	N      int
	Ending Ending
	// Model is the one that wrote the reply, if the server named one, else
	// the one asked for; Tier, the service tier that served it, else the one
	// asked for.
	Model, Tier string
	// Usage is what the server counted. nil: it did not say, or nobody was
	// there to hear it. That is not 0.
	Usage    *codexapi.Usage
	Searches int // the web searches the server ran for it
	// Wrote is about how many tokens of the reply came in: with no Usage,
	// what is known of it, and it was at least that.
	Wrote int64
}

// opened starts the bill of request n.
func opened(cfg Config, n int) Bill {
	return Bill{N: n, Model: cfg.ModelName, Tier: cfg.ServiceTier}
}

// warmed is the bill of a warmup: of request 0, the one no RequestSent says
// is on its way.
func warmed(ctx context.Context, cfg Config, w *model.Warmed, err error) Bill {
	b := opened(cfg, 0)
	b.Model, b.Tier, b.Usage = cmp.Or(w.Model, b.Model), cmp.Or(w.Tier, b.Tier), w.Usage
	var se *codexapi.StreamError
	switch b.Ending = CutOff; {
	case err == nil:
		b.Ending = Whole
	case errors.As(err, &se):
		b.Ending = Failed
	case ctx.Err() != nil:
		b.Ending = Stopped
	}
	return b
}

// billed hands over b.
func (c Config) billed(b Bill) {
	if c.Billed != nil {
		c.Billed(b)
	}
}

// bill closes the request's bill, the first time it is called; how is how
// the request ended.
func (r *round) bill(how Ending) {
	if r.closed {
		return
	}
	r.closed = true
	r.account.Ending = how
	r.account.Wrote = r.wrote + tokencount.Text(r.piece.String())
	r.cfg.billed(r.account)
}

// said takes what the server says of the cost.
func (r *round) said(u *codexapi.Usage, tier string, searches int) {
	r.account.Usage, r.account.Searches = u, searches
	if tier != "" {
		r.account.Tier = tier
	}
}

// broke closes the bill of a reply that ended with err: as the server says,
// if err is its word; if it is not, how is what happened. An error in place
// of a reply is, over a WebSocket, what a status says over HTTP.
func (r *round) broke(err error, how Ending) {
	var se *codexapi.StreamError
	if !errors.As(err, &se) {
		switch refused := model.NotTaken(err); {
		case refused && r.reply.ID == "":
			r.bill(NotTaken)
		case refused:
			r.bill(Failed)
		default:
			r.bill(how)
		}
		return
	}
	r.said(se.Usage, se.ServiceTier, se.Searches)
	switch {
	case se.Event == "response.incomplete":
		r.bill(Incomplete)
	case se.Event == "error" && r.reply.ID == "" && se.Usage == nil:
		r.bill(NotTaken)
	default:
		r.bill(Failed)
	}
}

// follow keeps count of what the reply writes, in ev.
func (r *round) follow(ev codexapi.Event) {
	switch ev := ev.(type) {
	case codexapi.OutputTextDelta:
		r.piece.WriteString(ev.Delta)
	case codexapi.FunctionCallArgumentsDelta:
		r.piece.WriteString(ev.Delta)
	case codexapi.CustomToolCallInputDelta:
		r.piece.WriteString(ev.Delta)
	case codexapi.OutputItemDone:
		r.wrote += tokencount.Item(ev.Item) // all of it, the pieces that came before too
		r.piece = strings.Builder{}
	}
}

// drop closes the bill of a reply the turn reads no further: how is why.
// What the reader has read already is looked through first: if the end of the
// reply is there, so is its usage. Nothing is waited for: whoever spoke over
// a reply, or stopped it, is waiting. Codex does the same over HTTP
// (wait_for_bill_only in core/src/session/turn.rs).
func (r *round) drop(events <-chan model.Received, how Ending) {
	for !r.closed {
		select {
		case got, ok := <-events:
			if !ok || got.Err != nil {
				r.broke(got.Err, how)
				return
			}
			if c, ok := got.Event.(codexapi.Completed); ok {
				r.said(c.Usage, c.ServiceTier, c.Searches)
				r.bill(Whole)
			}
			r.follow(got.Event)
		default:
			r.bill(how)
		}
	}
}
