package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// validName is what the Chat Completions reference allows a function name:
// letters, digits, _ and -, at most 64. The Responses reference says
// nothing; kcodex keeps to the stricter rule.
var validName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// TestBuiltinTools holds every built-in tool to the rules a tool must
// keep, so whoever adds one need not remember them. A tool added to
// builtinTools is checked here without a line of new test:
//   - a name the model can call, and a description;
//   - arguments described by an object schema that strict mode accepts:
//     no other properties allowed, every property required (otherwise
//     the API refuses every request that carries the tool);
//   - arguments that are bad come back as an error, never as a panic.
func TestBuiltinTools(t *testing.T) {
	workDir(t)
	root, err := os.OpenRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	reg := builtinTools(root)
	if len(reg.Specs()) == 0 {
		t.Fatal("no built-in tools")
	}
	for _, spec := range reg.Specs() {
		t.Run(spec.Name, func(t *testing.T) {
			if !validName.MatchString(spec.Name) {
				t.Errorf("name %q: use letters, digits, _ and -, at most 64", spec.Name)
			}
			if spec.Type != "function" || strings.TrimSpace(spec.Description) == "" {
				t.Errorf("type %q, description %q: want a function with a description", spec.Type, spec.Description)
			}
			var schema struct {
				Type                 string                     `json:"type"`
				Properties           map[string]json.RawMessage `json:"properties"`
				Required             []string                   `json:"required"`
				AdditionalProperties *bool                      `json:"additionalProperties"`
			}
			if err := json.Unmarshal(spec.Parameters, &schema); err != nil || schema.Type != "object" {
				t.Fatalf("parameters must be an object schema: %s (%v)", spec.Parameters, err)
			}
			if spec.Strict {
				if schema.AdditionalProperties == nil || *schema.AdditionalProperties {
					t.Error("strict: additionalProperties must be false")
				}
				for name := range schema.Properties {
					if !slices.Contains(schema.Required, name) {
						t.Errorf("strict: property %q must be required", name)
					}
				}
			}
			for _, args := range []string{`{"path":`, `[]`, `{"path":7}`} {
				out := reg.Run(context.Background(), codexapi.Item{Type: "function_call", CallID: "call_1", Name: spec.Name, Arguments: args})
				if !strings.HasPrefix(out, "error: ") || strings.Contains(out, "panicked") {
					t.Errorf("arguments %s: %q, want an error that is not a panic", args, out)
				}
			}
		})
	}
}

// TestDebugTurnListsThenReads: with list_dir in the tool list, the model
// looks at the directory first, then reads the file it found there. Every
// request carries both tools, in the same order.
func TestDebugTurnListsThenReads(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Items(modeltest.Message("commentary", "我先看看目录里有什么。"),
			modeltest.Call("call_1", "list_dir", `{"path":"."}`)),
		modeltest.Calls(modeltest.Call("call_2", "read_file", `{"path":"go.mod"}`)),
		modeltest.Answer("go.mod 要求 Go 1.25。"),
	)
	useModel(t, m)
	workDir(t)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "turn", "这个项目要求哪个 Go 版本？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	for _, s := range []string{
		`[4] run list_dir {"path":"."} → 16 bytes`,
		`[6] run read_file {"path":"go.mod"} → 24 bytes`,
		"answer: go.mod 要求 Go 1.25。",
	} {
		if !strings.Contains(stdout.String(), s) {
			t.Errorf("output is missing %q:\n%s", s, stdout.String())
		}
	}
	if n := len(m.Prompts()); n != 3 {
		t.Fatalf("sent %d requests, want 3", n)
	}
	for i, p := range m.Prompts() {
		var names []string
		for _, tool := range p.Tools {
			names = append(names, tool.Name)
		}
		if !slices.Equal(names, []string{"read_file", "list_dir"}) {
			t.Errorf("request %d: tools %v, want [read_file list_dir]", i+1, names)
		}
	}
}

// TestDebugTurnReverseTools: after the turn, the last request goes out
// three times more with the same input: as it was, with the tools
// reversed, reversed again; the cached tokens of each reply are printed.
// The fake answers right away, so the last request is the first; it
// reports 900 of 1000 tokens cached, then none, then 900 again.
func TestDebugTurnReverseTools(t *testing.T) {
	m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		u := &codexapi.Usage{InputTokens: 1000}
		if n == 2 || n == 4 {
			u.InputTokensDetails.CachedTokens = 900
		}
		r := modeltest.Answer("go.mod 要求 Go 1.25。")
		r.Events[len(r.Events)-1] = codexapi.Completed{Usage: u}
		return r
	})
	useModel(t, m)
	workDir(t)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "turn", "-x", "reverse-tools", "这个项目要求哪个 Go 版本？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	prompts := m.Prompts()
	if len(prompts) != 4 {
		t.Fatalf("sent %d requests, want 4", len(prompts))
	}
	for i, want := range [][]string{{"read_file", "list_dir"}, {"read_file", "list_dir"}, {"list_dir", "read_file"}, {"list_dir", "read_file"}} {
		var names []string
		for _, tool := range prompts[i].Tools {
			names = append(names, tool.Name)
		}
		if !slices.Equal(names, want) {
			t.Errorf("request %d: tools %v, want %v", i+1, names, want)
		}
		in, _ := json.Marshal(prompts[i].Input)
		first, _ := json.Marshal(prompts[0].Input)
		if string(in) != string(first) {
			t.Errorf("request %d: the input differs from the last request of the turn", i+1)
		}
	}
	for _, s := range []string{
		"again, same order [read_file list_dir]: input 1000 (cached 900)",
		"again, tools reversed [list_dir read_file]: input 1000 (cached 0)",
		"again, reversed again [list_dir read_file]: input 1000 (cached 900)",
	} {
		if !strings.Contains(stdout.String(), s) {
			t.Errorf("output is missing %q:\n%s", s, stdout.String())
		}
	}
	var out bytes.Buffer
	if code := run([]string{"debug", "turn", "-x", "shuffle", "问"}, &out, &out); code != 2 || !strings.Contains(out.String(), `unknown experiment "shuffle"`) {
		t.Errorf("an unknown experiment: exit code %d, output %q", code, out.String())
	}
}
