package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
)

// RequestUserInput is request_user_input: the model asks the user, and the
// turn stops where it is until they answer (Turn.Ask). What was read, run
// and half done stays: the answer comes back as the call's result, and
// the model goes on from there. A question the model writes in its answer
// ends the turn instead. Lesson 61.
//
// Its calls run alone, as Codex's do: a call the model made in the same
// reply, after the question, waits until it is answered. Run alongside,
// "rm" would be done by the time the user has read "may I delete it?".
//
// When the turn is stopped, a call finishes itself (Lesson 49): an answer
// that came just before is not lost, and the history says there was a
// question nobody answered, not only "aborted by user". Codex's says it
// was cancelled, or "aborted by user", whichever comes first.
//
// Give it to the model only where somebody can answer: with Turn.Ask nil a
// call is an error. Codex's exec has the tool and refuses every call.
func RequestUserInput() Tool { return FinishOnCancel(Free(requestUserInput{})) }

// requestUserInputSpec is Codex's schema, word for word
// (core/src/tools/handlers/request_user_input_spec.rs). The description is
// its first sentence, and kcodex's two: Codex's goes on "This tool is only
// available in Plan mode", and leaves it to that mode's instructions when
// to ask. With the first sentence alone, gpt-6-luna deleted what "the old
// notes" might mean and asked nothing, each time it was tried; with these
// two it asked first, and still did not where the work could be redone.
var requestUserInputSpec = codexapi.Tool{
	Type: "function", Name: "request_user_input", Strict: false,
	Description: "Request user input for one to three short questions and wait for the response. " +
		"Call it before you delete or overwrite something of the user's, or do anything else that cannot be undone, if the request does not say exactly what that covers. " +
		"For what can be changed later, decide yourself and say what you assumed.",
	Parameters: json.RawMessage(`{"type":"object","properties":{` +
		`"questions":{"type":"array","description":"Questions to show the user. Prefer 1 and do not exceed 3","items":{"type":"object","properties":{` +
		`"id":{"type":"string","description":"Stable identifier for mapping answers (snake_case)."},` +
		`"header":{"type":"string","description":"Short header label shown in the UI (12 or fewer chars)."},` +
		`"question":{"type":"string","description":"Single-sentence prompt shown to the user."},` +
		`"options":{"type":"array","description":"Provide 2-3 mutually exclusive choices. Put the recommended option first and suffix its label with \"(Recommended)\". Do not include an \"Other\" option in this list; the client will add a free-form \"Other\" option automatically.","items":{"type":"object","properties":{` +
		`"label":{"type":"string","description":"User-facing label (1-5 words)."},` +
		`"description":{"type":"string","description":"One short sentence explaining impact/tradeoff if selected."}},` +
		`"required":["label","description"],"additionalProperties":false}}},` +
		`"required":["id","header","question","options"],"additionalProperties":false}}` +
		`},"required":["questions"],"additionalProperties":false}`),
}

type requestUserInput struct{}

func (requestUserInput) Spec() codexapi.Tool { return requestUserInputSpec }

func (requestUserInput) Handle(ctx context.Context, call Call) (string, error) {
	var args struct {
		Questions []ask.Question `json:"questions"`
	}
	if err := decodeArguments(call.Arguments, &args); err != nil {
		return "", err
	}
	if err := ask.Check(args.Questions); err != nil {
		return "", err
	}
	if call.Turn.Ask == nil {
		return unanswered(ask.ErrNobody)
	}
	a, err := call.Turn.Ask(ctx, call.ID, args.Questions)
	if err != nil {
		return unanswered(err)
	}
	if !a.Answered() {
		return "The question was closed without an answer. " + onNoGuess, nil
	}
	return a.String(), nil
}

// onNoGuess is what to do without the answer. What the model must not do
// is take silence for a yes.
const onNoGuess = "Go on with what does not depend on the answer; do nothing that cannot be undone on a guess."

// unanswered is what the model reads when no answer came: why, and what to
// do now, which differs. That nobody answered is no fault of the call,
// which did what it is for; only a call that had nobody to ask failed.
func unanswered(err error) (string, error) {
	var late *ask.TimeoutError
	switch {
	case errors.As(err, &late):
		return fmt.Sprintf("The user did not answer within %s; nobody may be there. Do not ask again. %s End by saying what is left to decide.", late.After, onNoGuess), nil
	case errors.Is(err, ask.ErrNewInput):
		return "The user did not answer the question, but sent a message instead, which comes next. Go by what it says.", nil
	case errors.Is(err, context.Canceled):
		return "No answer came: the turn was stopped while the question was open.", nil
	case errors.Is(err, ask.ErrNobody):
		return "", errors.New("nobody can be asked here. " + onNoGuess + " End by saying what is left to decide")
	}
	return "", err
}
