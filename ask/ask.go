// Package ask is a question the model has for the user in the middle of a
// turn, and what the user says to it: what request_user_input carries out
// to the client, and back. Lesson 61.
//
// Nothing here waits, and nothing here asks: package session holds the
// turn while the question is open, and whoever reads the session's events
// shows it to the user. This is only what the two sides agree on: which
// question an answer is for, and when an answer is one to the questions
// asked.
package ask

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// MaxQuestions is how many questions one call may ask. Codex says so to
// the model ("Prefer 1 and do not exceed 3") and checks nothing.
const MaxQuestions = 3

// Question is one question. Codex's RequestUserInputQuestion
// (protocol/src/request_user_input.rs).
type Question struct {
	// ID is the model's name for the question, which the answer carries
	// back. It is unique among the questions of one call, no further.
	ID       string `json:"id"`
	Header   string `json:"header"` // a few words, for a client short of room
	Question string `json:"question"`
	// Options are what the model offers, the one it would take first. The
	// user is not bound to them: a client lets them write something else.
	Options []Option `json:"options"`
}

// Option is one answer the model offers: a few words, and what choosing it
// means.
type Option struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

// Answers is what the user said, by question id: the labels they picked,
// or what they wrote instead, or both. A question with nothing is one they
// did not answer. A map, not a list in the order of the questions: the
// client may show them, and the user answer them, in any order.
type Answers map[string][]string

// Check says what is wrong with qs, in words for the model, or nil. Codex
// refuses a question without options, and only that; here two more things
// are refused, which would leave an answer nobody can place: no question
// at all, and two questions of one id.
func Check(qs []Question) error {
	if len(qs) == 0 {
		return errors.New("questions is empty: ask at least one")
	}
	if len(qs) > MaxQuestions {
		return fmt.Errorf("%d questions: ask at most %d at a time, the ones the rest depends on first", len(qs), MaxQuestions)
	}
	seen := map[string]bool{}
	for _, q := range qs {
		switch {
		case strings.TrimSpace(q.ID) == "":
			return errors.New("a question has no id: its answer could not be told from the others")
		case seen[q.ID]:
			return fmt.Errorf("two questions have the id %q: their answers could not be told apart", q.ID)
		case strings.TrimSpace(q.Question) == "":
			return fmt.Errorf("question %q asks nothing: question is empty", q.ID)
		case len(q.Options) == 0:
			return fmt.Errorf("question %q has no options: offer 2 or 3; the user can always write something else", q.ID)
		}
		seen[q.ID] = true
	}
	return nil
}

// Why no answer came, besides the turn being stopped, for whoever waited:
// the tool tells the model.
var (
	// ErrNewInput: the user sent a message instead of answering.
	ErrNewInput = errors.New("ask: the user sent a message instead of answering")
	// ErrNobody: there is nobody to ask: no client answers questions.
	ErrNobody = errors.New("ask: nobody here can be asked")
)

// TimeoutError: no answer came in the time there was for one.
type TimeoutError struct{ After time.Duration }

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("ask: no answer within %s", e.After)
}

// ErrUnknownQuestion: an answer is for a question that was not asked.
var ErrUnknownQuestion = errors.New("ask: an answer to a question that was not asked")

// Accept returns a as the answers to qs: every question in it, those the
// user left out with nothing, and no blank strings. An answer to a question
// not among qs is an error (ErrUnknownQuestion), and none of a is taken:
// the client mixed something up, and what it says of the other questions
// is not to be trusted either. Codex hands the model whatever comes.
func Accept(qs []Question, a Answers) (Answers, error) {
	for id := range a {
		if !slices.ContainsFunc(qs, func(q Question) bool { return q.ID == id }) {
			return nil, fmt.Errorf("%w: %q", ErrUnknownQuestion, id)
		}
	}
	all := Answers{}
	for _, q := range qs {
		said := []string{} // [] in the JSON, not null
		for _, s := range a[q.ID] {
			if s = strings.TrimSpace(s); s != "" {
				said = append(said, s)
			}
		}
		all[q.ID] = said
	}
	return all, nil
}

// Answered says whether the user answered any of the questions.
func (a Answers) Answered() bool {
	for _, said := range a {
		if len(said) > 0 {
			return true
		}
	}
	return false
}

// String is a as the model reads it, in Codex's format:
//
//	{"answers":{"which_notes":{"answers":["Only the car insurance"]}}}
func (a Answers) String() string {
	type answer struct {
		Answers []string `json:"answers"`
	}
	out := map[string]answer{}
	for id, said := range a {
		out[id] = answer{said}
	}
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false) // the model reads what the user wrote, not \u003c
	_ = e.Encode(map[string]any{"answers": out})
	return strings.TrimSuffix(b.String(), "\n")
}
