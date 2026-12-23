package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools/jsonschema"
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
//
// Lesson 47 adds the mistakes the server would refuse the whole request
// for, every request, though the tests (with a fake server) never notice:
// a name it does not take (Check), and a tool that says strict whose
// schema strict mode does not take (jsonschema.Strict).
func NewRegistry(ts ...Tool) (*Registry, error) {
	r := &Registry{byName: make(map[string]Tool, len(ts))}
	for _, t := range ts {
		spec := t.Spec()
		if err := Check(spec); err != nil {
			return nil, err
		}
		if _, dup := r.byName[spec.Name]; dup {
			return nil, fmt.Errorf("tools: tool %s registered twice", spec.Name)
		}
		r.byName[spec.Name] = t
		r.specs = append(r.specs, spec)
	}
	return r, nil
}

// Check says what is wrong with a tool's description, as NewRegistry
// would refuse it, or nil:
//
//   - its name: letters, digits, _ and -, at most 128 of them. That is the
//     server's rule; it answered lesson 47's "weather.get" and a name of
//     129 letters with a 400. Codex keeps MCP tools' names to it
//     (codex-mcp/src/tools.rs, MAX_TOOL_NAME_LENGTH);
//   - with Strict, its parameters: strict mode takes only some schemas,
//     and refuses the request when one is not (jsonschema.Strict);
//   - without Strict, its parameters must still be JSON.
func Check(spec codexapi.Tool) error {
	if spec.Name == "" {
		return errors.New("tools: a tool without a name")
	}
	if err := checkName(spec.Name); err != nil {
		return err
	}
	if spec.Strict {
		if errs := jsonschema.Strict(spec.Parameters); errs != nil {
			return fmt.Errorf("tools: %s: not a schema strict mode takes: %w", spec.Name, errors.Join(errs...))
		}
	} else if len(spec.Parameters) > 0 && !json.Valid(spec.Parameters) {
		return fmt.Errorf("tools: %s: parameters are not JSON", spec.Name)
	}
	return nil
}

// maxName is the longest name the server takes for a tool.
const maxName = 128

func checkName(name string) error {
	for _, c := range name {
		if !nameChar(c) {
			return fmt.Errorf("tools: tool name %q: only letters, digits, _ and - (the server's ^[a-zA-Z0-9_-]+$)", name)
		}
	}
	// Only ASCII is left, so bytes are characters.
	if len(name) > maxName {
		return fmt.Errorf("tools: tool name %.20s…: %d characters, at most %d", name, len(name), maxName)
	}
	return nil
}

// nameChar says whether c may be in a tool's name.
func nameChar(c rune) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_' || c == '-'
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
// Arguments that are JSON but do not fit the tool's schema come back too,
// before the tool runs, with every place they do not fit (Lesson 47).
// Without strict, the model only tries to fit the schema, and a missing or
// misspelt property would otherwise reach the tool as a zero value or not
// at all. With strict, the server has made them fit and the check finds
// nothing; it is there for servers that do not keep to strict (some take
// what they do not support and ignore it, Lesson 31) and for fake models.
//
// A panic is recovered only in the goroutine that runs Handle; a tool
// must not panic in goroutines of its own.
func (r *Registry) Run(ctx context.Context, call codexapi.Item) (out string) {
	t, ok := r.byName[call.Name]
	if !ok {
		return "error: unknown tool " + call.Name
	}
	if spec := t.Spec(); len(spec.Parameters) > 0 && json.Valid([]byte(call.Arguments)) {
		if err := jsonschema.Validate(spec.Parameters, json.RawMessage(call.Arguments)); err != nil {
			return "error: the arguments do not fit the schema of " + call.Name + ":\n" + err.Error()
		}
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
