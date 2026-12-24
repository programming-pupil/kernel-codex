package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 64: a call of web.run goes to the turn's Search with what the
// model wrote; its answer, or its error, is the call's. A call that asks
// for nothing, as the description says to make after a mistake, asks
// nobody; one that does not fit the schema neither.
func TestWebRun(t *testing.T) {
	r := tools.MustRegistry(tools.WebRun())
	var asked []codexapi.SearchCommands
	search := func(_ context.Context, c codexapi.SearchCommands) (string, error) {
		asked = append(asked, c)
		if len(c.Open) > 0 {
			return "", errors.New("no such page")
		}
		return "found", nil
	}
	run := func(turn tools.Turn, args string) string {
		out, _ := r.RunCall(tools.WithTurn(context.Background(), turn), codexapi.Item{Type: "function_call", CallID: "c1", Namespace: "web", Name: "run", Arguments: args})
		return out
	}
	with := tools.Turn{Search: search}
	for args, want := range map[string]string{
		`{"search_query":[{"q":"wal"}]}`:       "found",
		`{"open":[{"ref_id":"turn0search0"}]}`: "error: no such page",
		`{"search_query":[{"q":""}]}`:          "Nothing was asked for, so nothing was looked up.",
		`{}`:                                   "Nothing was asked for, so nothing was looked up.",
	} {
		if got := run(with, args); got != want {
			t.Errorf("%s: %q, want %q", args, got, want)
		}
	}
	if len(asked) != 2 {
		t.Errorf("asked %+v", asked)
	}
	if got := run(with, `{"search_query":[{"query":"wal"}]}`); !strings.HasPrefix(got, "error: ") || !strings.Contains(got, "q") || len(asked) != 2 {
		t.Errorf("a query with no q: %q", got)
	}
	if got := run(tools.Turn{}, `{"search_query":[{"q":"wal"}]}`); got != "error: there is no web search in this session" {
		t.Errorf("no search: %q", got)
	}
}

// The tool as a request has it: in its namespace, not strict, in Codex's
// words; its calls run alongside others.
func TestWebRunSpec(t *testing.T) {
	r := tools.MustRegistry(tools.WebRun())
	ns := r.Specs()[0]
	if ns.Type != "namespace" || ns.Name != "web" || ns.Description != "Tools in the web namespace." || len(ns.Tools) != 1 {
		t.Fatalf("%+v", ns)
	}
	fn := ns.Tools[0]
	if fn.Name != "run" || fn.Strict || !strings.HasPrefix(fn.Description, "Tool for accessing the internet.") || strings.Contains(string(fn.Parameters), "literature") {
		t.Errorf("%s %v %.60q", fn.Name, fn.Strict, fn.Description)
	}
	if b := string(fn.Parameters); strings.ContainsAny(b, "\n\t") || strings.Contains(b, `": `) {
		t.Errorf("blanks in the schema: %.80s", b)
	}
	if !r.Parallel("web.run") {
		t.Error("runs alone")
	}
}

// What the schema tells the model to write is what SearchCommands reads,
// field by field: a field read under another name would be dropped
// without a word.
func TestWebRunSchemaIsWhatIsRead(t *testing.T) {
	var schema object
	if err := json.Unmarshal(tools.MustRegistry(tools.WebRun()).Specs()[0].Tools[0].Parameters, &schema); err != nil {
		t.Fatal(err)
	}
	schema.fits(t, "", reflect.TypeFor[codexapi.SearchCommands]())
}

type object struct {
	Type       string            `json:"type"`
	Properties map[string]object `json:"properties"`
	Required   []string          `json:"required"`
	Items      *object           `json:"items"`
}

func (o object) fits(t *testing.T, at string, typ reflect.Type) {
	t.Helper()
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	kind := map[string]reflect.Kind{"object": reflect.Struct, "array": reflect.Slice, "string": reflect.String, "integer": reflect.Int}[o.Type]
	if typ.Kind() != kind {
		t.Errorf("%s: a %s is read as %s", at, o.Type, typ)
		return
	}
	if o.Items != nil {
		o.Items.fits(t, at+"[]", typ.Elem())
	}
	if kind != reflect.Struct {
		return
	}
	left := map[string]bool{}
	for f := range o.Properties {
		left[f] = true
	}
	for i := range typ.NumField() {
		name, opts, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if !left[name] {
			t.Errorf("%s.%s is read, and is not in the schema", at, name)
			continue
		}
		delete(left, name)
		if must := opts != "omitempty"; must != slices.Contains(o.Required, name) {
			t.Errorf("%s.%s: sent always is %v, required is %v", at, name, must, !must)
		}
		o.Properties[name].fits(t, at+"."+name, typ.Field(i).Type)
	}
	for f := range left {
		t.Errorf("%s.%s is in the schema, and nothing reads it", at, f)
	}
}
