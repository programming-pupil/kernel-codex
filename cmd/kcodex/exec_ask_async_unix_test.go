//go:build darwin || linux

package main

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// lastSaid is what api's model read last, if it is a message of the user's.
func lastSaid(api *apitest.Server) string {
	ps := api.Prompts()
	input := ps[len(ps)-1].Input
	if it := input[len(input)-1]; it.Role == "user" {
		return it.Content[0].Text
	}
	return ""
}

// TestExecAskAsyncTypedAhead: what the user pressed before there was a
// question answers none; what they type once it is there goes into the
// turn that runs.
func TestExecAskAsyncTypedAhead(t *testing.T) {
	before, meanwhile := modeltest.NewGate(), modeltest.NewGate()
	api := apitest.New(t, modeltest.Calls(asyncCall("c1", whichAsync)).Hold(0, before), modeltest.Answer("写着导出……").Hold(0, meanwhile), modeltest.Answer("只删了 1。"))
	p := atRealTerminal(t, api, "$K 把过期的笔记删掉")
	before.Wait(t)
	p.types("1\n")
	before.Open()
	meanwhile.Wait(t)
	p.sees("the model goes on meanwhile")
	if strings.Contains(p.seen, "→") {
		t.Fatalf("answered with what was typed before:\n%s", p.seen)
	}
	p.types("2\n")
	p.sees("")
	if got := lastSaid(api); p.exit != 0 || !strings.Contains(got, `"answer":"只删 1","question":"删哪几条？"`) {
		t.Errorf("exit %d, the model reads %s\n%s", p.exit, got, p.seen)
	}
}

// TestExecAskAsyncStops: Ctrl+C while exec waits for an answer, its turn
// over, ends the wait, and exec with it: nothing has failed. The model
// hears no more, the answer given just before included.
func TestExecAskAsyncStops(t *testing.T) {
	api := apitest.New(t, modeltest.Calls(asyncCall("c1", whichAsync, longAsync)), modeltest.Answer("没删，等你定。"))
	p := atRealTerminal(t, api, "$K 把过期的笔记删掉")
	p.sees("> ")
	p.types("2\n")
	p.sees("an answer; Enter")
	p.types("\x03")
	p.sees("")
	if p.exit != 0 || strings.Contains(p.seen, "interrupted") || !strings.Contains(p.seen, "2 questions not answered: kcodex exec resume -yolo ") {
		t.Errorf("exit %d\n%s", p.exit, p.seen)
	}
}

// TestExecAskAsyncBackground: started with &, kcodex is not stopped for
// reading the terminal, and does not wait.
func TestExecAskAsyncBackground(t *testing.T) {
	api := apitest.New(t, modeltest.Calls(asyncCall("c1", whichAsync)), modeltest.Answer("没删，等你定。"))
	p := atRealTerminal(t, api, "set -m; $K 把过期的笔记删掉 & wait $!; echo status $?")
	p.sees("status 0")
	if seen := strings.Join(strings.Fields(p.seen), " "); !strings.Contains(seen, "nobody can type an answer") || !strings.Contains(seen, "1 question not answered") {
		t.Errorf("kcodex does not say what became of the question:\n%s", p.seen)
	}
}
