package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Registry is the set of tools of a session: the descriptions sent with
// every request, and the code that runs each call. It is built once and
// never changes, so the engine may read it from anywhere without a lock.
// Calls run in goroutines of their own, several at once when the tools
// allow it (Parallel): Run may be called from many goroutines.
//
// It keeps the tools twice: in a map, to find a call's tool by its name,
// and in a slice, in the order they were registered, for the descriptions.
// The order matters: the tool list is part of what the model reads at the
// start of every request, and a different order makes a different prefix,
// which the API's prompt cache cannot reuse. Ranging over a map gives a
// different order every time; Go does that on purpose. Codex keeps its
// tools in an IndexMap, a map that remembers the order of insertion.
type Registry struct {
	specs  []codexapi.Tool // in the order registered: the order the model sees
	byName map[string]Tool
}

// NewRegistry returns a registry of ts, in the order given. Each tool's
// description is taken once, here; every request sends this copy.
//
// A tool without a name, or two tools with one name, is a mistake in the
// program, not something to run with: NewRegistry returns an error and no
// registry. Codex does the same with its own tools (error_or_panic: "tool
// … already registered").
func NewRegistry(ts ...Tool) (*Registry, error) {
	r := &Registry{byName: make(map[string]Tool, len(ts))}
	for _, t := range ts {
		spec := t.Spec()
		if spec.Name == "" {
			return nil, errors.New("tools: a tool without a name")
		}
		if _, dup := r.byName[spec.Name]; dup {
			return nil, fmt.Errorf("tools: tool %s registered twice", spec.Name)
		}
		r.byName[spec.Name] = t
		r.specs = append(r.specs, spec)
	}
	return r, nil
}

// MustRegistry is NewRegistry for a set of tools written into the program:
// it panics instead of returning an error, at startup, before any request.
func MustRegistry(ts ...Tool) *Registry {
	r, err := NewRegistry(ts...)
	if err != nil {
		panic(err)
	}
	return r
}

// Specs returns the descriptions, in the order registered: the same list
// every time. It goes into the request's tools.
func (r *Registry) Specs() []codexapi.Tool {
	return slices.Clone(r.specs)
}

// Run runs one function call and returns its result. It always returns
// one, because every call needs exactly one function_call_output: a call
// to a tool that is not here, arguments that do not decode, an error from
// the tool, even a panic in it, all come back as "error: …", text the
// model reads and acts on. Run fits engine.Config's RunTool.
//
// A panic is recovered only in the goroutine that runs Handle; a tool
// must not panic in goroutines of its own.
func (r *Registry) Run(ctx context.Context, call codexapi.Item) (out string) {
	t, ok := r.byName[call.Name]
	if !ok {
		return "error: unknown tool " + call.Name
	}
	defer func() {
		if v := recover(); v != nil {
			out = fmt.Sprintf("error: %s panicked: %v", call.Name, v)
		}
	}()
	res, err := t.Handle(ctx, Call{ID: call.CallID, Name: call.Name, Arguments: call.Arguments})
	if err != nil {
		return "error: " + err.Error()
	}
	return res
}

// Parallel says whether calls to the tool named may run alongside other
// calls: whether the tool says so (Concurrent). A name not here runs
// alone, as in Codex (tool_supports_parallel). Parallel fits
// engine.Config's Parallel.
func (r *Registry) Parallel(name string) bool {
	c, ok := r.byName[name].(Concurrent)
	return ok && c.SupportsParallel()
}
