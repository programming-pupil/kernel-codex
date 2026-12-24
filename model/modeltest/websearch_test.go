package modeltest

import (
	"errors"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// TestSearchItems: the items say what a real one's action says.
func TestSearchItems(t *testing.T) {
	for want, it := range map[string]codexapi.Item{
		"go 1.27 (+1 more)":  Search("go 1.27", "golang 1.27"),
		"https://go.dev/dl/": OpenPage("https://go.dev/dl/"),
	} {
		if got := websearch.Describe(it); got != want || it.ID == "" || it.Status != "completed" {
			t.Errorf("%+v: %q, want %q", it, got, want)
		}
	}
}

// TestSearchError: a search in the input wants the tool among the tools.
// Without, the reply starts, and is an error: no reply of the script is
// used up.
func TestSearchError(t *testing.T) {
	tool := codexapi.HostedWebSearch(codexapi.WebSearch{})
	m := New(t, Answer("ok"), Answer("ok"))
	for _, tt := range []struct {
		name   string
		input  []codexapi.Item
		tools  []codexapi.Tool
		refuse bool
	}{
		{"searched, no tools", []codexapi.Item{user("hi"), Search("q")}, nil, true},
		{"searched, another tool", []codexapi.Item{user("hi"), Search("q")}, []codexapi.Tool{{Type: "function", Name: "web_search"}}, true},
		{"searched, with the tool", []codexapi.Item{user("hi"), Search("q")}, []codexapi.Tool{tool}, false},
		{"not searched", []codexapi.Item{user("hi")}, nil, false},
	} {
		_, err := askWith(t, m, tt.tools, tt.input...)
		var se *codexapi.StreamError
		if errors.As(err, &se) != tt.refuse || !tt.refuse && err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
}

func askWith(t *testing.T, m *Model, tools []codexapi.Tool, input ...codexapi.Item) (*codexapi.Response, error) {
	t.Helper()
	s, err := m.Stream(t.Context(), model.Prompt{Model: "m", Input: input, Tools: tools})
	if err != nil {
		return nil, err
	}
	return model.Collect(s)
}
