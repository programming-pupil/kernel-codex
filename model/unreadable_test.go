package model

import (
	"errors"
	"fmt"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// The two 400s, as OpenAI's server sent them on 2026-12-31, but for the ids.
const (
	otherFamily = "The selected model is incompatible with a compaction in this conversation. Retry with the model that created the compaction, or start a new request using the original messages."
	notOpened   = "The encrypted content for item %s could not be verified. Reason: Encrypted content could not be decrypted or parsed."
)

func TestAsUnreadable(t *testing.T) {
	sealed := codexapi.Item{Type: "compaction", ID: "cmp_1"}
	thought := codexapi.Item{Type: "reasoning", ID: "rs_1"}
	invalid := func(id string) *codexapi.APIError {
		return &codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Code: "invalid_encrypted_content", Message: fmt.Sprintf(notOpened, id)}
	}
	for _, tt := range []struct {
		name                   string
		err                    error
		is, sealed             bool
		namesSealed, namesThat bool
	}{
		{"another family", &codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Code: "compaction_model_incompatible", Param: "model", Message: otherFamily}, true, true, false, false},
		{"what it made does not open", invalid("cmp_1"), true, false, true, false},
		{"a thought does not", invalid("rs_1"), true, false, false, true},
		{"another one's id, which starts the same", invalid("cmp_12"), true, false, false, false},
		{"and one that ends the same", invalid("x_cmp_1"), true, false, false, false},
		{"both, one after the other", invalid("cmp_12 and cmp_1"), true, false, true, false},
		{"named by the param", &codexapi.APIError{StatusCode: 400, Code: "invalid_encrypted_content", Param: "input[rs_1]"}, true, false, false, true},
		{"over a WebSocket", &codexapi.StreamError{Event: "error", Code: "invalid_encrypted_content", Message: fmt.Sprintf(notOpened, "rs_1")}, true, false, false, true},
		{"it knows of no such thing", &codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Code: "invalid_value", Param: "input[6]", Message: "Invalid value: 'compaction'. Supported values are: 'function_call', and 'message'."}, true, true, false, false},
		{"Ollama's words for that", &codexapi.APIError{StatusCode: 400, Message: `input[6]: unknown input item type: "context_compaction"`}, true, true, false, false},
		{"wrapped", fmt.Errorf("the summary: %w", invalid("cmp_1")), true, false, true, false},

		{"the words, and no code", &codexapi.APIError{StatusCode: 400, Message: fmt.Sprintf(notOpened, "cmp_1")}, false, false, false, false},
		{"it does not know something else", &codexapi.APIError{StatusCode: 400, Code: "invalid_value", Param: "input[6]", Message: "Invalid value: 'web_search_call'. Supported values are: 'compaction', and 'message'."}, false, false, false, false},
		{"another 400", &codexapi.APIError{StatusCode: 400, Code: "invalid_value", Message: "Invalid value: 'cmp_1'"}, false, false, false, false},
		{"no network", errors.New("dial tcp: no route to host"), false, false, false, false},
		{"nothing", nil, false, false, false, false},
	} {
		u, is := AsUnreadable(tt.err)
		if is != tt.is || u.Sealed != tt.sealed || u.Names(sealed) != tt.namesSealed || u.Names(thought) != tt.namesThat {
			t.Errorf("%s: %v, sealed %v, names the sealed one %v, the thought %v", tt.name, is, u.Sealed, u.Names(sealed), u.Names(thought))
		}
		if !is {
			continue
		}
		// Sent again as it is, it gets the same; and another model of the same server may well
		// read it, or have something to say without it.
		if Classify(tt.err).Retry != Fatal || !Elsewhere(tt.err) {
			t.Errorf("%s: %+v, elsewhere %v", tt.name, Classify(tt.err), Elsewhere(tt.err))
		}
	}
	if u, _ := AsUnreadable(invalid("")); u.Names(codexapi.Item{Type: "reasoning"}) {
		t.Error("it names an item without an id")
	}
}
