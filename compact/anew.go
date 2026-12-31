package compact

import (
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 107: the conversation gives way to an empty one, and nobody sums it up. The model asks
// for that, or the user does.
//
// What is on the disk may go: the model can look again, and what it finds is what is there now.
// What was only said may not, for there is nowhere to look. So these stay, word for word, and in
// the voice they had: what the user said, and what they were told.

// StartAnew is the conversation that takes the place of items then: the instructions; the
// user's messages, as Replace keeps them, but for those that have no answer yet, which stay
// whole, pictures and all, however long they are; between them, the answers they got, the
// latest of them, ToldTokens in all; came; and what this is.
//
// came is the model's last reply, with what its calls returned: nobody has read that yet. The
// call that asked for the new window is in it, with what the model noted for itself. byUser: the
// user started it, and says next what they want.
//
// Codex's new window has none of it (start_new_context_window, core/src/session/mod.rs): the model
// is to have written down what it needs, with the tool notes. In a session where it had not, it
// asked the user what there was to do, and stopped, in 13 of 31 new windows (openai/codex#63198).
func StartAnew(items, came []codexapi.Item, instructions string, room int64, dropped int, byUser bool) Short {
	k := keeping{room: room, anew: true}
	short := replace(items, instructions, k, dropped)
	answers, open := k.answers(items)
	short.Answers = len(answers)
	w := window{byUser: byUser, said: short.Said, left: short.Left, answers: short.Answers}
	for _, it := range items[open:] {
		if userinput.ByUser(it) {
			w.waiting++
		}
	}
	short.Items = slices.Concat(short.Items, came, []codexapi.Item{fragment.New(fragment.NewWindow, "\n"+w.says()+"\n")})
	return short
}

// window is what there is to say of a new one: who started it, how many of the user's messages
// are in it, how many of those have no answer, how many answers there are, and how many messages
// are not there any more.
type window struct {
	byUser                       bool
	said, waiting, answers, left int
}

// says is what the model is told.
//
// That it is done has to be said. With "take a new window, and then do B" as the last thing it
// read, gpt-6-luna took another, 2 times of 2; with this below it, in none of 18. That the work
// before is not to be done again, this alone does not do: of two things asked for in one message
// it did the first again, 2 times of 2. With its own note, or with what it had told the user, it
// went on with the second, 4 of 4 and 2 of 2.
func (w window) says() string {
	s := []string{"This is a new context window. You asked for it with new_context, and it is done: do not ask for it again because of what is said above."}
	if w.byUser {
		s[0] = "This is a new context window: the user has started it."
	}
	s = append(s, "What was said and done before it is not here, and nothing sums it up.")
	if w.said > 0 {
		above := "The user's messages above are from before it, oldest first, word for word"
		if w.answers > 0 {
			above += ", and so are the answers you gave"
		}
		s = append(s, above+".")
	}
	switch {
	case w.said == 0:
	case w.byUser:
		s = append(s, "Do not answer them again: the user says next what they want. What they say about how to work still holds.")
	default:
		goOn, before := "Go on with what the last of them still asks for", ""
		if w.waiting > 1 {
			goOn = fmt.Sprintf("Go on with what the last %d of them still ask for", w.waiting)
		}
		if w.said > max(w.waiting, 1) {
			before = ", and take those before as dealt with, except for what they say about how to work"
		}
		s = append(s, goOn+before+".")
	}
	if !w.byUser {
		s = append(s, "Your note to yourself, in the call of new_context, says where you were.")
	}
	if w.left > 0 {
		s = append(s, fmt.Sprintf("There were more messages before those (%d), which are not here.", w.left))
	}
	return strings.Join(append(s, "Files, running commands and everything else outside this window are as you left them."), " ")
}

const noPictureAnew = "image content omitted because this is a new context window"

// answers are those in items that stay in a new window, by their place, and from where on
// the user has none: they wait for it.
//
// They are the model's own words, and stay that: put into a message of kcodex's, or the
// user's, what the model had copied from some file would be worth what theirs is.
func (k keeping) answers(items []codexapi.Item) (stay map[int]codexapi.Item, open int) {
	if !k.anew {
		return nil, len(items)
	}
	stay = map[int]codexapi.Item{}
	room, last := int64(ToldTokens), -1 // the last thing the user said
	settled := true                     // the model has done nothing after this, before the user said something else
	for i, it := range slices.Backward(items) {
		switch {
		case userinput.ByUser(it):
			settled, last = true, max(last, i)
		case settled && it.IsFinalAnswer(): // it may come in two parts, one after the other
			open = max(open, i+1)
			if room < leastCut {
				continue
			}
			it.ID = "" // the server knows it by the thought before it, and that is gone
			if tokencount.Item(it) > room {
				it = shortenAnswer(it, room)
			}
			stay[i], room = it, room-tokencount.Item(it)
		case it.FromModel(), it.IsToolOutput():
			settled = false // a model without phases: what it says before a call is no answer
		}
	}
	// What was said before a summary was answered as far as that says, and it is not there any more.
	// But if it was written in the middle of a turn, the last of it was not.
	if at := summed(items); at >= open && last >= open {
		open = min(at, last)
	}
	return stay, open
}

// shortenAnswer is it, an answer, in about n tokens: its start and its end.
func shortenAnswer(it codexapi.Item, n int64) codexapi.Item {
	text := (&codexapi.Response{Output: []codexapi.Item{it}}).FinalAnswer()
	for room := n; room > 0; room -= 8 { // about what it takes to say how much is gone
		it.Content = []codexapi.ContentPart{{Type: "output_text", Text: excerpt.Middle(text, excerpt.InTokens(room))}}
		if tokencount.Item(it) <= n {
			break
		}
	}
	return it
}
