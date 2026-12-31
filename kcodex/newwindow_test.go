package kcodex_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 107: a new context window, for a program with kcodex in it.

// TestNewContextTool: the model asks for one, among other calls. A script cannot: what it has
// done by then would be left behind with it. The entry of a model may say in other words what
// the tool is for, and the note is asked for all the same.
func TestNewContextTool(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "big", "{}")), modeltest.Answer("好。"),
		modeltest.Calls(modeltest.CustomCall("c2", "exec", `text(typeof tools.new_context)`), modeltest.Call("c3", "new_context", `{"note":"b 还没动。"}`)), modeltest.Answer("好了。"))
	words := "换个窗口。"
	luna, _ := models.BundledCatalog().Find("gpt-6-luna")
	luna.ModelMessages.Tools.ContextManagement.NewContext = &models.ToolMessage{Description: &words}
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Catalog: &models.Catalog{Models: []models.Info{luna}}, ToolMode: kcodex.ToolModeCodeMode,
		Tools: []kcodex.Tool{big(), kcodex.NewContext(), kcodex.CodeMode()}})
	if err != nil {
		t.Fatal(err)
	}
	closedAtEnd(t, a)
	s := a.Start(t.Context())
	if _, err := s.Run(t.Context(), "看看", nil); err != nil {
		t.Fatal(err)
	}
	var anew []kcodex.NewWindow
	if _, err := s.Run(t.Context(), "换个新窗口，改 b", func(ev kcodex.Event) {
		if ev, ok := ev.(kcodex.Compacted); ok && ev.New != nil {
			anew = append(anew, *ev.New)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(anew, []kcodex.NewWindow{{Note: "b 还没动。", Answers: 1, Calls: 1}}) {
		t.Errorf("%+v", anew)
	}
	ps := m.Prompts()
	if i := slices.IndexFunc(ps[0].Tools, func(d codexapi.Tool) bool { return d.Name == "new_context" }); i < 0 || ps[0].Tools[i].Description != words || !strings.Contains(string(ps[0].Tools[i].Parameters), `"note"`) {
		t.Errorf("the model is given %+v", ps[0].Tools)
	}
	for _, it := range ps[3].Input {
		if it.IsToolOutput() && it.CallID == "c2" && !strings.Contains(it.Result().String(), "undefined") {
			t.Errorf("a script has %q", it.Result())
		}
		if it.CallID == "c1" {
			t.Error("the call from before is still there")
		}
	}
}

// TestNewWindowOfTheProgram: the program starts one, and a rollback has the long one back.
func TestNewWindowOfTheProgram(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "big", "{}")), modeltest.Answer("好。"), modeltest.Answer("好了。"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Tools: []kcodex.Tool{big()}, SessionsDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	closedAtEnd(t, a)
	s := a.Start(t.Context())
	if _, err := s.NewWindow(t.Context(), nil); !errors.Is(err, kcodex.ErrNothingToLeave) {
		t.Errorf("at the start: %v", err)
	}
	if _, err := s.Run(t.Context(), "看看", nil); err != nil {
		t.Fatal(err)
	}
	done, err := s.NewWindow(t.Context(), nil)
	if err != nil || done.New == nil || !done.New.ByUser || done.New.Calls != 1 || done.Said != 1 {
		t.Fatalf("%+v, %v", done, err)
	}
	if _, err := s.NewWindow(t.Context(), nil); !errors.Is(err, kcodex.ErrNothingToLeave) {
		t.Errorf("at once again: %v", err)
	}
	if s, err = a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(t.Context(), "再看看", nil); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(m.Prompts()[2].Input, func(it codexapi.Item) bool { return it.CallID == "c1" && it.IsToolOutput() }) {
		t.Error("rolled back, what was done is still gone")
	}
}
