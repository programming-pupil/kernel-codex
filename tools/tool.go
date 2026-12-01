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
	Name      string
	Arguments string // a JSON object, written by the model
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
	if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
		return "", fmt.Errorf("arguments are not valid JSON: %w", err)
	}
	return t.run(ctx, args)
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
