package ask

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// Lesson 62: a question the model does not wait for. It asks, is told at
// once that the question is out, and goes on with what does not depend on
// the answer. The answer, if one comes, is a new message of the user's: in
// the turn if it still runs, or in a turn of its own.
//
// So nobody holds a question open, and there is no list of who waits. What
// tells which question an answer is for goes with the answer: the question
// itself, and its id (Reply).

// AsyncQuestion is one question of request_user_input_async, as the model
// writes it: a line with all one needs to answer it, and the answers it
// offers, if any. Codex's AsyncUserInputQuestion (protocol/src/items.rs).
type AsyncQuestion struct {
	Title   string   `json:"title"`
	Options []string `json:"options"`
}

// CheckAsync says what is wrong with qs, in Codex's words, or nil.
func CheckAsync(qs []AsyncQuestion) error {
	if len(qs) == 0 {
		return errors.New("questions must not be empty")
	}
	for _, q := range qs {
		if strings.TrimSpace(q.Title) == "" {
			return errors.New("question titles must not be empty")
		}
		if q.Options == nil { // left out: the user writes the answer
			continue
		}
		if len(q.Options) == 0 {
			return errors.New("options must contain at least one non-empty answer")
		}
		for _, o := range q.Options {
			if strings.TrimSpace(o) == "" {
				return errors.New("options must contain at least one non-empty answer")
			}
		}
	}
	return nil
}

// Posted is a question that is out: the user can see it, and may answer
// it now, later, or not at all.
type Posted struct {
	// ID is the question's: the call that asked it, and which of the
	// call's questions it is. It is the same each time the call is read
	// back from the history, so an answer finds its question in a session
	// resumed or forked too.
	ID      string
	Title   string
	Options []string // the one the model would take first; nil: none offered
}

// Post is the questions qs of the call callID, each with its id: Codex's,
// a JSON array in a string, ["request_user_input_async","call_1",0].
func Post(callID string, qs []AsyncQuestion) []Posted {
	posted := make([]Posted, len(qs))
	for i, q := range qs {
		posted[i] = Posted{ID: encode([]any{AsyncTool, callID, i}), Title: q.Title, Options: q.Options}
	}
	return posted
}

// AsyncTool is the name of the tool that asks such questions.
const AsyncTool = "request_user_input_async"

// Accepted is what the model reads: the question is out, no more.
const Accepted = `{"accepted":true}`

// PostedBy is the questions the call put to the user, given its output:
// none if it is not AsyncTool's, or was refused. So the questions of a
// conversation can be read back from it.
func PostedBy(call codexapi.Item, output string) []Posted {
	var args struct {
		Questions []AsyncQuestion `json:"questions"`
	}
	if call.QualifiedName() != AsyncTool || output != Accepted || json.Unmarshal([]byte(call.Arguments), &args) != nil {
		return nil
	}
	return Post(call.CallID, args.Questions)
}

// Reply is what the user said to one posted question. The JSON is Codex's,
// in its order (context-fragments/src/answered_question.rs).
type Reply struct {
	Answer   string `json:"answer"`
	Question string `json:"question"`
	ID       string `json:"questionItemId"`
}

// maxQuestion is how much of a question goes back with its answer, in
// bytes. The model wrote the question, and has it in the history: this is
// a reminder, not the text again.
const maxQuestion = 512

// Reply is answer as a reply to q, with the start of the question, on one
// line.
func (q Posted) Reply(answer string) Reply {
	title := q.Title
	if len(title) > maxQuestion {
		end := maxQuestion
		for !utf8.RuneStart(title[end]) {
			end--
		}
		title = title[:end]
	}
	return Reply{Answer: answer, Question: strings.NewReplacer("\n", " ", "\r", " ").Replace(title), ID: q.ID}
}

// Message is rs as the user's message that carries them to the model:
//
//	<send_user_message_question_reply>
//	[{"answer":"留着","question":"删哪几条？","questionItemId":"[\"request_user_input_async\",\"call_1\",0]"}]
//	</send_user_message_question_reply>
func Message(rs ...Reply) string {
	return fragment.Text(fragment.QuestionReply, "\n"+encode(rs)+"\n")
}

// ParseMessage reads the replies out of a message of the user's; false if
// it is any other message. Only a message that is replies from end to end
// is one. Whoever typed it: a user who writes the marks and the JSON by
// hand has answered the question, as far as anyone can tell, the model
// least of all. Codex's TUI parses it the same way.
func ParseMessage(text string) ([]Reply, bool) {
	text, ok := fragment.Body(fragment.QuestionReply, strings.TrimSpace(text))
	if !ok {
		return nil, false
	}
	var rs []struct{ Answer, Question, QuestionItemID *string }
	if json.Unmarshal([]byte(text), &rs) != nil || len(rs) == 0 {
		return nil, false
	}
	replies := make([]Reply, len(rs))
	for i, r := range rs {
		if r.Answer == nil || r.Question == nil || r.QuestionItemID == nil {
			return nil, false
		}
		replies[i] = Reply{Answer: *r.Answer, Question: *r.Question, ID: *r.QuestionItemID}
	}
	return replies, true
}

// Quote is rs as a person reads them, each answer under its question, as
// Codex's TUI shows them.
func Quote(rs []Reply) string {
	var b strings.Builder
	for i, r := range rs {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString("> " + r.Question + "\n\n" + r.Answer)
	}
	return b.String()
}

// encode is v in JSON on one line, "<" left as it is: the model reads what
// the user wrote, not \u003c.
func encode(v any) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(v) // strings and numbers: it cannot fail
	return strings.TrimSuffix(b.String(), "\n")
}
