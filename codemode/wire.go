package codemode

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"
	"unicode/utf8"
)

// Lesson 74: what kcodex and the process a script runs in say to each other,
// over the process's stdin and stdout: one message a line, in JSON. It can be
// read with cat, and written by hand. Codex has gRPC there, made for one host
// that serves every session at once, over a connection that may be a socket;
// here a process has one script, and the pipe it was started with.

// protocol is the version of all this. Both ends are the same program, but
// the file may have been replaced since kcodex was started.
const protocol = 1

const (
	// maxPayload is how long may be what goes over in one piece: the input of
	// a call, its result, a picture. Text is sent in pieces of maxPiece.
	maxPayload = 8 << 20
	maxPiece   = 1 << 20
	// maxLine is how long a line may be: maxPayload, if JSON writes each byte
	// of it with six, "\u0001", and some more.
	maxLine = 6*maxPayload + 1<<20
	// linger is how long what a script shows may lie in the process, if
	// something went just before: a script that shows a million lines makes no
	// million writes. Whatever else it says goes at once, and takes that along.
	linger = 20 * time.Millisecond
)

// message is a line. Type says which it is, and what else is set.
type message struct {
	Type string `json:"type"`

	Protocol int      `json:"protocol,omitempty"` // ready
	Script   *program `json:"script,omitempty"`   // run

	ID     int             `json:"id,omitempty"`   // call, got, reply: which call
	Tool   int             `json:"tool,omitempty"` // call: the tool's place among the script's
	Key    string          `json:"key,omitempty"`  // put, get
	Text   string          `json:"text,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`   // reply
	Failed bool            `json:"failed,omitempty"` // reply
	None   bool            `json:"none,omitempty"`   // answer: there is nothing under that key

	Kind   string   `json:"kind,omitempty"`   // end
	Lines  []string `json:"lines,omitempty"`  // end
	Unseen []string `json:"unseen,omitempty"` // end
}

// What the process says. It speaks first, with ready, and last, with end.
const (
	msgReady   = "ready"
	msgShow    = "show" // text(Text)
	msgMore    = "more" // the rest of a text too long for one message
	msgPicture = "picture"
	msgCall    = "call"   // tools.name(Text)
	msgGot     = "got"    // the script has the reply of a call
	msgPut     = "put"    // store(Key, Text): an answer comes
	msgGet     = "get"    // load(Key): an answer comes
	msgNotify  = "notify" // an answer comes
	msgYield   = "yield"
	msgDocs    = "docs"  // ALL_TOOLS: an answer comes
	msgAlive   = "alive" // nothing, every few seconds
	msgEnd     = "end"
)

// What kcodex says.
const (
	msgRun    = "run"
	msgReply  = "reply"  // of a call
	msgAnswer = "answer" // to put, get, notify, docs: a script asks one thing at a time
)

// program is what run brings: a Script, without what stays here.
type program struct {
	Source string
	Tools  []tool
	Limits Limits
}

// The kinds of an end: how the script came to it.
const (
	endDone   = ""       // it got to its end, or called exit()
	endScript = "script" // a *ScriptError: Text and Lines
	endLimit  = "limit"  // it was stopped, or never ran: Text says why
)

// speaker writes messages. It is safe for use by many goroutines.
type speaker struct {
	mu    sync.Mutex
	w     *bufio.Writer
	flush *time.Timer // set: something lies here, and will go when it fires
	last  time.Time   // when something went that need not have gone at once
}

func newSpeaker(w io.Writer) *speaker { return &speaker{w: bufio.NewWriterSize(w, 1<<16)} }

// say sends m, now or soon. An error is not told: it means that the other end
// is gone, and whoever reads from it hears that.
func (s *speaker) say(m message, now bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	enc := json.NewEncoder(s.w)
	enc.SetEscapeHTML(false) // six bytes for each < of a page
	if err := enc.Encode(m); err != nil && m.Data != nil {
		m.Data = nil // it is no JSON, whatever the tool said: the script gets Text
		_ = enc.Encode(m)
	}
	since := time.Since(s.last)
	switch {
	case now:
		s.push()
	case since >= linger:
		s.push()
		s.last = time.Now()
	case s.flush == nil:
		s.flush = time.AfterFunc(linger-since, s.out)
	}
}

// out sends what lies here.
func (s *speaker) out() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.push()
	s.last = time.Now()
}

func (s *speaker) push() {
	if s.flush != nil {
		s.flush.Stop()
		s.flush = nil
	}
	_ = s.w.Flush()
}

// errNonsense is a line that is no message, or not one that can come now.
type errNonsense struct{ what string }

func (e errNonsense) Error() string { return e.what }

// listener reads messages. What it reads is not trusted: the other end may
// be a script that has got the better of its engine.
type listener struct{ r *bufio.Reader }

func newListener(r io.Reader) *listener { return &listener{bufio.NewReaderSize(r, 1<<16)} }

// next is the next message. A line that was not ended is none: whoever wrote
// it died over it. The error is io.EOF then, too.
func (l *listener) next() (m message, err error) {
	var line []byte
	for {
		part, err := l.r.ReadSlice('\n')
		if len(line)+len(part) > maxLine {
			return m, errNonsense{fmt.Sprintf("a line of more than %d MB", maxLine>>20)}
		}
		if err == nil && line == nil {
			line = part // whole, and not kept
			break
		}
		line = append(line, part...)
		if err == nil {
			break
		} else if !errors.Is(err, bufio.ErrBufferFull) {
			return m, io.EOF
		}
	}
	if err := json.Unmarshal(line, &m); err != nil {
		return m, errNonsense{fmt.Sprintf("a line that is no message: %.80q", line)}
	}
	return m, nil
}

// pieces are text in pieces that fit a message, no character cut in two.
func pieces(text string) []string {
	var out []string
	for len(text) > maxPiece {
		n := maxPiece
		for n > maxPiece-utf8.UTFMax && !utf8.RuneStart(text[n]) {
			n--
		}
		out, text = append(out, text[:n]), text[n:]
	}
	return append(out, text)
}

// How much of a script's errors goes over: more than anybody reads.
const (
	maxError  = 64 << 10
	maxUnseen = 100
)

func endOf(err error, unseen []string) message {
	m := message{Type: msgEnd}
	var wrong *ScriptError
	switch {
	case errors.As(err, &wrong):
		m.Kind, m.Text, m.Lines = endScript, short(wrong.Message, maxError), wrong.Lines
	case err != nil:
		m.Kind, m.Text = endLimit, short(err.Error(), maxError)
	}
	for _, e := range unseen[:min(len(unseen), maxUnseen)] {
		m.Unseen = append(m.Unseen, short(e, maxError))
	}
	return m
}

func (m message) err() error {
	switch m.Kind {
	case endDone:
		return nil
	case endScript:
		return &ScriptError{Message: m.Text, Lines: slices.Clone(m.Lines)}
	}
	return errors.New(m.Text)
}

// short is text, or as much of its start as n bytes are.
func short(text string, n int) string {
	if len(text) <= n {
		return text
	}
	return text[:cut([]byte(text[:n+1]), n, -1)] + "…"
}
