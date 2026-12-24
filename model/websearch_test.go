package model_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestChatHasNoWebSearch: Chat Completions has neither the tool the
// server runs nor the item that says what it did. Chat says so, and
// refuses both rather than leave them out: leaving them out is for the
// session, which knows it does. Lesson 63.
func TestChatHasNoWebSearch(t *testing.T) {
	if !model.CapabilitiesOf(model.Streaming{}).WebSearch || model.CapabilitiesOf(model.Chat{}).WebSearch {
		t.Error("WebSearch: Responses has it, Chat Completions has not")
	}
	hi := codexapi.UserMessage("hi")
	for want, p := range map[string]model.Prompt{
		`type "web_search"`: {Input: []codexapi.Item{hi}, Tools: []codexapi.Tool{codexapi.HostedWebSearch(codexapi.WebSearch{})}},
		`"web_search_call"`: {Input: []codexapi.Item{hi, modeltest.Search("q")}},
	} {
		c, got := recorder(t)
		_, err := model.Chat{Client: c}.Stream(context.Background(), p)
		var un *model.Unsupported
		if !errors.As(err, &un) || !strings.Contains(err.Error(), want) || len(*got) != 0 {
			t.Errorf("%v, want Unsupported about %s; %d requests went out", err, want, len(*got))
		}
	}
}
