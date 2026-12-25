package pluginhost

import (
	"bytes"
	"sync"
)

// tail keeps the end of what a plugin writes on stderr. It is a program that
// goes on for hours: what matters is what it said last, and a stack trace
// has the reason at its end. (Of a script's process the start is kept: what
// Go dies of comes first. Lesson 74.) Nothing is refused, however much comes:
// a plugin that cannot write to stderr stands still.
type tail struct {
	most int
	mu   sync.Mutex
	b    []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p[max(0, len(p)-t.most):]...)
	if over := len(t.b) - t.most; over > 0 {
		t.b = t.b[:copy(t.b, t.b[over:])]
	}
	return len(p), nil
}

// line is the last line that has something on it.
func (t *tail) line() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	b := bytes.TrimSpace(t.b)
	return string(b[bytes.LastIndexByte(b, '\n')+1:])
}
