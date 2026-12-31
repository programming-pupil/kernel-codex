package compact

import (
	"fmt"
	"slices"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// UserTokens is how much of what the user said stays word for word, at most:
// Codex's COMPACT_USER_MESSAGE_MAX_TOKENS.
const UserTokens = 20_000

// Room is that for a model whose window leaves so many tokens for the input, 0 if
// nobody knows: no more than a quarter of it. Codex has the one number for every
// model; one with room for 16,000 would be full again before it had begun.
func Room(window int64) int64 {
	if window <= 0 {
		return UserTokens
	}
	return min(UserTokens, window/4)
}

// leastCut is how much there has to be room for, for a part of a message to be
// kept: less than that says nothing.
const leastCut = 50

// Worth says whether there is anything in items that a summary could take the
// place of. The user's own words are not: they stay as they are. So there is not
// if all that came after the last summary is theirs, and to ask the model would
// be to pay for the same again.
func Worth(items []codexapi.Item) bool {
	return slices.ContainsFunc(items[Last(items)+1:], func(it codexapi.Item) bool {
		if it.Type != "message" {
			return it.Type != "additional_tools" && it.Type != "configuration_update" && !it.IsContextOutput()
		}
		k, _ := fragment.KindOf(it)
		return it.Role == "assistant" || k == fragment.UserShell
	})
}

// Settled is items without the last thing the user said, and all after it, if the model has done
// nothing about it yet: they stopped the turn at once, say. It is not to be asked for a summary with
// that at the end: it answers them instead. gpt-6-luna did so four times out of four, and in none of
// seven with its own answer behind the question. Lesson 105.
func Settled(items []codexapi.Item) []codexapi.Item {
	open := false
	for i, it := range slices.Backward(items) {
		if it.FromModel() || it.IsToolOutput() {
			if open {
				return items[:i+1]
			}
			return items
		}
		open = open || userinput.ByUser(it)
	}
	if open {
		return nil
	}
	return items
}

// Open says that there is such a thing in items.
func Open(items []codexapi.Item) bool { return len(Settled(items)) < len(items) }

// Short is a conversation made short.
type Short struct {
	Items []codexapi.Item
	// Said is how many of the user's messages are in it, Left how many there were
	// before those, which are not: since the conversation began.
	Said, Left int
	// Answers is how many of the answers to them are in it, the last ones: in a new window, for
	// otherwise the summary has what they said (StartAnew). Lesson 107.
	Answers int
}

// Replace is the conversation that takes the place of items: the instructions, if
// there are any; the user's messages, the latest of them, up to room tokens in
// all; and summary. items may be a conversation made short before: dropped is how
// many of the user's messages were left out then, for they are not in items.
//
// Whose message it is, the notes say (userinput.ByUser), not its words. What
// kcodex told the model besides is not in it: the tools there are, the rules, the
// directory. A turn that starts looks at what the model has been told, finds
// nothing, and tells it all of that as it is by then (session, catchUp). In a
// summary it would be as it was. What a program brought only that can tell again, and
// it need not: it stays (asIs).
//
// The user's messages are there because a summary says what they want in the
// model's words. They stay in the order they came, before the summary, for that
// is about them; so does Codex put them (build_compacted_history). The last one it
// has room for in part it has the start and the end of. Pictures go: they are
// most of what a conversation weighs, and the label says where the file is.
//
// A question the model asked and did not wait for stays, where it was among them,
// for as long as nobody has answered it: Lesson 99, waiting. So does what the model
// was given and could only look for again: Lesson 100, asIs. That comes first, and may
// take half of the room; the user's words have the rest, and all of it if there is
// nothing of the kind.
func Replace(items []codexapi.Item, instructions, summary string, room int64, dropped int) Short {
	short := replace(items, instructions, keeping{room: room}, dropped)
	short.Items = append(short.Items, fragment.New(fragment.ConversationSummary, "\n"+introduction(short.Said, short.Left)+"\n\n"+summary+"\n"))
	return short
}

// replace is Replace, but for the summary.
func replace(items []codexapi.Item, instructions string, k keeping, dropped int) Short {
	var short Short
	if instructions != "" {
		short.Items = append(short.Items, fragment.New(fragment.Instructions, instructions))
	}
	stay, said, left := k.kept(items)
	left += dropped
	short.Said, short.Left = said, left
	short.Items = append(short.Items, stay...)
	return short
}

// introduction is what the summary starts with: what it is, and what the messages
// before it are. Without that they look like questions nobody answered yet. Who
// wrote it, it does not say: that may have been another model (Lesson 98).
// (Codex's issue 42611 is about a model that answered them again. In eight tries
// gpt-6-luna did not, with this or with Codex's own words, which do not mention
// them.)
func introduction(said, left int) string {
	s := "The conversation up to here got long, and this summary has taken its place."
	if said > 0 {
		s += " The user's messages above are from before it, oldest first, and are here for their exact words: they have been dealt with as far as the summary says, so do not answer them again."
	}
	if left > 0 {
		s += fmt.Sprintf(" There were more before those (%d), which are not here.", left)
	}
	return s + " Go on from what the summary says."
}

// keeping is what stays of a conversation: of the user's messages, room tokens.
type keeping struct {
	room int64
	// anew: nothing sums up the rest (StartAnew). Lesson 107.
	anew bool
}

// kept are the user's messages in items, oldest first, the latest of them, room
// tokens in all, and among them the questions that wait for an answer, and what stays
// as it is (asIs); said is how many messages those are, left how many there were before.
func (k keeping) kept(items []codexapi.Item) (stay []codexapi.Item, said, left int) {
	room := k.room
	asked := waiting(items)
	answers, open := k.answers(items) // Lesson 107
	as, rest := asIs(items, room/2)   // Lesson 100
	room -= room/2 - rest
	full := false
	for i, it := range slices.Backward(items) {
		if these := as[i]; these != nil {
			for _, it := range slices.Backward(these) { // stay has the last first
				stay = append(stay, it)
			}
			continue
		}
		if out, ok := asked[it.CallID]; ok && it.IsToolCall() && !full {
			it.ID, out.ID = "", "" // the server knows them by what came before them, and that is gone
			if n := tokencount.Item(it) + tokencount.Item(out); n <= room {
				stay, room = append(stay, out, it), room-n
			}
			continue
		}
		if a, ok := answers[i]; ok {
			stay = append(stay, a)
			continue
		}
		if !userinput.ByUser(it) {
			continue
		}
		if i >= open {
			stay, said = append(stay, it), said+1
			continue
		}
		if full {
			left++
			continue
		}
		it = withNoFile(userinput.Theirs(it, k.noPicture()))
		n := tokencount.Item(it)
		if n > room {
			full = true
			if room < leastCut {
				left++
				continue
			}
			it, n = userinput.Shorten(it, room), room
		}
		stay, said, room = append(stay, it), said+1, room-n
	}
	slices.Reverse(stay)
	return stay, said, left
}

// waiting are the calls in items that asked the user something and went on
// (ask.AsyncTool), as long as one of their questions has no answer: by the call's
// id, the output of each.
//
// An answer is a message that names its question by the id, and the id is made of
// the call's: so an answer that comes later finds its question, whatever became of
// the conversation meanwhile; and who looks through it for what is open, to ask
// the user again, finds what they would have found in the long one. For that the
// call must stand where it stood: something else the user said after it may be
// what they had to say to it, and may not. gpt-6-luna, asked what was left to do,
// said so of such a question 2 times out of 2; with only the summary to go by,
// which had it in 3 of 6, not once in 2.
//
// Codex keeps no call: its client has the questions, for as long as it runs.
func waiting(items []codexapi.Item) map[string]codexapi.Item {
	answered := map[string]bool{}
	for _, it := range items {
		if it.Type == "message" && it.Role == fragment.User {
			rs, _ := userinput.Replies(it.Content)
			for _, r := range rs {
				answered[r.ID] = true
			}
		}
	}
	calls, asked := map[string]codexapi.Item{}, map[string]codexapi.Item{}
	for _, it := range items {
		switch {
		case it.IsToolCall():
			calls[it.CallID] = it
		case it.IsToolOutput():
			if slices.ContainsFunc(ask.PostedBy(calls[it.CallID], it.Output), func(q ask.Posted) bool { return !answered[q.ID] }) {
				asked[it.CallID] = it
			}
		}
	}
	return asked
}

const noPicture = "image content omitted because the conversation was summarized"

// noPicture is what stands in the place of a picture of the user's.
func (k keeping) noPicture() string {
	if k.anew {
		return noPictureAnew
	}
	return noPicture
}

// noFile goes after that where no label says which file it was: pasted, it came as bytes,
// and only the user has it. Lesson 100.
const noFile = ". There is no file of it here: to see it again, ask the user to attach it again"

// withNoFile is it, a message of the user's, with that said of the pictures it is true of.
func withNoFile(it codexapi.Item) codexapi.Item {
	for i, p := range it.Content {
		if (p.Text == noPicture || p.Text == noPictureAnew) && (i == 0 || userinput.LabelPath(it.Content[i-1]) == "") {
			it.Content[i].Text += noFile // Theirs has made the parts anew
		}
	}
	return it
}
