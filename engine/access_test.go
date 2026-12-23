package engine_test

import (
	"context"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestAccessProgramEachRequest: the turn's access program goes with each
// of its requests, the one sent again after a 500 included, and
// RequestSent says it. Lesson 37.
func TestAccessProgramEachRequest(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(open("call_1", "C")),
		modeltest.Fail(&codexapi.APIError{StatusCode: 500, Message: "boom"}),
		modeltest.Answer("数字是 7319。"),
	)
	cfg, _ := newTurn(m)
	cfg.AccessProgram, cfg.Retry = codexapi.ProgramDaybreakBlue, quick
	var said []string
	cfg.Notify = func(ev engine.Event) {
		if s, ok := ev.(engine.RequestSent); ok {
			said = append(said, s.AccessProgram)
		}
	}
	if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "C 盒子里是什么？"); err != nil {
		t.Fatal(err)
	}
	ps := m.Prompts()
	if len(ps) != 3 || len(said) != 3 {
		t.Fatalf("%d requests, %d RequestSent", len(ps), len(said))
	}
	for i, p := range ps {
		if p.AccessProgram != "daybreak_blue" || said[i] != "daybreak_blue" {
			t.Errorf("request %d: sent %q, said %q", i+1, p.AccessProgram, said[i])
		}
	}
}
