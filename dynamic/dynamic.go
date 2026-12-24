// Package dynamic is the tools a host program gives a session as it
// starts, and runs itself. Lesson 66.
//
// A tools.Tool has two halves, a description and the code that runs a
// call. Of a tool that lives in another process, an editor's extension, a
// till written in Java, there is no code here to link in, and what tools
// there are is known only once that program says so. So the host hands
// over the first half alone, which is data (Tool), and each Call goes out
// to it and comes back as a Result: how, is up to who holds the session.
//
// Codex calls them dynamic tools too: DynamicToolSpec and
// DynamicToolResponse, in protocol/src/dynamic_tools.rs.
package dynamic

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Tool is what a host says of a tool of its own, or of a namespace of
// them. The JSON is Codex's (DynamicToolSpec), in the messages of its app
// server and in the first line of a session's file: a host that writes it
// for one can give it to the other.
type Tool struct {
	Type        string `json:"type"` // "function" or "namespace"
	Name        string `json:"name"`
	Description string `json:"description"`
	// InputSchema is the JSON Schema of a function's arguments, written
	// any way the host likes: it is made ready to send as any schema from
	// elsewhere is (tools.PrepareSchema, Lesson 48).
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
	// DeferLoading says of a function that the model may have to look for
	// it, if there are many (tools.Deferred, Lesson 65).
	DeferLoading bool `json:"deferLoading,omitempty"`
	// Tools are a namespace's functions.
	Tools []Tool `json:"tools,omitempty"`
}

// Function is a function tool. schema is JSON.
func Function(name, description, schema string) Tool {
	return Tool{Type: "function", Name: name, Description: description, InputSchema: json.RawMessage(schema)}
}

// Namespace is a namespace holding fns: what one host, or one part of it,
// offers, under one name.
func Namespace(name, description string, fns ...Tool) Tool {
	return Tool{Type: "namespace", Name: name, Description: description, Tools: fns}
}

// Call is a call of the model's to one of them.
type Call struct {
	Namespace string          `json:"namespace,omitempty"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"` // a JSON object that fits the tool's schema
}

// String is the tool's name, as errors and people say it: "till.refund".
func (c Call) String() string { return codexapi.QualifiedName(c.Namespace, c.Name) }

// Result is what the host says came of a Call.
type Result struct {
	codexapi.Result
	// Failed says the tool did not do what it was called for; Text says
	// why. The model reads "error: ", then Text, as with any tool that
	// fails.
	Failed bool
}

// Why no Result came, where that means the tool was not run. Whatever else
// ends the wait, the host had the call by then, and may have run it.
var (
	// ErrNobody: nobody here runs the host's tools.
	ErrNobody = errors.New("nobody here runs the tools of a host")
	// ErrNotSent: the turn was stopped before the call went out.
	ErrNotSent = errors.New("the call was not sent")
	// ErrGone: the host took the tool away before the call went out.
	// ErrChanged: it put another of that name in its place. Lesson 67.
	ErrGone    = errors.New("the tool was taken away")
	ErrChanged = errors.New("the tool was replaced by another of its name")
)

// TimeoutError: the host said nothing for as long as the call may take.
type TimeoutError struct{ After time.Duration }

func (e *TimeoutError) Error() string { return fmt.Sprintf("no result within %s", e.After) }

// The server's limits on names, and Codex's on a namespace
// (validate_dynamic_tools, app-server's thread_processor.rs).
const (
	maxName      = 128
	maxNamespace = 64
	maxAbout     = 1024 // characters of a namespace's description
)

// reserved are the namespaces that mean something to OpenAI's models or
// its API already: Codex's RESERVED_RESPONSES_NAMESPACES.
var reserved = map[string]bool{
	"api_tool": true, "browser": true, "computer": true, "container": true, "file_search": true,
	"functions": true, "image_gen": true, "multi_tool_use": true, "python": true, "python_user_visible": true,
	"submodel_delegator": true, "terminal": true, "tool_search": true, "web": true,
}

// Each calls f for each function in ts, with its namespace if it is in
// one, in order.
func Each(ts []Tool, f func(namespace, fn Tool)) {
	for _, t := range ts {
		if t.Type != "namespace" {
			f(Tool{}, t)
			continue
		}
		for _, fn := range t.Tools {
			f(t, fn)
		}
	}
}

// Clone is a copy of ts that later changes to ts do not reach.
func Clone(ts []Tool) []Tool {
	out := slices.Clone(ts)
	for i := range out {
		out[i].InputSchema = slices.Clone(out[i].InputSchema)
		out[i].Tools = Clone(out[i].Tools)
	}
	return out
}

// CheckNamespace says what is wrong with t, a namespace, itself: its
// functions are CheckFunction's. nil: nothing.
func CheckNamespace(t Tool) error {
	if err := checkName(t.Name, maxNamespace); err != nil {
		return err
	}
	switch n := utf8.RuneCountInString(t.Description); {
	case reserved[t.Name]:
		return errors.New("the name is reserved")
	case n > maxAbout:
		return fmt.Errorf("the description has %d characters, at most %d", n, maxAbout)
	case len(t.Tools) == 0:
		return errors.New("a namespace without a tool")
	}
	return nil
}

// CheckFunction says what is wrong with fn, a function, but for its
// schema. nil: nothing.
func CheckFunction(fn Tool) error {
	if fn.Type != "function" {
		return fmt.Errorf("type %q: want function, or namespace around functions", fn.Type)
	}
	return checkName(fn.Name, maxName)
}

// checkName goes by the server's rule, and Codex's: mcp is for the tools
// of MCP servers.
func checkName(name string, most int) error {
	bad := strings.IndexFunc(name, func(c rune) bool {
		return (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '-'
	})
	switch {
	case name == "":
		return errors.New("no name")
	case bad >= 0:
		return errors.New("only letters, digits, _ and - in a name")
	case len(name) > most:
		return fmt.Errorf("a name of %d characters, at most %d", len(name), most)
	case name == "mcp" || strings.HasPrefix(name, "mcp__"):
		return errors.New("the name is reserved")
	}
	return nil
}
