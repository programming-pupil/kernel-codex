package compact

import (
	"fmt"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// Lesson 102: the server makes the conversation short, and what comes back has no words
// to read. It stands where a summary would, and counts as one, for whoever looks through a
// conversation for where it was last made short (Last). What goes beside it is the same:
// the instructions, the user's messages, the questions that wait, the tools it found.
//
// Two conversations of about 5,000 tokens, ten things to remember in each, gpt-6-luna: from
// what the server had made it knew 6 or 7 of them, five times of five, and from a summary 8
// to 10 of the one and 7 of the other. What the user had said was never missing. A summary
// cost twice as much in the one, and as much in the other. So there is not much in it, and
// what decides is who can read it: a summary, the user, who sees what is missing, and any
// model. That is why the model writes one if nobody says otherwise.

// By is who makes a conversation short.
type By string

const (
	// ByModel: the model writes a summary, which anyone can read. "" is that too.
	ByModel By = "model"
	// ByServer: the server does, and nobody can.
	ByServer By = "server"
)

// Check says whether b is one of them.
func (b By) Check() error {
	if b != "" && b != ByModel && b != ByServer {
		return fmt.Errorf("%q: want %q or %q", b, ByModel, ByServer)
	}
	return nil
}

// Last is where in items the conversation was last made short: the summary, or what the
// server made, or, since Lesson 107, where a new window was started; -1: it never was.
func Last(items []codexapi.Item) int {
	return max(summed(items), fragment.Last(items, fragment.NewWindow))
}

// Summarized is that, if it is a summary, or what the server made: something that stands for
// what was before it; else -1.
func Summarized(items []codexapi.Item) int {
	if at := summed(items); at == Last(items) {
		return at
	}
	return -1
}

// summed is where the last of those is, whatever came after it.
func summed(items []codexapi.Item) int {
	at := fragment.Last(items, fragment.ConversationSummary)
	for i := len(items) - 1; i > at; i-- {
		if items[i].IsSealed() {
			return i
		}
	}
	return at
}

// NotMade is the error of a reply without what the server was to make.
type NotMade struct{ Why string }

func (e *NotMade) Error() string { return e.Why }

// FromServer is what the server made of the conversation, in reply, the answer to a
// request with a compaction_trigger at its end. There has to be one of it, no more and no
// less, and something in it, or the error is a *NotMade: with none, all that was said would be
// gone; with two, nobody knows which. So does Codex (collect_compaction_output,
// core/src/compact_remote_v2.rs). Whatever else is in the reply is not looked at.
func FromServer(reply *codexapi.Response) (codexapi.Item, error) {
	var made []codexapi.Item
	for _, it := range reply.Output {
		if it.IsSealed() {
			made = append(made, it)
		}
	}
	switch {
	case len(made) == 0:
		return codexapi.Item{}, &NotMade{"there is nothing in its reply that it made of the conversation"}
	case len(made) > 1:
		return codexapi.Item{}, &NotMade{fmt.Sprintf("it made %d things of the conversation, and there can be one", len(made))}
	case made[0].EncryptedContent == "":
		return codexapi.Item{}, &NotMade{"what it made of the conversation is empty"}
	}
	return made[0], nil
}

// ReplaceSealed is Replace with what the server made, in the place of a summary. Nothing
// is said of what it is, or of the messages before it: the model knows it for what it is.
func ReplaceSealed(items []codexapi.Item, instructions string, sealed codexapi.Item, room int64, dropped int) Short {
	short := replace(items, instructions, keeping{room: room}, dropped)
	short.Items = append(slices.Clip(short.Items), sealed)
	return short
}
