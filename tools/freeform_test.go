package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

// calc is a custom tool with a grammar: sums of whole numbers.
var calcSpec = codexapi.CustomTool("calc", "Adds and subtracts whole numbers.",
	&codexapi.ToolFormat{Type: "grammar", Syntax: "lark", Definition: "start: INT ((\"+\" | \"-\") INT)*\nINT: /[0-9]+/\n"})

func calc(_ context.Context, input string) (string, error) {
	var sum, n int
	sign := 1
	for _, c := range input + "+" {
		switch {
		case '0' <= c && c <= '9':
			n = n*10 + int(c-'0')
		case c == '+' || c == '-':
			sum, n = sum+sign*n, 0
			sign = 44 - int(c) // '+' is 43, '-' 45
		default:
			return "", fmt.Errorf("%q is not a sum", input)
		}
	}
	return fmt.Sprint(sum), nil
}

// A tool whose input is text of its own kind: the model writes 12+30-2,
// not {"expr":"12+30-2"}.
func ExampleFreeform() {
	reg := tools.MustRegistry(tools.Freeform(calcSpec, calc))
	spec, _ := json.Marshal(reg.Specs()[0])
	fmt.Println(string(spec))
	call := codexapi.Item{Type: "custom_tool_call", CallID: "call_1", Name: "calc", Input: "12+30-2"}
	fmt.Println(reg.Run(context.Background(), call))
	// Output:
	// {"type":"custom","name":"calc","description":"Adds and subtracts whole numbers.","format":{"type":"grammar","syntax":"lark","definition":"start: INT ((\"+\" | \"-\") INT)*\nINT: /[0-9]+/\n"}}
	// 40
}

// TestFreeformCalls: a call reaches the tool the way it was made, or not
// at all. note is one tool with two forms; only a function's arguments
// are held to the schema.
func TestFreeformCalls(t *testing.T) {
	custom := codexapi.CustomTool("note", "d", nil)
	both := codexapi.FunctionTool("note", "d",
		json.RawMessage(`{"type":"object","properties":{"input":{"type":"string"}},"required":["input"],"additionalProperties":false}`))
	both.Freeform = &custom
	reg := tools.MustRegistry(twoForms{both}, tools.Freeform(calcSpec, calc),
		twoForms{codexapi.Tool{Type: "function", Name: "look"}})
	for _, tt := range []struct {
		name string
		call codexapi.Item
		want string
		ok   bool
	}{
		{"text", modeltest.CustomCall("c", "note", "{\"a\": 1}\n"), "text \"{\\\"a\\\": 1}\\n\", arguments \"\"", true},
		{"arguments", modeltest.Call("c", "note", `{"input":"a"}`), `text "", arguments "{\"input\":\"a\"}"`, true},
		{"arguments that do not fit", modeltest.Call("c", "note", `{}`), "error: the arguments do not fit the schema of note", false},
		{"text the tool refuses", modeltest.CustomCall("c", "calc", "1*2"), `error: "1*2" is not a sum`, false},
		{"text for a function", modeltest.CustomCall("c", "look", "."),
			"error: look takes JSON arguments, not text: call it as a function", false},
		{"arguments for a custom tool", modeltest.Call("c", "calc", `{"input":"1"}`),
			"error: calc takes text, not JSON arguments: call it as a custom tool", false},
		{"no such tool", modeltest.CustomCall("c", "apply_patch", "x"), "error: unknown tool apply_patch", false},
	} {
		if out, ok := reg.RunCall(t.Context(), tt.call); !strings.HasPrefix(out, tt.want) || ok != tt.ok {
			t.Errorf("%s: %q, %v; want %q, %v", tt.name, out, ok, tt.want, tt.ok)
		}
	}
}

// twoForms says how it was called.
type twoForms struct{ spec codexapi.Tool }

func (t twoForms) Spec() codexapi.Tool { return t.spec }
func (twoForms) Handle(_ context.Context, c tools.Call) (string, error) {
	if c.Freeform != (c.Input != "") {
		return "", errors.New("Freeform does not say which form the call has")
	}
	return fmt.Sprintf("text %q, arguments %q", c.Input, c.Arguments), nil
}

// TestCheckFreeform: a grammar the server would answer with a 500, naming
// nothing, is found before the first request; one it takes is let be.
func TestCheckFreeform(t *testing.T) {
	lark := func(def string) *codexapi.ToolFormat {
		return &codexapi.ToolFormat{Type: "grammar", Syntax: "lark", Definition: def}
	}
	for _, tt := range []struct {
		name   string
		format *codexapi.ToolFormat
		want   string // in the error; "": none
	}{
		{"any text", nil, ""},
		{"a regex", &codexapi.ToolFormat{Type: "grammar", Syntax: "regex", Definition: `^\d+$`}, ""},
		{"another syntax", &codexapi.ToolFormat{Type: "grammar", Syntax: "gbnf", Definition: "root ::= x"}, `syntax "gbnf"`},
		{"not a grammar", &codexapi.ToolFormat{Type: "text"}, "format text"},
		{"empty", lark(" \n"), "an empty grammar"},
		{"no start", lark("begin: \"a\""), "no rule named start"},
		{"a rule missing", lark("start: head line+ tail?\nhead: \"tail: x\" LF // body\nline: /[a-z]+/ LF -> row\n%import common.LF"),
			"does not define: tail"},
		{"two missing", lark("start: a b a\n"), "does not define: a, b"},
		{"imports, aliases, priorities", lark("%import common (LF, INT)\n%import common.WS -> SPACE\n%ignore SPACE\n" +
			"start: item~1..3 | [rest]\n  | \"no \\\" rule\"i LF -> none\n?item.2: INT\n!rest: /a\\/b/i"), ""},
		{"LLGuidance's own", lark("start: obj\nobj: %json {\"type\": \"object\"}"), ""},
	} {
		err := tools.Check(codexapi.CustomTool("t", "", tt.format))
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: %v, want %q", tt.name, err, tt.want)
		}
	}
	// A function's other form is checked too, and is the same tool.
	for _, free := range []codexapi.Tool{codexapi.CustomTool("other", "", nil), codexapi.CustomTool("f", "", lark("x: y")),
		codexapi.FunctionTool("f", "", nil)} {
		fn := codexapi.Tool{Type: "function", Name: "f", Freeform: &free}
		if tools.Check(fn) == nil {
			t.Errorf("a function f with the freeform %+v is taken", free)
		}
	}
}

// TestFreeformNotSent: a function's other form stays at home, in a
// namespace too.
func TestFreeformNotSent(t *testing.T) {
	custom := codexapi.CustomTool("note", "SECOND", nil)
	fn := codexapi.Tool{Type: "function", Name: "note", Freeform: &custom}
	b, err := json.Marshal([]codexapi.Tool{fn, codexapi.NamespaceTool("ns", "", fn)})
	if err != nil || strings.Contains(string(b), "SECOND") || strings.Contains(strings.ToLower(string(b)), "freeform") {
		t.Errorf("sent: %s (%v)", b, err)
	}
}
