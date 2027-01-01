package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/toolsearch"
)

// Lesson 65: tools the model has to look for. A tool says of itself that it
// need not be in every request (Deferred); the session decides whether it
// is (Config.ToolSearchFrom), for it knows the model and the server; and
// tool_search finds it for the model that does not see it.

// Deferred says of ts that the model may have to look for them, with
// tool_search, before it sees them. Say it of tools that come in numbers
// from elsewhere, a service with forty endpoints, a host program, an MCP
// server, and that most sessions do not touch. Do not say it of what the
// model needs to work at all, reading files, running commands: it would
// pay a request to find them in every session. Codex draws the same line:
// its own tools are always there, those of MCP servers never.
//
// It is only said: with a model or a server that has no tool_search, or
// with so few of them that a search costs more than it saves, they are in
// the requests like any other. A call to one runs either way, looked for
// or not.
func Deferred(ts ...Tool) []Tool {
	out := make([]Tool, len(ts))
	for i, t := range ts {
		out[i] = deferred{t}
	}
	return out
}

type deferred struct{ Tool }

func (d deferred) Unwrap() Tool { return d.Tool }

func (d deferred) Spec() codexapi.Tool {
	spec := d.Tool.Spec()
	if spec.Type != "namespace" {
		spec.DeferLoading = true
		return spec
	}
	fns := make([]codexapi.Tool, len(spec.Tools))
	for i, fn := range spec.Tools {
		fn.DeferLoading = true
		fns[i] = fn
	}
	spec.Tools = fns
	return spec
}

// ToolSearch is tool_search: it finds tools for the model among those of
// the turn that it was not given (Turn.Deferred), and gives it their
// descriptions, as this turn's model takes them. From then on it may call
// them. It only reads, so its calls may run alongside others.
//
// The description it has here is of no use: which tools there are to find
// is the turn's to say. The session puts toolsearch.Tool's in its place.
//
// The index is made anew for each search: half a millisecond for the 120
// tools of examples/shop. Codex made it before every request, searched or
// not, which took 113 ms for those of one session, and now keeps it until
// the tools change (ToolSearchHandlerCache, pull request 27258).
func ToolSearch() Tool { return Parallel(Free(toolSearch{})) }

type toolSearch struct{}

func (toolSearch) Spec() codexapi.Tool { return toolsearch.Tool(nil) }

func (t toolSearch) Handle(ctx context.Context, call Call) (string, error) {
	r, err := t.HandleParts(ctx, call)
	return r.String(), err
}

// HandleParts searches. What it says when it finds nothing is for whoever
// watches the turn: the model gets an empty list, and no words with it
// (codexapi.ToolResult). That is enough: gpt-6-luna tried other words, the
// second time and the third.
func (toolSearch) HandleParts(_ context.Context, call Call) (codexapi.Result, error) {
	var args struct {
		Query string   `json:"query"`
		Limit *float64 `json:"limit"` // the schema says number, as Codex's does: 8.0 is one
	}
	if err := decodeArguments(call.Arguments, &args); err != nil {
		return codexapi.Result{}, err
	}
	if strings.TrimSpace(args.Query) == "" {
		return codexapi.Result{}, errors.New("the query is empty")
	}
	x := toolsearch.New(call.Turn.Deferred)
	if x.Len() == 0 {
		return codexapi.Result{}, errors.New("there are no tools to look for: the model has them all")
	}
	limit := toolsearch.DefaultLimit
	if args.Limit != nil && *args.Limit >= 1 { // 0 would be to ask for nothing: the default
		limit = int(min(*args.Limit, toolsearch.MaxLimit))
	}
	hits := x.Search(args.Query, limit)
	if len(hits) == 0 {
		return codexapi.Result{Text: fmt.Sprintf("none of %d tools fits", x.Len())}, nil
	}
	return codexapi.Result{Tools: toolsearch.Tools(hits)}, nil
}
