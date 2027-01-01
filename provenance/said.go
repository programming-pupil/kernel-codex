package provenance

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"

	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tools"
)

// who said something, as far as it matters here. What kcodex says is not looked at: where a
// command is in that, kcodex repeats it.
type who int

const (
	user  who = iota // the user, here or in their own rules; or whoever set kcodex up for them
	model            // the model, to the user or in a call
	other            // what the model got to read
)

// said is something that was said.
type said struct {
	who  who
	web  bool            // of other: the web search found it
	from approval.Origin // of other: where
	text string          // plain
}

// read is what was said in items, in their order.
func read(items []codexapi.Item, w Where) (all []said) {
	calls := map[string]codexapi.Item{}
	add := func(s said, text string) {
		if s.text = plain(text); s.text != "" {
			all = append(all, s)
		}
	}
	add(said{who: user}, w.Own)
	for _, it := range items {
		switch {
		case it.Type == "message" && it.Role == "assistant":
			for _, p := range it.Content {
				add(said{who: model}, p.Text)
			}
		case it.Type == "message":
			for i, p := range it.Content {
				var n *codexapi.Note
				if len(it.Notes) == len(it.Content) {
					n = &it.Notes[i]
				}
				for _, s := range author(it, n, p.Text, w.Trusted) {
					add(s, s.text)
				}
			}
		case it.IsToolCall():
			calls[it.CallID] = it
			for _, v := range values(it.CallInput()) {
				add(said{who: model}, v)
			}
		case it.IsToolOutput(), it.IsContextOutput():
			s := said{who: other, from: approval.Origin{From: approval.FromTool}}
			if c, ok := calls[it.CallID]; ok {
				s.web = tools.IsWebRun(c.Namespace, c.Name)
				s.from.Tool, s.from.Call = c.QualifiedName(), calledFor(c)
				if s.from.Tool == "request_user_input" { // Lesson 61: what the user answered
					s.who = user
				}
			}
			r := it.Result()
			add(s, r.Text)
			for _, p := range r.Parts {
				add(s, p.Text)
			}
			if vs := values(r.Text); !slices.Equal(vs, []string{r.Text}) { // a script's, in JSON
				add(s, strings.Join(vs, "\n"))
			}
		}
	}
	return all
}

// author is who wrote text, a part of the message it, and noted as n. It goes by the note,
// and never by what the words say they are. Where nothing was noted, in a file of a kcodex
// before Lesson 87, or for a name nobody knows, the words are not taken for the user's: here
// that would be to say nothing (userinput.ByUser leans the other way).
func author(it codexapi.Item, n *codexapi.Note, text string, trusted bool) []said {
	switch {
	case n == nil && it.Role == fragment.User:
		return []said{{who: other, from: approval.Origin{From: approval.FromTool}, text: text}}
	case n == nil:
		return nil
	case n.By.Type == codexapi.ByUser, strings.HasPrefix(n.Kind, codexapi.UserKind):
		return []said{{who: user, text: text}}
	case n.By.Type == codexapi.ByAgentsMD:
		if trusted || !agentsmd.HasProject(text) {
			return []said{{who: user, text: text}}
		}
		return []said{{who: other, from: approval.Origin{From: approval.FromRules}, text: text}}
	case n.By.Type == codexapi.ByProgram && it.Role == fragment.User: // Lesson 82: from outside, it said
		return []said{{who: other, from: approval.Origin{From: approval.FromTool}, text: text}}
	case slices.Contains([]string{codexapi.ByProgram, codexapi.ByInstructions, codexapi.ByAdmin}, n.By.Type):
		return []said{{who: user, text: text}}
	case n.Kind == fragment.Of(fragment.ConversationSummary).Name:
		return []said{{who: other, from: approval.Origin{From: approval.FromSummary}, text: text}}
	case n.Kind == fragment.Of(fragment.UserShell).Name:
		// The command is the user's. What it printed is not, and they are in one text.
		command, printed := fragment.ShellParts(text)
		return []said{{who: user, text: command}, {who: other, from: approval.Origin{From: approval.FromTool, Call: command}, text: printed}}
	}
	return nil
}

// calledFor is what c was called for, where there is one thing to say: the command, the
// file, the script.
func calledFor(c codexapi.Item) string {
	if c.Type == "custom_tool_call" && c.Name == tools.CodeModeName {
		return c.Input
	}
	var args map[string]any
	if json.Unmarshal([]byte(c.Arguments), &args) == nil {
		for _, k := range []string{"cmd", "path", "code"} {
			if s, ok := args[k].(string); ok {
				return s
			}
		}
	}
	return ""
}

// plain is text without what may be written one way or another and means the same: quotes,
// the marks of Markdown around code, a \ before the end of a line; and with one space where
// there is any.
func plain(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	space := false
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			space = b.Len() > 0
			continue
		case strings.ContainsRune("'\"`\\", r):
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// says says whether words are in text, both plain, and not as a part of longer ones: make
// test is not in make test-all.
//
// With site, words is the site of an address: what comes before it and after may be the rest
// of the address, and not of another site's name.
func says(text, words string, site bool) bool {
	on := goesOn
	if site {
		on = func(rest string) bool { return rest != "" && (inWord(rest[0]) || rest[0] == '.' && goesOn(rest)) }
	}
	for at := 0; ; at++ {
		i := strings.Index(text[at:], words)
		if i < 0 {
			return false
		}
		at += i
		if !goesBefore(text[:at]) && !on(text[at+len(words):]) {
			return true
		}
	}
}

// goesBefore says whether rest, what comes before the words, is of the first of them:
// shop.test is not in blog.shop.test. A dot at the end of a sentence is not.
func goesBefore(rest string) bool {
	n := len(rest)
	return n > 0 && inWord(rest[n-1]) || n > 1 && rest[n-1] == '.' && inWord(rest[n-2])
}

func inWord(c byte) bool {
	return c == '_' || c == '-' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// goesOn says whether rest, what comes after the words, is of the last of them. A dot at the
// end of a sentence is not.
func goesOn(rest string) bool {
	if rest == "" {
		return false
	}
	return inWord(rest[0]) || strings.IndexByte("./:?=&%", rest[0]) >= 0 && len(rest) > 1 && inWord(rest[1])
}
