package ask

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func question(id string) Question {
	return Question{ID: id, Header: "Notes", Question: "Which notes?", Options: []Option{{Label: "Both"}, {Label: "None"}}}
}

func TestCheck(t *testing.T) {
	none, blank := question("a"), question("a")
	none.Options, blank.Question = nil, " "
	for _, c := range []struct {
		name string
		qs   []Question
		want string // part of the error; "": none
	}{
		{"one", []Question{question("a")}, ""},
		{"three", []Question{question("a"), question("b"), question("c")}, ""},
		{"nothing", nil, "at least one"},
		{"four", []Question{question("a"), question("b"), question("c"), question("d")}, "at most 3"},
		{"no id", []Question{question("a"), question(" ")}, "no id"},
		{"the same id twice", []Question{question("a"), question("a")}, `two questions have the id "a"`},
		{"no options", []Question{none}, `"a" has no options`},
		{"no question", []Question{blank}, `"a" asks nothing`},
	} {
		err := Check(c.qs)
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: Check = %v, want an error with %q", c.name, err, c.want)
		}
	}
}

// TestAccept: the answers come in any order, some may be missing, and the
// model reads of every question it asked.
func TestAccept(t *testing.T) {
	qs := []Question{question("a"), question("b"), question("c")}
	got, err := Accept(qs, Answers{"c": {" 只删 <车险> 那条 ", ""}, "a": {"Both", "季度总结先别动"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := (Answers{"a": {"Both", "季度总结先别动"}, "b": {}, "c": {"只删 <车险> 那条"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("Accept = %v, want %v", got, want)
	}
	if want := `{"answers":{"a":{"answers":["Both","季度总结先别动"]},"b":{"answers":[]},"c":{"answers":["只删 <车险> 那条"]}}}`; got.String() != want {
		t.Errorf("the model reads\n%s\nwant\n%s", got, want)
	}
}

// TestAcceptUnknown: an answer to a question nobody asked spoils the rest.
func TestAcceptUnknown(t *testing.T) {
	got, err := Accept([]Question{question("a")}, Answers{"a": {"Both"}, "old": {"None"}})
	if !errors.Is(err, ErrUnknownQuestion) || got != nil || !strings.Contains(err.Error(), `"old"`) {
		t.Errorf("Accept = %v, %v; want ErrUnknownQuestion naming old", got, err)
	}
}

func TestAnswered(t *testing.T) {
	for _, c := range []struct {
		a    Answers
		want bool
	}{{nil, false}, {Answers{"a": {}, "b": {}}, false}, {Answers{"a": {}, "b": {"x"}}, true}} {
		all, err := Accept([]Question{question("a"), question("b")}, c.a)
		if err != nil || all.Answered() != c.want {
			t.Errorf("Answered(%v) = %v, %v; want %v", c.a, all.Answered(), err, c.want)
		}
	}
}
