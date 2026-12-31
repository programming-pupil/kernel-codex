package handoff

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Said is one thing the user said: a paragraph of a message, or an answer to a
// question.
type Said struct {
	Text string `json:"text"`
	// Asked is the question it answers, as the model put it; "": none. "Yes" says
	// nothing without it.
	Asked string `json:"asked,omitempty"`
	// With is what came with it and is not here: pictures, and the files they are in.
	With string `json:"with,omitempty"`
}

// String is s on one line or more, the question before it, and what came with it after it.
func (s Said) String() string {
	text := s.Text
	if s.Asked != "" {
		text = fmt.Sprintf("(asked: %q) %s", strings.Join(strings.Fields(s.Asked), " "), text)
	}
	if s.With != "" {
		text = strings.TrimSpace(text + " (with " + s.With + ")")
	}
	return text
}

// SaidIn is all that the user said in items, in order, a paragraph at a time. Of what
// kcodex, a program or the model said, it has nothing: nor of what they said in a session
// before that one (Brief.Said), which is not in its messages for that.
//
// A paragraph, not a message: "add the test; and by the way, never touch the lock file"
// has one half that is done tomorrow, and one that holds for good.
func SaidIn(items []codexapi.Item) []Said {
	var all []Said
	asked := map[string]map[string]string{} // the questions of a call, by their ids
	for _, it := range items {
		switch {
		case it.IsToolCall() && it.Name == "request_user_input":
			asked[it.CallID] = questions(it.Arguments)
		case it.IsToolOutput():
			if qs := asked[it.CallID]; qs != nil {
				all = append(all, answers(it.Output, qs)...)
			}
		case it.Type == "message" && it.Role == fragment.User:
			if rs, ok := userinput.Replies(it.Content); ok && userinput.ByUser(it) {
				for _, r := range rs {
					all = append(all, Said{Text: strings.TrimSpace(r.Answer), Asked: r.Question})
				}
				continue
			}
			words, n := userinput.SaidIn(it)
			with, had := pictures(it, n), len(all)
			for _, w := range words {
				for _, p := range paragraphs(w) {
					all = append(all, Said{Text: p, With: with}) // each: who can tell which it is about?
				}
			}
			if len(all) == had {
				all = append(all, Said{With: with})
			}
		}
	}
	return slices.DeleteFunc(all, func(s Said) bool { return s.Text == "" && s.With == "" })
}

// pictures says that there were n in the message it, and where: a picture is not copied, but
// "make it look like this" says nothing to who does not know that there was one.
func pictures(it codexapi.Item, n int) string {
	if n == 0 {
		return ""
	}
	var files []string
	for _, p := range it.Content {
		if path := userinput.LabelPath(p); path != "" {
			files = append(files, strconv.Quote(path))
		}
	}
	s := "a picture that is not here"
	if n > 1 {
		s = fmt.Sprintf("%d pictures that are not here", n)
	}
	if len(files) > 0 {
		s += "; look in " + strings.Join(files, ", ")
	}
	return s
}

// questions are the questions that a call of request_user_input asks, by their ids.
func questions(arguments string) map[string]string {
	var args struct {
		Questions []struct {
			ID       string `json:"id"`
			Question string `json:"question"`
		} `json:"questions"`
	}
	qs := map[string]string{}
	if json.Unmarshal([]byte(arguments), &args) == nil {
		for _, q := range args.Questions {
			qs[q.ID] = q.Question
		}
	}
	return qs
}

// answers are the user's in the output of that call (ask.Answers), in the order of the
// questions' ids: the output has no other.
func answers(output string, qs map[string]string) (all []Said) {
	var out struct {
		Answers map[string]struct {
			Answers []string `json:"answers"`
		} `json:"answers"`
	}
	if json.Unmarshal([]byte(output), &out) != nil {
		return nil // the user was not asked, or did not answer
	}
	var ids []string
	for id := range out.Answers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if text := strings.TrimSpace(strings.Join(out.Answers[id].Answers, "; ")); text != "" {
			all = append(all, Said{Text: text, Asked: qs[id]})
		}
	}
	return all
}

// paragraphs is text cut at its empty lines, but for those between two ``` lines: what
// was pasted stays in one piece.
func paragraphs(text string) (ps []string) {
	var b strings.Builder
	fenced := false
	flush := func() {
		if p := strings.TrimSpace(b.String()); p != "" {
			ps = append(ps, p)
		}
		b.Reset()
	}
	for line := range strings.Lines(strings.ReplaceAll(text, "\r\n", "\n")) {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
		}
		if !fenced && strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		b.WriteString(line)
	}
	flush()
	return ps
}

const (
	// maxEach is how much of one paragraph is in the list, in tokens. The model has read
	// it where it stands: here it is only to know which one it is.
	maxEach = 300
	// maxList is how much the list takes in all. It is there twice, and the second time
	// the server has none of it in its cache.
	maxList = 8_000
)

// numbered is said as the model gets to see it, each with its number, from 1 on, and how
// many of the first are not in it, for want of room: what was said last is what holds.
func numbered(said []Said) (list string, left int) {
	lines := make([]string, len(said))
	total := 0
	for i, s := range slices.Backward(said) {
		lines[i] = fmt.Sprintf("%d. %s", i+1, excerpt.Middle(s.String(), excerpt.InTokens(maxEach)))
		if total += excerpt.Tokens(lines[i]); total > maxList {
			left = i + 1
			break
		}
	}
	return strings.Join(lines[left:], "\n"), left
}
