package kcodex

import (
	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/session"
)

// Lesson 62: the model asks, and does not wait (Config.AskAsync). The
// program gets a QuestionsPosted event; what the user answers is a
// message of theirs like any other.

// ReplyMessage is what the user answered, as the message to Steer or Run:
//
//	kcodex.ReplyMessage(q.Reply("only the first"))
//
// It carries the question with each answer. The words alone may do for one
// question just asked; "yes" to the second of three, an hour later, could
// be to anything.
func ReplyMessage(replies ...QuestionReply) string { return ask.Message(replies...) }

// OpenQuestions are the questions the session saved in a file leaves open,
// oldest first: the model did not wait for them, the user answered none of
// them, and has said nothing else since. They can be answered in the
// session resumed: the ids are the same.
func OpenQuestions(saved *rollout.Saved) []PostedQuestion {
	return session.Restore(saved).Questions()
}
