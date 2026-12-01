package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestRun runs the program on a fake model: in each session, the model
// notes its answer, then gives it.
func TestRun(t *testing.T) {
	reply := func(_ int, p model.Prompt) modeltest.Reply {
		var q string
		noted := false
		for _, it := range p.Input {
			switch {
			case it.Type == "message" && it.Role == "user":
				q = it.Content[0].Text
			case it.Type == "function_call_output":
				noted = true
			}
		}
		if !noted {
			return modeltest.Calls(modeltest.Call("note-"+q, "note", `{"text":"记下：`+q+`"}`))
		}
		return modeltest.Answer("答：" + q)
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var out bytes.Buffer
	cfg := kcodex.Config{Model: modeltest.NewFunc(t, reply), ModelName: "gpt-6-luna", MaxTurns: 2}
	if code := run(t.Context(), cfg, root, &out, questions); code != 0 {
		t.Fatalf("exit status %d:\n%s", code, out.String())
	}
	for i, q := range questions {
		answer := string(rune('A'+i)) + ": 答：" + q + "\n"
		if !strings.Contains(out.String(), answer) || !strings.Contains(out.String(), "- 记下："+q+"\n") {
			t.Errorf("no answer or note for %q in:\n%s", q, out.String())
		}
	}
}
