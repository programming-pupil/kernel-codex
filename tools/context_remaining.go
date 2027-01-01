package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 106: the tool that says how much more goes into the conversation. It is Codex's, name,
// words and all (core/src/tools/handlers/get_context_remaining.rs).

// GetContextRemaining is get_context_remaining: about how many more tokens go into the
// conversation before something is done about its length (Turn.Remaining).
//
// It answers with what was so as the request went out that the model answers with this call:
// what the calls beside it return is not in it, nor is the reply itself. Codex has it so too: it
// goes by the last usage the server told it of.
func GetContextRemaining() Tool { return Parallel(Free(contextRemaining{})) }

var contextRemainingSpec = codexapi.Tool{
	Type: "function", Name: "get_context_remaining", Strict: false,
	Description:  "Get the remaining tokens in the current context window.",
	Parameters:   json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
	OutputSchema: json.RawMessage(`{"type":"object","properties":{"tokens_left":{"type":["integer","null"]}},"required":["tokens_left"],"additionalProperties":false}`),
}

type contextRemaining struct{}

func (contextRemaining) Spec() codexapi.Tool { return contextRemainingSpec }

func (t contextRemaining) Handle(ctx context.Context, call Call) (string, error) {
	r, err := t.HandleParts(ctx, call)
	return r.Text, err
}

// HandleParts: a script reads the number, and null where nobody knows it. To say 0 there would
// have the model stop, and a lot would have it go on.
func (contextRemaining) HandleParts(_ context.Context, call Call) (codexapi.Result, error) {
	var data struct {
		TokensLeft *int64 `json:"tokens_left"`
	}
	how := "unknown"
	if call.Turn.Remaining != nil {
		if left, known := call.Turn.Remaining(); known {
			data.TokensLeft, how = &left, fmt.Sprint(left)
		}
	}
	return codexapi.Result{Text: "You have " + how + " tokens left in this context window.", Data: data}, nil
}
