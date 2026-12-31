package session

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// NoRoomError is why a turn stopped, or did not start: the next request would be too
// long, and to make the conversation short did not help, or cannot. What was said is
// all there. Lesson 96.
type NoRoomError struct {
	Model string
	// Size is about how big the request would be, its Window what the model takes.
	// Line is where that is too much: in the end the window itself.
	Size tokencount.Size
	Line int64
	// Times, if not 0, is how often in a row the conversation was made short in this
	// turn, only to be too long again after one reply. 0: the window does not hold
	// what stays in any case, or no summary made it any shorter.
	Times int
	// Alone: what the user said does not fit by itself. It was not sent, and is not
	// in the conversation: there, it would keep every turn after it from going.
	Alone bool
	// Parts are what takes the room, the largest first.
	Parts []Part
}

// Part is one of the things that take the room in a request.
type Part struct {
	What   string // one of the Parts below
	Tokens int64  // about how many
}

// What takes the room. Of these a summary takes the place of PartWork alone.
const (
	PartTools   = "the tools"
	PartTold    = "instructions, rules and environment"
	PartUser    = "your messages"
	PartSummary = "the summary"
	PartWork    = "what the model and its tools wrote"
	// PartUnknown is what the server counted, and kcodex cannot say where it is.
	PartUnknown = "what only the server counts"
)

// advice is what to do about each.
var advice = map[string]string{
	PartTools:   "Turn off tools you do not need here",
	PartTold:    "Shorten AGENTS.md or the instructions",
	PartUser:    "Put what is long into a file, and say which",
	PartSummary: "Start a new session, and tell it what matters of this one",
	PartWork:    "Have it read less at a time: some lines of a file, not all of it",
	PartUnknown: "Start a new session, and tell it what matters of this one",
}

func (e *NoRoomError) Error() string {
	var b strings.Builder
	switch {
	case e.Alone:
		fmt.Fprintf(&b, "your message is too long for %s: with what goes with every request it makes about %d tokens, and the model takes %d. It was not sent, and is not in the conversation.", e.Model, e.Size.Total(), e.Size.Window)
	case e.Times > 0:
		fmt.Fprintf(&b, "the conversation was made short %d times in a row, and was too long again one reply later each time: about %d tokens, where %d are too many. The turn stops here, for it would go on like that.", e.Times, e.Size.Total(), e.Line)
	default:
		fmt.Fprintf(&b, "there is no room for the next request: it would have about %d tokens, and %s takes %d. To make the conversation short does not help.", e.Size.Total(), e.Model, e.Size.Window)
	}
	fmt.Fprintf(&b, " What takes the room, about: %s. %s", partsText(e.Parts), advice[e.Parts[0].What])
	if e.Times > 0 && (e.Size.Window == 0 || e.Line < e.Size.Window*9/10) {
		b.WriteString(", or move the line up (model_auto_compact_token_limit)")
	}
	b.WriteString(".")
	return b.String()
}

func partsText(ps []Part) string {
	s := make([]string, len(ps))
	for i, p := range ps {
		s[i] = fmt.Sprintf("%s %d", p.What, p.Tokens)
	}
	return strings.Join(s, ", ")
}

// alone says whether what the user says to start a turn, with what the model has to
// be told of how things are and what stays of every conversation, is too long by
// itself; nil: it is not.
func (tc *turnContext) alone(m models.Info, items, fresh []codexapi.Item) *NoRoomError {
	line := tc.cfg.AutoCompact.Line(m)
	if line.Window == 0 || len(fresh) == 0 {
		return nil
	}
	if first := tc.startsWith(items); first != "" {
		fresh = slices.Concat([]codexapi.Item{fragment.New(fragment.Instructions, first)}, fresh)
	}
	a := inRequest{items: fresh, tools: tc.tools(fresh)}
	a.size = lastTurn{}.size(0, fresh, a.tools, line.Window)
	if a.size.Total() < line.Window {
		return nil
	}
	err := tc.noRoom(m, a, line.Window, 0)
	err.Alone = true
	return err
}

// partsOf is what the tokens of a request with items and the tools of r are of, about.
func partsOf(items []codexapi.Item, r *requestTools, size tokencount.Size) []Part {
	n := map[string]int64{PartTools: r.tokens(items)}
	for _, it := range items {
		kind, marked := fragment.KindOf(it)
		what := PartWork
		switch {
		case it.Type == "additional_tools":
			continue // in r.tokens
		case userinput.ByUser(it):
			what = PartUser
		case kind == fragment.ConversationSummary, it.IsSealed(): // Lesson 102
			what = PartSummary
		case it.Role == "developer" || marked && kind != fragment.UserShell:
			what = PartTold
		}
		n[what] += tokencount.Item(it)
	}
	var sum int64
	for _, t := range n {
		sum += t
	}
	if more := size.Total() - sum; more > size.Total()/10 {
		n[PartUnknown] = more
	}
	var out []Part
	for what, t := range n {
		if t > 0 {
			out = append(out, Part{what, t})
		}
	}
	slices.SortFunc(out, func(a, b Part) int { return cmp.Or(cmp.Compare(b.Tokens, a.Tokens), strings.Compare(a.What, b.What)) })
	return out
}
