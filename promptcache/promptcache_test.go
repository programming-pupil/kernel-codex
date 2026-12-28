package promptcache

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// The kitchen of the lesson: what a session of it sends.
func say(role, text string) codexapi.Item {
	if role == "developer" {
		return codexapi.DeveloperMessage(text)
	}
	return codexapi.UserMessage(text)
}

func call(id string) codexapi.Item {
	return codexapi.Item{Type: "function_call", CallID: id, Name: "stock", Arguments: `{"dish":"鱼"}`}
}

func output(id, text string) codexapi.Item { return codexapi.FunctionCallOutput(id, text) }

func request(input ...codexapi.Item) codexapi.ResponsesRequest {
	return codexapi.ResponsesRequest{Model: "gpt-6-luna", Stream: true, Input: input,
		Tools:     []codexapi.Tool{{Type: "function", Name: "stock", Description: "Says how much is left."}},
		Reasoning: &codexapi.Reasoning{Effort: "low"}}
}

func names(ss []Setting) []string {
	var out []string
	for _, s := range ss {
		out = append(out, s.Name)
	}
	return out
}

func TestCompare(t *testing.T) {
	first := []codexapi.Item{say("developer", "你是跑堂。"), say("user", "鱼还有吗？"), call("1"), output("1", "3 条")}
	with := func(change func(*codexapi.ResponsesRequest)) codexapi.ResponsesRequest {
		r := request(slices.Clone(first)...)
		change(&r)
		return r
	}
	for _, tt := range []struct {
		name       string
		change     func(*codexapi.ResponsesRequest)
		settings   []string
		same, lost int
	}{
		{"again", func(*codexapi.ResponsesRequest) {}, nil, 4, 0},
		{"more at the end", func(r *codexapi.ResponsesRequest) { r.Input = append(r.Input, say("user", "来一条")) }, nil, 4, 0},
		{"a word in the instructions", func(r *codexapi.ResponsesRequest) { r.Input[0] = say("developer", "你是掌柜。") }, nil, 0, 4},
		{"a space in a result", func(r *codexapi.ResponsesRequest) { r.Input[3] = output("1", "3 条 ") }, nil, 3, 1},
		{"one more item in the middle", func(r *codexapi.ResponsesRequest) { r.Input = slices.Insert(r.Input, 2, say("user", "快")) }, nil, 2, 2},
		{"shorter", func(r *codexapi.ResponsesRequest) { r.Input = r.Input[:2] }, nil, 2, 2},
		{"a tool's description", func(r *codexapi.ResponsesRequest) {
			r.Tools = []codexapi.Tool{{Type: "function", Name: "stock", Description: "Says how many are left."}}
		}, []string{"tools"}, 4, 0},
		{"another effort, another model", func(r *codexapi.ResponsesRequest) {
			r.Model, r.Reasoning = "gpt-6.2-sol", &codexapi.Reasoning{Effort: "high"}
		}, []string{"model", "reasoning"}, 4, 0},
		{"who asks", func(r *codexapi.ResponsesRequest) { r.ClientMetadata = map[string]string{"turn_id": "2"} }, nil, 4, 0},
		{"no tools, twice said", func(r *codexapi.ResponsesRequest) { r.Tools = []codexapi.Tool{} }, []string{"tools"}, 4, 0},
	} {
		d := Compare(request(first...), with(tt.change))
		if !slices.Equal(names(d.Settings), tt.settings) || d.Same != tt.same || d.Lost != tt.lost {
			t.Errorf("%s: %v changed, %d the same, %d lost; want %v, %d, %d", tt.name, names(d.Settings), d.Same, d.Lost,
				tt.settings, tt.same, tt.lost)
		}
		if want := len(tt.settings) == 0 && tt.lost == 0; d.OnlyAdds() != want {
			t.Errorf("%s: OnlyAdds is %t", tt.name, !want)
		}
	}
	// Left out and empty are one thing on the wire.
	a, b := request(), request()
	a.Tools, b.Tools = nil, []codexapi.Tool{}
	if d := Compare(a, b); len(d.Settings) > 0 {
		t.Errorf("no tools and an empty list of them: %+v", d.Settings)
	}
}

// TestCompareAllFields: a field of the request that is not what it was is
// told of, whichever it is, also one that a later lesson adds: unless it is
// named in notCompared, or is no part of the body.
func TestCompareAllFields(t *testing.T) {
	typ := reflect.TypeFor[codexapi.ResponsesRequest]()
	seen := 0
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		var a, b codexapi.ResponsesRequest
		reflect.ValueOf(&b).Elem().Field(i).Set(something(t, typ.Field(i).Type))
		got := names(Compare(a, b).Settings)
		var want []string
		if name != "-" && !slices.Contains(notCompared, name) {
			want = []string{name}
			seen++
		}
		if typ.Field(i).Name == "ResponsesLite" {
			want = []string{"responses_lite"}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v changed, want %v", typ.Field(i).Name, got, want)
		}
	}
	if seen < 10 {
		t.Errorf("%d fields compared: is the body still made of these tags?", seen)
	}
}

// something is a value of type t that is not its zero.
func something(t *testing.T, typ reflect.Type) reflect.Value {
	t.Helper()
	v := reflect.New(typ).Elem()
	switch typ.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.String:
		v.SetString("x")
	case reflect.Pointer:
		v.Set(reflect.New(typ.Elem()))
		if typ.Elem() == reflect.TypeFor[codexapi.ToolChoice]() {
			v.Set(reflect.ValueOf(&codexapi.ToolChoice{Mode: "none"}))
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(typ, 1, 1))
	case reflect.Map:
		v.Set(reflect.MakeMap(typ))
		v.SetMapIndex(reflect.ValueOf("x"), reflect.Zero(typ.Elem()))
	default:
		t.Fatalf("a field of kind %s: teach this test about it", typ.Kind())
	}
	return v
}
