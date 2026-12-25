package pluginhost

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/internal/lines"
)

// What kcodex and a plugin say to each other, over the plugin's stdin and
// stdout, one message a line, in JSON:
//
//	plugin  {"type":"ready","protocol":1}
//	kcodex  {"type":"ask","id":1,"state":{"cwd":"/w","model":"gpt-6-luna",…}}
//	plugin  {"type":"line","id":1,"text":"main, 3 files changed"}
//
// The plugin speaks first, once, and from then on only when asked. When its
// stdin ends, it is to end too. What it has to tell a person goes to stderr.
//
// Codex has frames there, four bytes of length and then so many bytes. That
// is less work for both ends, but a plugin is to be written by anybody: a
// shell script can write a line, and a line can be read by eye.

// protocol is the version of all this.
const protocol = 1

const (
	// maxLine is how long a line may be: for a text of maxText, plenty.
	maxLine = 64 << 10
	// maxText is how many characters of a text are shown.
	maxText = 200
)

type message struct {
	Type     string `json:"type"`
	Protocol int    `json:"protocol,omitempty"` // ready
	ID       int    `json:"id,omitempty"`       // ask, line: which question
	State    *State `json:"state,omitempty"`    // ask
	Text     string `json:"text,omitempty"`     // line
}

const (
	msgReady = "ready"
	msgAsk   = "ask"
	msgLine  = "line"
)

// State is what a plugin is told: enough to make a line of, and nothing of
// what was said in the session, by the user, the model or a tool.
type State struct {
	Cwd    string `json:"cwd"`
	Model  string `json:"model"`
	Effort string `json:"effort,omitempty"`

	// Running is whether a turn runs; Requests, how many went to the model
	// since kcodex was started, Seconds, how long it has been at it.
	Running  bool    `json:"running"`
	Requests int     `json:"requests"`
	Seconds  float64 `json:"seconds"`

	// The tokens of those requests. Cached ones are input ones too.
	InputTokens  int `json:"input_tokens"`
	CachedTokens int `json:"cached_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// errNonsense is something a plugin said that it cannot have meant to say:
// no message, or not one that can come now. Whatever it says next, there is
// no telling what it belongs to.
type errNonsense struct{ what string }

func (e errNonsense) Error() string {
	return "it said " + e.what + ". Its stdout is for answers; what it has to tell a person goes to stderr"
}

// next is the next message a plugin sends. The error is io.EOF when there is
// none, and errNonsense.
func next(r *lines.Reader) (m message, err error) {
	line, err := r.Next()
	switch {
	case errors.Is(err, lines.ErrTooLong):
		return m, errNonsense{fmt.Sprintf("a line of more than %d KB", maxLine>>10)}
	case err != nil:
		return m, err
	}
	if err := json.Unmarshal(line, &m); err != nil || m.Type == "" {
		return m, errNonsense{fmt.Sprintf("\"%s\", and that is no message", short(clean(string(line)), 60))}
	}
	return m, nil
}

// clean is what of a plugin's text is shown: one line, not too long, and
// nothing in it that a terminal would obey rather than show. ESC ]52 could
// otherwise write to the clipboard, and U+202E turns what follows around.
func clean(text string) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case unicode.Is(unicode.C, r) || r == utf8.RuneError || r == '\u2028' || r == '\u2029':
			return -1
		}
		return r
	}, text)
	return short(strings.TrimSpace(text), maxText)
}

// short is s, or its first n characters.
func short(s string, n int) string {
	for i := range s {
		if n--; n < 0 {
			return s[:i] + "…"
		}
	}
	return s
}
