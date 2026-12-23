package model_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// TestChatRefusesNamespaces: Chat Completions has no namespaces, for tools
// or for calls. Lesson 47: Chat refuses both, rather than send the tools
// with their namespace left out, where two of them may share a name.
func TestChatRefusesNamespaces(t *testing.T) {
	user := []codexapi.Item{codexapi.UserMessage("hi")}
	crm := codexapi.NamespaceTool("crm", "", codexapi.FunctionTool("search", "", nil))
	call := codexapi.Item{Type: "function_call", CallID: "c1", Namespace: "crm", Name: "search", Arguments: "{}"}
	for _, tt := range []struct {
		name string
		p    model.Prompt
		what string
	}{
		{"a namespace", model.Prompt{Input: user, Tools: []codexapi.Tool{crm}}, `type "namespace" (crm)`},
		{"a call in one", model.Prompt{Input: append(user, call)}, "namespace (crm.search)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, got := recorder(t)
			_, err := model.Chat{Client: c}.Stream(context.Background(), tt.p)
			var un *model.Unsupported
			if !errors.As(err, &un) || !strings.Contains(err.Error(), tt.what) {
				t.Errorf("error %v, want Unsupported about %s", err, tt.what)
			}
			if len(*got) != 0 {
				t.Errorf("%d requests went out", len(*got))
			}
		})
	}
}
