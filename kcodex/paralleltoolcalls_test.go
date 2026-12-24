package kcodex_test

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestAgentNoParallelToolCalls, at both layers: with NoParallelToolCalls
// every request says false; without, the field is left out. Lesson 49.
func TestAgentNoParallelToolCalls(t *testing.T) {
	for _, l := range kcodextest.Layers {
		for _, off := range []bool{false, true} {
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{NoParallelToolCalls: off},
				Files: map[string]string{"a.txt": "42\n"}},
				modeltest.Calls(modeltest.Call("c1", "read_file", `{"path":"a.txt"}`)),
				modeltest.Answer("a.txt 里是 42。"))
			if _, err := h.Run("a.txt 里是什么？"); err != nil {
				t.Fatal(err)
			}
			for i, p := range h.Prompts() {
				switch v := p.ParallelToolCalls; {
				case off && (v == nil || *v):
					t.Errorf("%s off: request %d carries %v, want false", l, i+1, v)
				case !off && v != nil:
					t.Errorf("%s: request %d carries %v, want none", l, i+1, *v)
				}
			}
		}
	}
}
