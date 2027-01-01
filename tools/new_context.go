package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 107: the tool with which the model leaves what was said and done behind. The name is
// Codex's (core/src/tools/handlers/new_context_window_spec.rs); the note is not.

// NewContextName is the tool's name.
const NewContextName = "new_context"

// NewContext is new_context: the model asks for a new context window, and takes a note along.
//
// The tool changes nothing. It says that a new window starts, and the session starts it once the
// turn comes to its next request: then every call of the reply has its result, and the calls and
// results still go in pairs.
//
// A script has none of it (DirectOnly): it would be the end of the conversation that is waiting
// for the script. Codex has it so too.
func NewContext() Tool { return DirectOnly(Parallel(Free(newContext{})))[0] }

// NewContextStarts is what it returns. It is read after the fact, in the new window.
const NewContextStarts = "The new context window starts right after this."

// newContextSpec: what it says is what gpt-6-luna made of it (2026-12-31 and 2027-01-01). Codex's
// words are "Start a new context window. Does not clear, reset, or otherwise affect environment
// state." With those, asked to take a new window and then do something else, it did something else.
// Told to call it "before anything else when the user asks", but at the end, it did 1 time of 2;
// with that in the second sentence, 4 of 4. Nobody asking, it never called it, in 6 tries, two of
// them with little room left and a word that it could: the last sentence is for other models.
//
// The note is a parameter, so it costs no request of its own, and is written by one who knows
// what comes next. Each of the 9 it wrote had what it needed, down to "do not open data/backup/".
var newContextSpec = codexapi.Tool{
	Type: "function", Name: NewContextName, Strict: false,
	Description: "Start a new, empty context window. When the user asks for one, call this first, before anything else they ask for in the same message. " +
		"What was said and done so far goes out of your view, and nothing sums it up for you; " +
		"the user's messages stay, and so do files, running commands and everything else outside this window. " +
		"You may also call it yourself, when the work ahead needs little of what is in this one.",
	Parameters: json.RawMessage(`{"type":"object","properties":{` +
		`"note":{"type":"string","description":"What you will need in the new window and could not find again in a file: findings, decisions, what is left to do. Only you read it."}` +
		`},"required":["note"],"additionalProperties":false}`),
}

type newContext struct{}

func (newContext) Spec() codexapi.Tool { return newContextSpec }

func (newContext) Handle(_ context.Context, call Call) (string, error) {
	note, err := newContextNote(call.Arguments)
	switch {
	case err != nil:
		return "", err
	case note == "":
		return "", errors.New("the note is empty. Nothing else of yours goes along: say what you need to know, or that there is nothing, and what comes next")
	case call.Turn.NewWindow == nil:
		return "", errors.New("there are no new context windows here. Go on in this one")
	}
	if err := call.Turn.NewWindow(); err != nil {
		return "", err
	}
	return NewContextStarts, nil
}

// WithNewContextWords is t, new_context, with the catalog entry's words for it (WithMessage), but for
// its parameters: Codex's tool has none, and with an entry that says so the model would leave out
// the note, and be told each time that there is one.
func WithNewContextWords(t codexapi.Tool, m *models.ToolMessage) (codexapi.Tool, error) {
	if m == nil || m.Parameters == nil {
		return WithMessage(t, m)
	}
	t, err := WithMessage(t, &models.ToolMessage{Description: m.Description})
	return t, errors.Join(err, fmt.Errorf("the parameters for %s: kcodex's own are used, which have the note", NewContextName))
}

func newContextNote(arguments string) (string, error) {
	var args struct {
		Note string `json:"note"`
	}
	err := decodeArguments(arguments, &args)
	return strings.TrimSpace(args.Note), err
}

// AsksForNewContext says whether call, with that output, had a new window start, and with what note.
func AsksForNewContext(call, output codexapi.Item) (note string, ok bool) {
	if call.Type != "function_call" || call.QualifiedName() != NewContextName || output.CallID != call.CallID || output.Output != NewContextStarts {
		return "", false
	}
	note, _ = newContextNote(call.Arguments)
	return note, true
}
