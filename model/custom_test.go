package model_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestWebSocketCarriesOnCustom: over a WebSocket the request after a
// custom call carries its result only, and the server has the whole
// input. A field of the call that did not come back as it went (its
// input, say) would make the whole history go again. Lesson 56.
func TestWebSocketCarriesOnCustom(t *testing.T) {
	call := modeltest.CustomCall("call_1", "note", "第一行 \"a\"\n第二行 <b>\n")
	s := apitest.New(t, modeltest.Calls(call), modeltest.Answer("记下了"))
	m := wsModel(t, s)
	in := []codexapi.Item{codexapi.UserMessage("记一笔")}
	p := model.Prompt{Model: "m", Input: in, Tools: []codexapi.Tool{codexapi.CustomTool("note", "记一笔", nil)}}
	out := send(t, m, p)
	p.Input = append(append(in, out...), codexapi.ToolOutput(out[0], "noted"))
	send(t, m, p)
	if got, want := wire(s), []onWire{{1, false, 1}, {1, true, 1}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("over the wire %+v, want %+v", got, want)
	}
	if got := s.Prompts()[1].Input; !reflect.DeepEqual(got, p.Input) {
		t.Fatalf("the server's whole input:\n%+v\nwant\n%+v", got, p.Input)
	}
}

// TestChatCustomHistory: a session that used a custom tool goes on over
// Chat Completions. The old call goes as a function's, the text its one
// argument, and its result as any tool's. Lesson 56.
func TestChatCustomHistory(t *testing.T) {
	c, got := recorder(t)
	call := modeltest.CustomCall("call_1", "apply_patch", "*** Begin Patch\n*** Delete File: \"a\" & <b>\n*** End Patch\n")
	p := model.Prompt{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("删掉它"), call, codexapi.ToolOutput(call, "Success.")}}
	if _, err := (model.Chat{Client: c}).Stream(context.Background(), p); err == nil {
		t.Fatal("the recorder answers 400: want an error")
	}
	if len(*got) != 1 {
		t.Fatalf("%d requests went out, want 1", len(*got))
	}
	msgs, _ := json.Marshal((*got)[0].body["messages"])
	var back []codexapi.ChatMessage
	if err := json.Unmarshal(msgs, &back); err != nil || len(back) != 3 || len(back[1].ToolCalls) != 1 {
		t.Fatalf("messages %s (%v)", msgs, err)
	}
	fn := back[1].ToolCalls[0]
	if want := `{"input":"*** Begin Patch\n*** Delete File: \"a\" & <b>\n*** End Patch\n"}`; fn.Type != "function" ||
		fn.Function.Name != "apply_patch" || fn.Function.Arguments != want {
		t.Errorf("the call went as %+v, want arguments %s", fn, want)
	}
	if back[2].Role != "tool" || back[2].ToolCallID != "call_1" || back[2].Text() != "Success." {
		t.Errorf("the result went as %+v", back[2])
	}
}
