package kcodex_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 68: what the model gets to know of the time, and how it waits.

// plant is a clock of the program's own: it stands at a time of its own.
type plant struct{ at time.Time }

func (p plant) Now() (time.Time, error)                    { return p.at, nil }
func (p plant) Sleep(context.Context, time.Duration) error { return nil }

func clockCall(id, name, arguments string) codexapi.Item {
	it := modeltest.Call(id, name, arguments)
	it.Namespace = "clock"
	return it
}

func outputs(ps []model.Prompt) []string {
	var out []string
	for _, it := range ps[len(ps)-1].Input {
		if it.Type == "function_call_output" {
			out = append(out, it.Output)
		}
	}
	return out
}

// TestCurrTimeInTurn: the model reads the time of Config.Clock; a model
// whose catalog entry does not list clock is not given the tool, and one
// that calls it all the same, for it has seen it called, is answered.
func TestCurrTimeInTurn(t *testing.T) {
	for _, tt := range []struct {
		model string
		given bool
	}{{"gpt-6-luna", true}, {"gpt-5.5", false}} {
		h := kcodextest.NewWith(t, kcodextest.Options{Config: kcodex.Config{
			ModelName: tt.model, Tools: []kcodex.Tool{kcodex.CurrTime()},
			Clock: plant{time.Date(2031, 5, 6, 7, 8, 9, 0, time.UTC)},
		}}, modeltest.Calls(clockCall("c1", "curr_time", "{}")), modeltest.Answer("七点零八。"))
		if _, err := h.Run("几点了？"); err != nil {
			t.Fatal(err)
		}
		if given := len(h.Prompts()[0].Tools) == 1; given != tt.given {
			t.Errorf("%s: the tools are %+v", tt.model, h.Prompts()[0].Tools)
		}
		if got, want := outputs(h.Prompts()), []string{"It is 2031-05-06 07:08:09 UTC."}; !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", tt.model, got, want)
		}
	}
}
