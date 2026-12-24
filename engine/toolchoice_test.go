package engine_test

import (
	"context"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// choiceText is c as the request writes it, "-" for none.
func choiceText(c *codexapi.ToolChoice) string {
	if c == nil {
		return "-"
	}
	b, _ := c.MarshalJSON()
	return string(b)
}

// TestToolChoiceDroppedAfterCalls: a tool_choice that makes the model call
// goes with the requests until a reply has calls in it; the request after
// it leaves the field out, so that the model may answer. One that makes no
// call stays, request after request. What went out is what RequestSent
// said. Lesson 49.
func TestToolChoiceDroppedAfterCalls(t *testing.T) {
	for _, tc := range []struct {
		c    *codexapi.ToolChoice
		want []string
	}{
		{&codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired}, []string{`"required"`, "-"}},
		{&codexapi.ToolChoice{Function: "open_box"}, []string{`{"type":"function","name":"open_box"}`, "-"}},
		{&codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired, Allowed: []string{"open_box"}},
			[]string{`{"type":"allowed_tools","mode":"required","tools":[{"type":"function","name":"open_box"}]}`, "-"}},
		{&codexapi.ToolChoice{Mode: codexapi.ToolChoiceNone}, []string{`"none"`, `"none"`}},
		{&codexapi.ToolChoice{Allowed: []string{"open_box"}},
			[]string{`{"type":"allowed_tools","mode":"auto","tools":[{"type":"function","name":"open_box"}]}`,
				`{"type":"allowed_tools","mode":"auto","tools":[{"type":"function","name":"open_box"}]}`}},
		{nil, []string{"-", "-"}},
	} {
		m := modeltest.New(t, modeltest.Calls(open("call_1", "A")), modeltest.Answer("A 里有一张纸条。"))
		cfg, _ := newTurn(m)
		cfg.ToolChoice = tc.c
		var told []string
		cfg.Notify = func(ev engine.Event) {
			if s, ok := ev.(engine.RequestSent); ok {
				told = append(told, choiceText(s.ToolChoice))
			}
		}
		if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "A 里有什么？"); err != nil {
			t.Fatal(err)
		}
		var sent []string
		for _, p := range m.Prompts() {
			sent = append(sent, choiceText(p.ToolChoice))
		}
		if !slices.Equal(sent, tc.want) || !slices.Equal(told, tc.want) {
			t.Errorf("%s: sent %q, told %q,\nwant %q", choiceText(tc.c), sent, told, tc.want)
		}
		if tc.c != nil && choiceText(cfg.ToolChoice) != choiceText(tc.c) {
			t.Errorf("the caller's Config changed: %s", choiceText(cfg.ToolChoice))
		}
	}
}

// TestToolChoiceDroppedTurnByTurn: dropped for the rest of the turn, not
// for the next one: each turn starts with the Config's.
func TestToolChoiceDroppedTurnByTurn(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(open("call_1", "A")), modeltest.Answer("A 里有一张纸条。"),
		modeltest.Calls(open("call_2", "B")), modeltest.Answer("B 是空的。"))
	cfg, _ := newTurn(m)
	cfg.ToolChoice = &codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired}
	h := newHistory()
	for _, q := range []string{"A 里有什么？", "B 呢？"} {
		if _, err := engine.RunTurn(context.Background(), cfg, h, q); err != nil {
			t.Fatal(err)
		}
	}
	var sent []string
	for _, p := range m.Prompts() {
		sent = append(sent, choiceText(p.ToolChoice))
	}
	if want := []string{`"required"`, "-", `"required"`, "-"}; !slices.Equal(sent, want) {
		t.Errorf("sent %q, want %q", sent, want)
	}
}

// TestToolChoiceChecked: one the server would refuse with these tools
// sends nothing and records nothing: the error says what, in the server's
// words.
func TestToolChoiceChecked(t *testing.T) {
	for _, tc := range []struct {
		c     *codexapi.ToolChoice
		tools bool
		want  string
	}{
		{&codexapi.ToolChoice{Function: "get_stock"}, true, "Tool choice 'get_stock' not found in 'tools' parameter."},
		{&codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired}, false, "Tool choice 'required' must be specified with 'tools' parameter."},
	} {
		m := modeltest.New(t)
		cfg, _ := newTurn(m)
		if !tc.tools {
			cfg.Tools = nil
		}
		cfg.ToolChoice = tc.c
		h := newHistory()
		before := h.Len()
		_, err := engine.RunTurn(context.Background(), cfg, h, "北京天气怎么样？")
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: error %v, want %q", choiceText(tc.c), err, tc.want)
		}
		if n := len(m.Prompts()); n != 0 || h.Len() != before {
			t.Errorf("%s: %d requests, history %d → %d: want nothing sent or recorded", choiceText(tc.c), n, before, h.Len())
		}
	}
}
