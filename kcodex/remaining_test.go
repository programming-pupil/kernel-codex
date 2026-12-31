package kcodex_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 106: how much more goes into the conversation, and what the model knows of it.

// uses is reply, of a request of so many tokens.
func uses(reply modeltest.Reply, tokens int) modeltest.Reply {
	return reply.Completing(func(c *codexapi.Completed) {
		c.Usage = &codexapi.Usage{InputTokens: tokens - 100, OutputTokens: 100, TotalTokens: tokens}
	})
}

// TestAskWhatRemains: the model asks, and is told what the program heard as that request went out:
// a call beside it, with a lot to say, changes nothing. A script gets the number. The entry of a
// model may say in other words what the tool is for.
func TestAskWhatRemains(t *testing.T) {
	ask := modeltest.Call("ask", "get_context_remaining", "{}")
	m := modeltest.New(t, uses(modeltest.Calls(modeltest.Call("c1", "big", "{}")), 9_000),
		uses(modeltest.Calls(modeltest.Call("c2", "big", "{}"), ask), 13_000),
		uses(modeltest.Calls(modeltest.CustomCall("c3", "exec", `text((await tools.get_context_remaining({})).tokens_left)`)), 17_000), modeltest.Answer("好。"))
	words := "多久满？"
	luna, _ := models.BundledCatalog().Find("gpt-6-luna")
	luna.ModelMessages.Tools.ContextManagement.GetContextRemaining = &models.ToolMessage{Description: &words}
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Catalog: &models.Catalog{Models: []models.Info{luna}}, ToolMode: kcodex.ToolModeCodeMode,
		Tools: []kcodex.Tool{big(), kcodex.GetContextRemaining(), kcodex.CodeMode()}})
	if err != nil {
		t.Fatal(err)
	}
	closedAtEnd(t, a)
	var heard []int64
	if _, err := a.Start(t.Context()).Run(t.Context(), "看看", func(ev kcodex.Event) {
		if ev, ok := ev.(kcodex.RequestSent); ok {
			heard = append(heard, ev.Remaining.Tokens)
		}
	}); err != nil {
		t.Fatal(err)
	}
	ps := m.Prompts()
	said := map[string]string{}
	for _, it := range ps[3].Input {
		if it.IsToolOutput() {
			said[it.CallID] = it.Result().String()
		}
	}
	if want := fmt.Sprintf("You have %d tokens left in this context window.", heard[1]); said["ask"] != want {
		t.Errorf("it is told %q, want %q", said["ask"], want)
	}
	if want := fmt.Sprint(heard[2]); !strings.HasSuffix(strings.TrimSpace(said["c3"]), want) {
		t.Errorf("a script has %q, want %s", said["c3"], want)
	}
	for _, tool := range ps[0].Tools {
		if tool.Name == "get_context_remaining" && tool.Description != words {
			t.Errorf("the tool says %q", tool.Description)
		}
	}
}
