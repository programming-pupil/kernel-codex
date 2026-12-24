package engine_test

import (
	"context"
	"testing"

	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestParallelToolCallsSent: Config.ParallelToolCalls goes with every
// request of the turn, unlike a ToolChoice that makes the model call;
// nil leaves it out. Lesson 49.
func TestParallelToolCallsSent(t *testing.T) {
	no := false
	for _, v := range []*bool{nil, &no} {
		m := modeltest.New(t, modeltest.Calls(open("call_1", "A")), modeltest.Calls(open("call_2", "Z")),
			modeltest.Answer("A 里有纸条，Z 不存在。"))
		cfg, _ := newTurn(m)
		cfg.ParallelToolCalls = v
		if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "A 和 Z 里各有什么？"); err != nil {
			t.Fatal(err)
		}
		for i, p := range m.Prompts() {
			if p.ParallelToolCalls != v {
				t.Errorf("%v: request %d carries %v", v, i+1, p.ParallelToolCalls)
			}
		}
	}
}
