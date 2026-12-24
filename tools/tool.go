// Package tools is where kcodex's tools live. Lesson 7 starts it.
//
// A tool has two halves: the description the model sees (its name, what it
// does, the JSON Schema of its arguments) and the code that runs a call.
// Up to lesson 6 they lived apart: the description in one variable, the
// code in a switch on the name, and each command listed the descriptions
// again. A Tool here carries both halves, so they cannot drift apart, and a
// Registry holds the tools of a session and runs each call by its name.
//
// Codex's counterparts are ToolExecutor (tools/src/tool_executor.rs), whose
// comment says it keeps "the model-visible spec tied to the executable
// runtime", and ToolRegistry and ToolRouter (core/src/tools/registry.rs,
// router.rs).
package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Tool is one tool the model may call. Spec is what the model sees; Handle
// runs one call of it.
//
// Handle returns what the model reads next. An error goes back to the
// model too, as "error: …" (Registry.Run does that), because most errors
// are something the model can act on: a wrong path, a missing argument. A
// tool never has to format errors for the model itself. Handle should give
// up when ctx is done.
type Tool interface {
	Spec() codexapi.Tool
	Handle(ctx context.Context, call Call) (string, error)
}

// Call is one function call, as a tool gets it. It is a struct, not three
// arguments, so that later lessons can hand tools more (where the turn
// runs, a way to ask the user…) without changing every tool's Handle.
// Codex passes a struct for the same reason (ToolInvocation).
type Call struct {
	ID        string // the call_id its result must carry
	Namespace string // the tool's namespace, if it is in one (Lesson 47)
	Name      string
	Arguments string // a JSON object, written by the model
	Turn      Turn   // the turn the call runs in (Lesson 50)

	// Freeform says the model called the tool as a custom one: Input is
	// what it wrote, as it wrote it, and Arguments is "". Lesson 56.
	Freeform bool
	Input    string
}

// New makes a Tool out of a description and a function that gets the
// arguments already decoded into A. Every tool needs that decoding, and
// doing it here gives every tool the same answer when it fails, before run
// is called. Codex's handlers share one helper the same way
// (parse_arguments: "failed to parse function arguments").
func New[A any](spec codexapi.Tool, run func(ctx context.Context, args A) (string, error)) Tool {
	return &typed[A]{spec: spec, run: run}
}

type typed[A any] struct {
	spec codexapi.Tool
	run  func(ctx context.Context, args A) (string, error)
}

func (t *typed[A]) Spec() codexapi.Tool { return t.spec }

func (t *typed[A]) Handle(ctx context.Context, call Call) (string, error) {
	var args A
	if err := decodeArguments(call.Arguments, &args); err != nil {
		return "", err
	}
	return t.run(ctx, args)
}

// decodeArguments decodes a call's arguments into v, with the one answer
// every tool gives when that fails.
func decodeArguments(arguments string, v any) error {
	if err := json.Unmarshal([]byte(arguments), v); err != nil {
		return fmt.Errorf("arguments are not valid JSON: %w", err)
	}
	return nil
}

// Lesson 13: a tool says whether its calls may run alongside others.

// Concurrent is a Tool whose calls may run alongside other calls, its own
// included: it only reads, and changes nothing another call could see. A
// Tool that is not Concurrent, or says false, runs alone. Codex's
// ToolExecutor has the same question, supports_parallel_tool_calls, and
// its answer is false unless a tool says otherwise.
type Concurrent interface {
	Tool
	SupportsParallel() bool
}

// Parallel returns t, saying its calls may run alongside other calls.
func Parallel(t Tool) Tool { return parallel{t} }

type parallel struct{ Tool }

func (parallel) SupportsParallel() bool { return true }

// Lesson 47: tools in a namespace.

// Namespaced puts ts in the namespace called namespace, described by
// description: each one's description becomes that namespace holding its
// function, and the model calls it as namespace's name. Tools of one
// source (one service, one server) go in one namespace, so that a name
// in two sources is no clash: crm's search and tickets' search. A
// Registry merges the namespaces of one name into one. "" or "functions"
// is no namespace: ts come back as they are.
//
// Codex does this to every MCP tool: each is a namespace, named after its
// server, holding one function (create_tool_spec in
// core/src/tools/handlers/mcp.rs), merged later.
func Namespaced(namespace, description string, ts ...Tool) []Tool {
	if namespace == "" || namespace == codexapi.FunctionsNamespace {
		return ts
	}
	out := make([]Tool, len(ts))
	for i, t := range ts {
		n := inNamespace{Tool: t, spec: codexapi.NamespaceTool(namespace, description, t.Spec())}
		if c, ok := t.(Concurrent); ok && c.SupportsParallel() {
			out[i] = parallel{n} // what the tool says of itself still holds
		} else {
			out[i] = n
		}
	}
	return out
}

type inNamespace struct {
	Tool
	spec codexapi.Tool
}

func (n inNamespace) Spec() codexapi.Tool { return n.spec }

// Lesson 49: a tool that finishes on its own when the turn is stopped.

// Finisher is a Tool that, when the turn is stopped while one of its
// calls runs, finishes that call itself: its Handle sees ctx end, stops
// at a point it knows, and returns what the model should read next. The
// turn waits for that answer, instead of writing "aborted by user after
// N.Ns" for it. Only the tool knows how far it got, and what it did
// before ctx ended stays done: an email sent is sent, whatever the
// generic words say. Such a tool must return soon once ctx ends: the
// turn waits for nothing else, and the session not long (100ms, Lesson
// 11). Codex's tools say the same with finishes_on_cancellation
// (core/src/tools/registry.rs); its dynamic tools, which wait for the
// host's answer, do.
type Finisher interface {
	Tool
	FinishesOnCancel() bool
}

// FinishOnCancel returns t, saying it finishes its calls itself when the
// turn is stopped (Finisher).
func FinishOnCancel(t Tool) Tool { return finisher{t} }

type finisher struct{ Tool }

func (finisher) FinishesOnCancel() bool { return true }

// The wrappers here keep what the tool they wrap says of itself: each
// can be unwrapped to it.
func (f finisher) Unwrap() Tool    { return f.Tool }
func (p parallel) Unwrap() Tool    { return p.Tool }
func (n inNamespace) Unwrap() Tool { return n.Tool }

// as is t, or the first tool it wraps, that is a T.
func as[T Tool](t Tool) (T, bool) {
	for t != nil {
		if c, ok := t.(T); ok {
			return c, true
		}
		u, ok := t.(interface{ Unwrap() Tool })
		if !ok {
			break
		}
		t = u.Unwrap()
	}
	var none T
	return none, false
}

// supportsParallel says whether t, or a tool it wraps, is Concurrent and
// says so: FinishOnCancel(Parallel(t)) still runs alongside others.
func supportsParallel(t Tool) bool {
	c, ok := as[Concurrent](t)
	return ok && c.SupportsParallel()
}

// finishesOnCancel says whether t, or a tool it wraps, is a Finisher
// that says so.
func finishesOnCancel(t Tool) bool {
	f, ok := as[Finisher](t)
	return ok && f.FinishesOnCancel()
}

// Lesson 72: a tool that has others run.

// Caller is a Tool that has other calls run, or waits for some: exec and
// wait. What may run at the same time is asked of those calls, not of its
// own (engine.Floor).
type Caller interface {
	Tool
	MakesCalls() bool
}

func makesCalls(t Tool) bool {
	c, ok := as[Caller](t)
	return ok && c.MakesCalls()
}

// Lesson 59: a tool whose results are not text alone.

// PartsTool is a Tool whose results may hold pictures. A Registry asks
// for them with HandleParts, and never calls Handle; Handle is what is
// left for whoever takes text only. What HandleParts returns is made to
// fit before the model gets it (images.Prepare): a tool hands over the
// picture as it has it. Codex: every tool returns a ToolOutput, which
// knows how to write itself into an item (to_response_item,
// tools/src/tool_output.rs).
type PartsTool interface {
	Tool
	HandleParts(ctx context.Context, call Call) (codexapi.Result, error)
}

// NewParts is New for a PartsTool.
func NewParts[A any](spec codexapi.Tool, run func(ctx context.Context, args A) (codexapi.Result, error)) Tool {
	return &partsTool[A]{spec: spec, run: run}
}

type partsTool[A any] struct {
	spec codexapi.Tool
	run  func(ctx context.Context, args A) (codexapi.Result, error)
}

func (t *partsTool[A]) Spec() codexapi.Tool { return t.spec }

func (t *partsTool[A]) HandleParts(ctx context.Context, call Call) (codexapi.Result, error) {
	var args A
	if err := decodeArguments(call.Arguments, &args); err != nil {
		return codexapi.Result{}, err
	}
	return t.run(ctx, args)
}

func (t *partsTool[A]) Handle(ctx context.Context, call Call) (string, error) {
	r, err := t.HandleParts(ctx, call)
	return r.String(), err
}
