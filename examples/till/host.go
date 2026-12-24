package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/programming-pupil/kernel-codex/kcodex"
)

// What goes over the pipe, a line of JSON each: from the till hello, and
// then calls to it, and a result for each, in any order. The till may say
// hello again at any time, with all it has now (Lesson 67).
type (
	hello struct {
		Tools []kcodex.DynamicTool `json:"tools"`
	}
	call struct {
		ID        string          `json:"id"`
		Namespace string          `json:"namespace"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	result struct {
		ID     string `json:"id"`
		Text   string `json:"text"`
		Failed bool   `json:"failed,omitempty"`
	}
)

// host is this program's end of the pipe.
type host struct {
	late func(id, text string)

	saying  sync.Mutex           // held while the session is told
	tools   []kcodex.DynamicTool // what the till said last that it has
	session *kcodex.Session      // that has them; nil until serve
	changed func(ts []kcodex.DynamicTool, err error)

	sending sync.Mutex // guards out: a write may block, if the till does not read
	out     *json.Encoder

	mu      sync.Mutex
	waiting map[string]chan result // by call; nil once the till is gone
}

// dial reads what tools the till has, and then its results as they come.
// late gets those nobody waits for.
func dial(from io.Reader, to io.Writer, late func(id, text string)) (*host, error) {
	in := json.NewDecoder(bufio.NewReader(from))
	var first hello
	if err := in.Decode(&first); err != nil {
		return nil, fmt.Errorf("the till did not say what it has: %w", err)
	}
	h := &host{tools: first.Tools, late: late, out: json.NewEncoder(to), waiting: map[string]chan result{}}
	go h.read(in)
	return h, nil
}

func (h *host) read(in *json.Decoder) {
	for {
		var r struct {
			result
			Tools *[]kcodex.DynamicTool `json:"tools"`
		}
		if err := in.Decode(&r); err != nil {
			break
		}
		if r.Tools != nil {
			h.now(*r.Tools) // before the next line is read: what it said first is so first
			continue
		}
		h.mu.Lock()
		ch := h.waiting[r.ID]
		delete(h.waiting, r.ID)
		h.mu.Unlock()
		if ch != nil {
			ch <- r.result // has room
		} else {
			h.late(r.ID, r.Text)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, ch := range h.waiting {
		close(ch)
	}
	h.waiting = nil
}

// serve has s get the tools the till has, now and whenever it says that it
// has others; changed hears of those, and why s could not have them. A
// session gone on with has the tools of the till it had, which may have
// been another. Lesson 67.
func (h *host) serve(ctx context.Context, s *kcodex.Session, changed func([]kcodex.DynamicTool, error)) error {
	h.saying.Lock()
	defer h.saying.Unlock()
	h.session, h.changed = s, changed
	return s.ReplaceDynamicTools(ctx, h.tools)
}

// now notes that the till has ts from here on, and tells the session.
func (h *host) now(ts []kcodex.DynamicTool) {
	h.saying.Lock()
	defer h.saying.Unlock()
	h.tools = ts
	if h.session != nil {
		h.changed(ts, h.session.ReplaceDynamicTools(context.Background(), ts))
	}
}

var errGone = errors.New("the till is gone")

// run is Config.RunDynamicTool: it sends c to the till, and waits for its
// result, or for ctx, when kcodex no longer wants it. The till is not told
// of that: money half paid out is worse than paid.
func (h *host) run(ctx context.Context, c kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
	ch := make(chan result, 1)
	h.mu.Lock()
	if h.waiting == nil {
		h.mu.Unlock()
		return kcodex.ToolResult{}, fmt.Errorf("%w: %s was not called", errGone, c)
	}
	h.waiting[c.CallID] = ch // before it is sent: the result may be quick
	h.mu.Unlock()
	h.sending.Lock()
	err := h.out.Encode(call{ID: c.CallID, Namespace: c.Namespace, Name: c.Name, Arguments: c.Arguments})
	h.sending.Unlock()
	if err != nil {
		return kcodex.ToolResult{}, fmt.Errorf("%w: %w", errGone, err)
	}
	select {
	case r, ok := <-ch:
		return taken(c, r, ok)
	case <-ctx.Done():
	}
	h.mu.Lock()
	_, waits := h.waiting[c.CallID]
	delete(h.waiting, c.CallID)
	h.mu.Unlock()
	if !waits { // the result came at the same moment: it is worth more
		r, ok := <-ch
		return taken(c, r, ok)
	}
	return kcodex.ToolResult{}, ctx.Err()
}

func taken(c kcodex.DynamicToolCall, r result, ok bool) (kcodex.ToolResult, error) {
	switch {
	case !ok:
		return kcodex.ToolResult{}, fmt.Errorf("%w: whether %s was done, nobody knows", errGone, c)
	case r.Failed:
		return kcodex.ToolResult{}, errors.New(r.Text)
	}
	return kcodex.ToolResult{Text: r.Text}, nil
}
