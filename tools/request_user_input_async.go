package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/models"
)

// RequestUserInputAsync is request_user_input_async: the model asks the
// user, and goes on without the answer (Turn.Post). RequestUserInput holds
// the turn where it is until they answer; here the call is over once the
// question is out, and the answer, if one comes, is a new message of the
// user's. So the model can do meanwhile what does not depend on it, and
// the user can answer when they are back, after the turn is over too.
// Lesson 62.
//
// Nothing keeps the model from what does depend on the answer: only its
// description asks it to leave that. A call that must not run without a
// yes is for an approval to stop, not for a question.
//
// Its calls may run alongside others: the user sees the question now, not
// after a build that was started before it. In Codex they run alone. When
// the turn is stopped, a call finishes itself (Lesson 49), so that a
// question the user saw is not "aborted by user" in the history.
//
// Give it to a model whose catalog entry lists it
// (models.Info.AsksWithoutWaiting), where somebody reads the questions.
func RequestUserInputAsync() Tool { return FinishOnCancel(Parallel(requestUserInputAsync{})) }

// requestUserInputAsyncSpec is Codex's schema, word for word
// (core/src/tools/handlers/request_user_input_async.rs), and Codex's
// description (prompts/src/model_messages.rs) with one sentence more, the
// last: when to ask, and what to leave undone. Codex says that in the
// model's instructions. With the description alone, gpt-6-luna deleted
// notes on its own idea of "old" both times it was tried, all four of them
// once; with the last sentence it asked, did the other half of the task,
// and said at the end what waited for the answer.
var requestUserInputAsyncSpec = codexapi.Tool{
	Type: "function", Name: ask.AsyncTool, Strict: false,
	Description: "Ask the user one or more questions during ongoing work. " +
		"Use this tool only to request missing information, preferences, constraints, clarification, or approval. " +
		"The tool returns immediately without ending the turn or waiting for a reply; any reply arrives asynchronously as a new user message. " +
		"Keep questions concise, self-contained, and easy to understand, using a level of detail appropriate to the user and task. " +
		"The UI always allows a free-text answer, including when suggested options are provided. " +
		"A preselected option is not submitted automatically. " +
		"Call it before you delete or overwrite something of the user's, or do anything else that cannot be undone, if the request does not say exactly what that covers; " +
		"then go on with the work that does not depend on the answer, and leave the rest undone until the answer comes: time passing is not an answer.",
	Parameters: json.RawMessage(`{"type":"object","properties":{` +
		`"questions":{"type":"array","description":"One or more self-contained questions to present together, in display order.","minItems":1,"items":{"type":"object","properties":{` +
		`"title":{"type":"string","description":"The complete question shown to the user, including any context needed to answer it."},` +
		`"options":{"type":"array","description":"Suggested answers, in display order. Put the recommended answer first; the first option is preselected by default. The user can select one option or enter a free-text answer. Do not include an Other option or a free-text placeholder; the UI provides free-text input automatically. Omit options for a free-text-only question.","minItems":1,"items":{"type":"string"}}},` +
		`"required":["title"],"additionalProperties":false}}` +
		`},"required":["questions"],"additionalProperties":false}`),
}

type requestUserInputAsync struct{}

func (requestUserInputAsync) Spec() codexapi.Tool { return requestUserInputAsyncSpec }

func (requestUserInputAsync) Handle(_ context.Context, call Call) (string, error) {
	var args struct {
		Questions []ask.AsyncQuestion `json:"questions"`
	}
	if err := decodeArguments(call.Arguments, &args); err != nil {
		return "", err
	}
	if err := ask.CheckAsync(args.Questions); err != nil {
		return "", err
	}
	if call.Turn.Post == nil {
		return unanswered(ask.ErrNobody)
	}
	call.Turn.Post(call.ID, ask.Post(call.ID, args.Questions))
	return accepted, nil
}

// accepted is what the model reads: the question is out, no more.
const accepted = `{"accepted":true}`

// PostedBy is the questions the call put to the user, given its output:
// none if it is not request_user_input_async's, or was refused. So the
// questions of a session can be read back from its history.
func PostedBy(call codexapi.Item, output string) []ask.Posted {
	var args struct {
		Questions []ask.AsyncQuestion `json:"questions"`
	}
	if call.QualifiedName() != ask.AsyncTool || output != accepted || json.Unmarshal([]byte(call.Arguments), &args) != nil {
		return nil
	}
	return ask.Post(call.CallID, args.Questions)
}

// WithMessage is t with the words the model's catalog entry has in place
// of the tool's own; m nil: t as it is. Parameters that are not the schema
// of an object are not taken: t keeps its own, and the error says why; the
// description is taken all the same. Codex logs a warning, and does the
// same.
//
// What the model is told changes, what the tool takes does not: a call is
// checked against the tool's own schema, so an entry can say less than it,
// or say it better, not more. Lesson 62.
func WithMessage(t codexapi.Tool, m *models.ToolMessage) (codexapi.Tool, error) {
	if m == nil {
		return t, nil
	}
	if m.Description != nil {
		t.Description = *m.Description
	}
	if m.Parameters == nil {
		return t, nil
	}
	var schema struct { // what of it is wrong would fail every request
		Type       any
		Properties map[string]map[string]any
		Required   []string
	}
	switch err := json.Unmarshal([]byte(*m.Parameters), &schema); {
	case err != nil:
		return t, fmt.Errorf("the parameters for %s: %w", t.Name, err)
	case schema.Type != "object":
		return t, fmt.Errorf(`the parameters for %s: "type" is not "object"`, t.Name)
	}
	t.Parameters = json.RawMessage(*m.Parameters)
	return t, nil
}
