package apitest_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 33: a warmup gets an id and no output, takes no reply of the
// script, and the next request carries on from it with only what is new.
// The model sees the whole input, the warmup's first.
func TestWebsocketWarmup(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("hi there"))
	sock := connect(t, wsClient(s))
	rules := codexapi.DeveloperMessage("rules")
	evs, err := ask(t, sock, codexapi.ResponsesRequest{Model: "m", Input: []codexapi.Item{rules}, Warmup: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 {
		t.Fatalf("warmup events %#v, want created and completed", evs)
	}
	warm := lastID(evs)
	if !strings.HasPrefix(warm, "resp_warm_") {
		t.Fatalf("warmup id %q", warm)
	}
	hi := codexapi.UserMessage("hi")
	if _, err := ask(t, sock, codexapi.ResponsesRequest{Model: "m", PreviousResponseID: warm,
		Input: []codexapi.Item{hi}}); err != nil {
		t.Fatal(err)
	}
	ps := s.Prompts()
	if len(ps) != 1 || !reflect.DeepEqual(ps[0].Input, []codexapi.Item{rules, hi}) {
		t.Fatalf("prompts %#v, want one, the warmup's input then the new message", ps)
	}
	var warmups, carried int
	for _, r := range s.Requests() {
		if r.Warmup {
			warmups++
		}
		if r.PreviousResponseID == warm && len(r.Input) == 1 {
			carried++
		}
	}
	if warmups != 1 || carried != 1 {
		t.Fatalf("%d warmups, %d carried on from it; want 1 and 1", warmups, carried)
	}
}
