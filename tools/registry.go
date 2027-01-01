package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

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
	specs []codexapi.Tool // in the order registered: the order the model sees
	tools map[key]entry
}

// key finds a tool: its namespace ("" for none) and its name. Two
// sources' search tools are two keys (Lesson 47).
type key struct{ namespace, name string }

func keyOf(namespace, name string) key {
	if namespace == codexapi.FunctionsNamespace {
		namespace = ""
	}
	return key{namespace, name}
}

// entry is a tool and the function in its description: the description
// itself, or the one function of its namespace.
type entry struct {
	tool Tool
	fn   codexapi.Tool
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
//
// Lesson 47 also adds namespaces. A tool whose description is a namespace
// (Namespaced) is found by its namespace and its name, so one name may be
// in two namespaces; the namespaces of the same name become one, where
// the first of them was, its tools in the order registered, its
// description the first one that is not "". Codex merges them the same
// way (merge_into_namespaces in core/src/tools/spec_plan.rs) but sorts the
// tools inside by name.
//
// The descriptions of tools the model may have to look for (Deferred) are
// among the others, marked DeferLoading. Lesson 65.
func NewRegistry(ts ...Tool) (*Registry, error) {
	r := &Registry{tools: make(map[key]entry, len(ts))}
	merged := map[string]int{} // a namespace's place in r.specs
	for _, t := range ts {
		spec := t.Spec()
		fn, namespace := spec, ""
		if spec.Type == "namespace" {
			if len(spec.Tools) != 1 {
				return nil, fmt.Errorf("tools: namespace %s: a tool is one function, not %d", spec.Name, len(spec.Tools))
			}
			if err := checkName(spec.Name); err != nil {
				return nil, err
			}
			fn, namespace = spec.Tools[0], spec.Name
		}
		if err := Check(fn); err != nil {
			return nil, err
		}
		k := keyOf(namespace, fn.Name)
		if _, dup := r.tools[k]; dup {
			return nil, fmt.Errorf("tools: tool %s registered twice", codexapi.QualifiedName(k.namespace, k.name))
		}
		r.tools[k] = entry{t, fn}
		switch i, ok := merged[k.namespace]; {
		case k.namespace == "":
			r.specs = append(r.specs, fn)
		case !ok:
			merged[k.namespace] = len(r.specs)
			r.specs = append(r.specs, codexapi.NamespaceTool(spec.Name, spec.Description, fn))
		default:
			ns := &r.specs[i]
			ns.Tools = append(ns.Tools, fn)
			ns.Description = cmp.Or(ns.Description, spec.Description)
		}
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
//   - without Strict, its parameters must still be JSON, and so must its
//     full parameters (Lesson 48);
//   - a custom tool's grammar, what of it can be told without the server
//     (checkFormat, Lesson 56), and that of a function's Freeform.
func Check(spec codexapi.Tool) error {
	if spec.Name == "" {
		return errors.New("tools: a tool without a name")
	}
	if err := checkName(spec.Name); err != nil {
		return err
	}
	if spec.Type == "custom" {
		if err := checkFormat(spec.Format); err != nil {
			return fmt.Errorf("tools: %s: %w", spec.Name, err)
		}
		return nil
	}
	if f := spec.Freeform; f != nil {
		if f.Type != "custom" || f.Name != spec.Name {
			return fmt.Errorf("tools: %s: its freeform is %s %s, not a custom tool of its name", spec.Name, f.Type, f.Name)
		}
		if err := Check(*f); err != nil {
			return err
		}
	}
	if spec.Strict {
		if errs := jsonschema.Strict(spec.Parameters); errs != nil {
			return fmt.Errorf("tools: %s: not a schema strict mode takes: %w", spec.Name, errors.Join(errs...))
		}
	} else if len(spec.Parameters) > 0 && !json.Valid(spec.Parameters) {
		return fmt.Errorf("tools: %s: parameters are not JSON", spec.Name)
	}
	if len(spec.FullParameters) > 0 && !json.Valid(spec.FullParameters) {
		return fmt.Errorf("tools: %s: the full parameters are not JSON", spec.Name)
	}
	if len(spec.OutputSchema) > 0 {
		var schema map[string]json.RawMessage
		if json.Unmarshal(spec.OutputSchema, &schema) != nil {
			return fmt.Errorf("tools: %s: the output schema is not a JSON object", spec.Name)
		}
	}
	return nil
}

// CheckOutput says how output, what t returned, does not fit the output
// schema t declares; nil if it fits, or t declares none. Nothing calls it
// as tools run: the model reads output as text whatever it is. A tool's
// tests call it on what the tool really returns, so that a change to the
// output that the schema does not say is found before a program that
// reads the output as data is. Lesson 47.
func CheckOutput(t Tool, output string) error {
	spec := t.Spec()
	if spec.Type == "namespace" && len(spec.Tools) == 1 {
		spec = spec.Tools[0]
	}
	if len(spec.OutputSchema) == 0 {
		return nil
	}
	if !json.Valid([]byte(output)) {
		return fmt.Errorf("tools: %s: the output is not JSON", spec.Name)
	}
	if err := jsonschema.Validate(spec.OutputSchema, []byte(output)); err != nil {
		return fmt.Errorf("tools: %s: the output does not fit its output schema:\n%w", spec.Name, err)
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

// Has says whether there is a tool called name in namespace, "" for none.
// Lesson 66.
func (r *Registry) Has(namespace, name string) bool {
	_, ok := r.tools[keyOf(namespace, name)]
	return ok
}

// Specs returns the descriptions, in the order registered: the same list
// every time. It goes into the request's tools.
func (r *Registry) Specs() []codexapi.Tool {
	specs := slices.Clone(r.specs)
	for i := range specs {
		specs[i].Tools = slices.Clone(specs[i].Tools)
	}
	return specs
}

// Run runs one function call and returns its result. It always returns
// one, because every call needs exactly one function_call_output: a call
// to a tool that is not here, arguments that do not decode, an error from
// the tool, even a panic in it, all come back as "error: …", text the
// model reads and acts on. Run fits engine.Config's RunTool; RunCall says
// besides whether the call failed (Lesson 49).
//
// Arguments that are JSON but do not fit the tool's schema come back too,
// before the tool runs, with every place they do not fit (Lesson 47).
// Without strict, the model only tries to fit the schema, and a missing or
// misspelt property would otherwise reach the tool as a zero value or not
// at all. With strict, the server has made them fit and the check finds
// nothing; it is there for servers that do not keep to strict (some take
// what they do not support and ignore it, Lesson 31) and for fake models.
//
// A tool whose schema was cut down to fit (Lesson 48) is checked against
// the whole of it, its FullParameters: the model did not see the parts
// cut, and what it got wrong there comes back to it the same way.
//
// A custom tool's call (Lesson 56) has no arguments and no schema: its
// text goes to the tool as it is. A tool called the other way than it
// takes, text for a function, arguments for a custom tool, does not run.
//
// A panic is recovered only in the goroutine that runs Handle; a tool
// must not panic in goroutines of its own.
func (r *Registry) Run(ctx context.Context, call codexapi.Item) string {
	out, _ := r.RunCall(ctx, call)
	return out
}

// RunCall is Run, and says whether the call succeeded: false for each of
// the failures Run lists, true when the tool returned without an error.
// It fits engine.Config's RunCall. Lesson 49.
//
// The answer is for the program, not the model: a function_call_output
// has no place for it (the API refuses a "success" field there with a
// 400), so the model knows a call failed only from the text, which says
// "error: …". The program should not guess it from the text: a tool's
// output may start with "error:" and be no error at all, a log file read
// out. Codex keeps it the same way, beside the text
// (FunctionCallOutputPayload's success, protocol/src/models.rs), and
// writes only the text into the request.
func (r *Registry) RunCall(ctx context.Context, call codexapi.Item) (out string, success bool) {
	res, success := r.RunOutput(ctx, call)
	return res.String(), success
}

// RunOutput is RunCall for a program that takes pictures: it gives back
// the whole result of a tool whose results may hold them (PartsTool),
// where RunCall and Run give the text and "[image]". All that is said
// there of failures is so here: they are text. It fits engine.Config's
// RunOutput. Lesson 59.
func (r *Registry) RunOutput(ctx context.Context, call codexapi.Item) (out codexapi.Result, success bool) {
	fail := func(format string, args ...any) (codexapi.Result, bool) {
		return codexapi.Result{Text: "error: " + fmt.Sprintf(format, args...)}, false
	}
	e, c, wrong := r.find(ctx, call)
	if wrong != "" {
		return fail("%s", wrong)
	}
	defer func() {
		if v := recover(); v != nil {
			out, success = fail("%s panicked: %v", call.QualifiedName(), v)
		}
	}()
	if fits := c.Turn.Fits; fits != nil { // Lesson 106: what a script calls has no part, and Truncation goes for it
		c.Turn.Truncation = fits(call.CallID)
	}
	var err error
	if p, ok := as[PartsTool](e.tool); ok { // Lesson 59
		out, err = p.HandleParts(ctx, c)
	} else {
		out.Text, err = e.tool.Handle(ctx, c)
	}
	var told *Failure
	if errors.As(err, &told) { // Lesson 70
		return told.Result, false
	}
	if err != nil {
		return fail("%v", err)
	}
	return out, true
}

// find is the tool that call is for, and the call as it gets it; or what is
// wrong with it, which the model reads after "error: ".
func (r *Registry) find(ctx context.Context, call codexapi.Item) (e entry, c Call, wrong string) {
	fail := func(format string, args ...any) (entry, Call, string) {
		return entry{}, Call{}, fmt.Sprintf(format, args...)
	}
	name := call.Name
	if call.Type == "tool_search_call" { // Lesson 65: it says in its type what it calls
		name = codexapi.ToolSearchTool
	}
	e, ok := r.tools[keyOf(call.Namespace, name)]
	if !ok {
		if gone := TurnOf(ctx).Gone; gone != nil && gone(call.Namespace, call.Name) { // Lesson 67
			return fail(noLonger, call.QualifiedName())
		}
		return fail("unknown tool %s", call.QualifiedName())
	}
	freeform := call.Type == "custom_tool_call" // Lesson 56
	switch {
	case (call.Type == "tool_search_call") != (e.fn.Type == codexapi.ToolSearchTool):
		// A server that does not know the tool may have the model call it
		// as a function, whose result cannot give it tools. Codex fails the
		// turn there (issue 20574).
		return fail("%s was called as a %s, which it is not", call.QualifiedName(), call.Type)
	case freeform && e.fn.Type != "custom" && e.fn.Freeform == nil:
		return fail("%s takes JSON arguments, not text: call it as a function", call.QualifiedName())
	case !freeform && e.fn.Type == "custom":
		return fail("%s takes text, not JSON arguments: call it as a custom tool", call.QualifiedName())
	}
	schema := e.fn.Parameters
	if len(e.fn.FullParameters) > 0 {
		schema = e.fn.FullParameters // Lesson 48: the whole schema, not the cut-down one sent
	}
	if len(schema) > 0 && json.Valid([]byte(call.Arguments)) {
		if err := jsonschema.Validate(schema, json.RawMessage(call.Arguments)); err != nil {
			return fail("the arguments do not fit the schema of %s:\n%v", call.QualifiedName(), err)
		}
	}
	return e, Call{ID: call.CallID, Namespace: call.Namespace, Name: name, Arguments: call.Arguments,
		Turn:     TurnOf(ctx), // Lesson 50: what the session put in the turn's context
		Freeform: freeform, Input: call.Input}, ""
}

// Parallel says whether calls to the tool named may run alongside other
// calls: whether the tool says so (Concurrent). A name not here runs
// alone, as in Codex (tool_supports_parallel). Parallel fits
// engine.Config's Parallel. The name is a call's QualifiedName:
// "tickets.search" for a tool in a namespace (Lesson 47).
func (r *Registry) Parallel(name string) bool {
	namespace, fn, ok := strings.Cut(name, ".")
	if !ok {
		namespace, fn = "", name
	}
	e, ok := r.tools[keyOf(namespace, fn)]
	return ok && supportsParallel(e.tool)
}

// FinishesOnCancel says whether the tool named finishes its calls itself
// when the turn is stopped (Finisher), the namespaced name as Parallel
// takes it. A name not here does not. It fits engine.Config's
// FinishesOnCancel. Lesson 49.
func (r *Registry) FinishesOnCancel(name string) bool {
	namespace, fn, ok := strings.Cut(name, ".")
	if !ok {
		namespace, fn = "", name
	}
	e, ok := r.tools[keyOf(namespace, fn)]
	return ok && finishesOnCancel(e.tool)
}

// MakesCalls says whether the tool named has other calls run, or waits for
// some (Caller), the namespaced name as Parallel takes it. A name not here
// does not. It fits engine.Config's MakesCalls. Lesson 72.
func (r *Registry) MakesCalls(name string) bool {
	namespace, fn, ok := strings.Cut(name, ".")
	if !ok {
		namespace, fn = "", name
	}
	e, ok := r.tools[keyOf(namespace, fn)]
	return ok && makesCalls(e.tool)
}
