package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/dynamic"
)

// Lesson 66: tools a host program describes, and runs.

// Dynamic makes tools of what a host says of its own. A call to one goes
// out to the host (Turn.Dynamic), and what comes back is its result.
//
// The host's list is data, written somewhere else, so all that can be
// wrong with it is looked for here, before any request has it: a name the
// server refuses, or one that is reserved, two tools of one name, a schema
// that cannot be one of arguments (PrepareSchema), a name that is taken,
// says taken (nil: none is), by a tool there already. The error has all of
// it, a line each; the tools are those that nothing is wrong with, for a
// caller who would rather go on with some than with none.
//
// Codex checks the same as a thread starts (validate_dynamic_tools in
// app-server), and says the first thing wrong; but one named like a tool
// of its own it leaves out, and only its log says so (register_external,
// core/src/tools/registry.rs), unless error_on_tool_collisions is set:
// then each turn fails.
//
// Their calls run alongside others, as Codex's do: the host has them all
// at once, each with its id, and it alone knows which must wait for which.
func Dynamic(ts []dynamic.Tool, taken func(namespace, name string) bool) ([]Tool, error) {
	var out []Tool
	var errs []error
	wrong := func(name string, err error) { errs = append(errs, fmt.Errorf("dynamic tool %s: %w", name, err)) }
	seen := map[key]bool{}
	bad := map[string]bool{} // namespaces
	for _, t := range ts {
		if t.Type != "namespace" {
			continue
		}
		err := dynamic.CheckNamespace(t)
		if err == nil && seen[key{namespace: t.Name}] {
			err = errors.New("two namespaces of this name")
		}
		seen[key{namespace: t.Name}] = true
		if err != nil {
			bad[t.Name] = true
			wrong(t.Name, err)
		}
	}
	dynamic.Each(ts, func(ns, fn dynamic.Tool) {
		if bad[ns.Name] {
			return // said once, for all of it
		}
		k := key{ns.Name, fn.Name}
		tool, err := hosted(fn)
		switch {
		case err != nil:
		case seen[k]:
			err = errors.New("two tools of this name")
		case taken != nil && taken(k.namespace, k.name):
			err = errors.New("the name is taken by a tool that is here already")
		}
		seen[k] = true
		if err != nil {
			wrong(codexapi.QualifiedName(k.namespace, k.name), err)
			return
		}
		out = append(out, Namespaced(ns.Name, ns.Description, tool)...)
	})
	return out, errors.Join(errs...)
}

// hosted is the tool the host calls fn.
func hosted(fn dynamic.Tool) (Tool, error) {
	if err := dynamic.CheckFunction(fn); err != nil {
		return nil, err
	}
	schema, err := PrepareSchema(fn.InputSchema, 0)
	if err != nil {
		return nil, fmt.Errorf("its schema: %w", err)
	}
	// The server refuses every request with a tool whose schema says
	// otherwise: "schema must be a JSON Schema of 'type: "object"', got
	// 'type: "array"'".
	var root struct {
		Type json.RawMessage `json:"type"`
	}
	if err := json.Unmarshal(schema.Full, &root); err != nil {
		return nil, fmt.Errorf("its schema: %w", err)
	}
	if string(root.Type) != `"object"` {
		return nil, fmt.Errorf(`its schema: at the root, type is %s, not "object"`, cmp.Or(string(root.Type), "missing"))
	}
	t := Parallel(FinishOnCancel(hostTool{schema.Spec(fn.Name, fn.Description)}))
	if fn.DeferLoading {
		t = Deferred(t)[0]
	}
	return t, nil
}

type hostTool struct{ spec codexapi.Tool }

func (t hostTool) Spec() codexapi.Tool { return t.spec }

func (t hostTool) Handle(ctx context.Context, call Call) (string, error) {
	r, err := t.HandleParts(ctx, call)
	return r.String(), err
}

// HandleParts sends the call to the host and waits. By now its arguments
// fit the schema (Registry.Run), the whole of it: the host never sees a
// call the model got wrong.
func (t hostTool) HandleParts(ctx context.Context, call Call) (codexapi.Result, error) {
	var args map[string]json.RawMessage
	if err := decodeArguments(call.Arguments, &args); err != nil {
		return codexapi.Result{}, err
	}
	c := dynamic.Call{Namespace: call.Namespace, Name: call.Name, Arguments: json.RawMessage(call.Arguments)}
	if call.Turn.Dynamic == nil {
		return codexapi.Result{}, noResult(c, dynamic.ErrNobody)
	}
	r, err := call.Turn.Dynamic(ctx, call.ID, c)
	switch {
	case err != nil:
		return codexapi.Result{}, noResult(c, err)
	case r.Failed && r.String() == "":
		return codexapi.Result{}, fmt.Errorf("%s failed, and did not say why", c)
	case r.Failed:
		return codexapi.Result{}, errors.New(r.String())
	}
	return r.Result, nil
}

// noResult is what the model reads when the host did not say how the call
// went. It tells apart what Codex says in one sentence, "dynamic tool call
// was cancelled before receiving a response": a call that never went out
// did nothing, and may be made again; one that did may have done all it
// was asked to, and made again would do it twice. kcodex cannot know, so
// the model has to look. gpt-6-luna looked first with Codex's words too,
// each of the few times lesson 66 asked it; these say what is the case.
func noResult(c dynamic.Call, err error) error {
	const look = "It may have been done, in whole or in part: find out before you call it again."
	stopped := errors.Is(err, context.Canceled)
	var late *dynamic.TimeoutError
	switch {
	case errors.Is(err, dynamic.ErrGone): // Lesson 67, as the next
		return fmt.Errorf(noLonger, c)
	case errors.Is(err, dynamic.ErrChanged):
		return fmt.Errorf("%s was changed after you called it, and was not run. Read its description again before you call it", c)
	case errors.Is(err, dynamic.ErrNotSent) && stopped:
		return fmt.Errorf("the turn was stopped before %s was called: nothing was done", c)
	case errors.Is(err, dynamic.ErrNotSent), errors.Is(err, dynamic.ErrNobody):
		return fmt.Errorf("%s was not called: %w", c, err)
	case errors.As(err, &late):
		return fmt.Errorf("%s was called, and gave no result within %s. %s", c, late.After, look)
	case stopped:
		return fmt.Errorf("%s was called, and the turn was stopped before it gave a result. %s", c, look)
	}
	return fmt.Errorf("%s was called, and gave no result: %w. %s", c, err, look)
}

// noLonger is what the model reads when it calls a tool the host had, and
// took away since: it has no such tool any more, though it may find in the
// history that it had, and nothing was done. "unknown tool" would say the
// first only by contradicting the history, and leave the second open.
//
// What it says last was tried with gpt-6-luna and a till whose refund tool
// had gone, another there in its stead. Told "do not call it again; see
// whether another tool does", it gave up once in two tries, and told the
// user it could not be done; told this, it used the other, the one time
// it was asked; and so it did, twice of two, told "unknown tool". That is
// too few to say which is best. Codex says "unsupported call: refund".
// Lesson 67.
const noLonger = "%s is no longer one of your tools, and was not run. Use the tools you have now"
