package codemode

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
)

type logged struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logged) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logged) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// TestLog: the log gets all the text a script shows, whatever is left out of
// what is taken, whenever somebody takes it, with what notify says when nobody
// is there to hear it at once; a picture, or a notify somebody heard, is not in it.
func TestLog(t *testing.T) {
	const script = `
		for (let i = 0; i < 1000; i++) text("line " + i);
		image("data:image/png;base64,iVBORw0KGgo=");
		text("");
		text("订单🙂\n");
		await tools.wait_for_it({});
		text("after");
		return {done: true};`
	var want strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&want, "line %d\n", i)
	}
	want.WriteString("\n订单🙂\n\nafter\n" + `{"done":true}`)

	log, asked, answer := &logged{}, make(chan struct{}), make(chan struct{})
	c := Start(t.Context(), Script{Source: script, Log: log, Limits: Limits{Shown: 1000}, Tools: []Tool{{Name: "wait_for_it",
		Call: func(context.Context, string) func() Reply {
			close(asked)
			return func() Reply { <-answer; return Reply{Text: "ok"} }
		}}}})
	<-asked
	first, over := c.Take()
	close(answer)
	<-c.Over()
	last, _ := c.Take()
	if over || first.Omitted == 0 || len(last.Shown) != 1 {
		t.Errorf("over %v, %d left out, then %d parts", over, first.Omitted, len(last.Shown))
	}
	if got := log.String(); got != want.String() {
		t.Errorf("the log has %d bytes, want %d: …%q", len(got), want.Len(), got[max(0, len(got)-60):])
	}
}
