package modeltest

import (
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 102: a conversation that the server made short, and who may read that.

// Sealed is what the server makes of a conversation with model, asked with a
// compaction_trigger. A real one's encrypted_content is opaque, here it says whose
// it is, "fake:<comp_hash>:<id>", and is padded to be n characters long: a real one
// of 1,370 tokens had 21,796.
func Sealed(model string, n int) codexapi.Item {
	id := nextID("cmp")
	text := "fake:" + compHash(model) + ":" + id + ":"
	return codexapi.Item{Type: "compaction", ID: id, EncryptedContent: text + strings.Repeat("A", max(0, n-len(text)))}
}

// Triggered says whether input asks the server to make it short.
func Triggered(input []codexapi.Item) bool {
	return len(input) > 0 && input[len(input)-1].Type == "compaction_trigger"
}

// compHash is that of model in the catalog kcodex comes with; "" for one it does not have.
func compHash(model string) string {
	m, _ := models.BundledCatalog().Find(model)
	return m.CompHash
}

// Thought is what a model of server thought, for that server alone to read: another has
// another key. "" is the server that the fakes are. A real one's encrypted_content is
// opaque, here it says whose it is, "locked:<server>:<id>". Lesson 103.
func Thought(server string) codexapi.Item {
	id := nextID("rs")
	return codexapi.Item{Type: "reasoning", ID: id, EncryptedContent: "locked:" + server + ":" + id}
}

// inWords says whether what should be sealed is what can be read beside it, as Ollama writes a
// thought.
func inWords(it codexapi.Item) bool {
	for _, p := range slices.Concat(it.Summary, it.Content) {
		if p.Text != "" && p.Text == it.EncryptedContent {
			return true
		}
	}
	return false
}

func notOpened(it codexapi.Item) error {
	return &codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Code: "invalid_encrypted_content",
		Message: "The encrypted content for item " + it.ID + " could not be verified. Reason: Encrypted content could not be decrypted or parsed."}
}

// SealedError holds input, for model, to the server's rules for these items, and
// returns the 400 that OpenAI's sends back, or nil. One made for a model of another
// comp_hash it does not take, nor one that was changed: both as gpt-6-luna's and
// gpt-5.4-nano's answered on 2026-12-31. What a model without a comp_hash made
// (gpt-5.4-nano has none), gpt-6-luna read: it is the other way about that it does
// not go (Lesson 103). Nor does it take a Thought of another server's, or one that was
// changed; nor one that was never sealed (gpt-6-luna, 2027-01-01). The first that it cannot open is the one it names. It knows only those that
// Sealed and Thought made. A trigger that is not the last item is the fake's own
// complaint: nobody has tried that.
func SealedError(model string, input []codexapi.Item) error {
	if i := slices.IndexFunc(input, func(it codexapi.Item) bool { return it.Type == "compaction_trigger" }); i >= 0 && i != len(input)-1 {
		return badRequest("modeltest: a compaction_trigger that is not the last item")
	}
	for _, it := range input {
		if it.Type == "reasoning" && strings.HasPrefix(it.EncryptedContent, "locked:") && it.EncryptedContent != "locked::"+it.ID {
			return notOpened(it)
		}
		if it.Type == "reasoning" && inWords(it) { // Lesson 108
			return notOpened(it)
		}
		if !it.IsSealed() {
			continue
		}
		rest, ok := strings.CutPrefix(it.EncryptedContent, "fake:")
		if !ok {
			continue
		}
		family, rest, _ := strings.Cut(rest, ":")
		if id, _, _ := strings.Cut(rest, ":"); id != it.ID {
			return notOpened(it)
		}
		if family != "" && family != compHash(model) {
			return &codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Code: "compaction_model_incompatible", Param: "model",
				Message: "The selected model is incompatible with a compaction in this conversation. Retry with the model that created the compaction, or start a new request using the original messages."}
		}
	}
	return nil
}
