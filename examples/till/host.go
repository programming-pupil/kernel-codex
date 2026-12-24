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

// What goes over the pipe, a line of JSON each: hello, once, from the
// till; then calls to it, and a result for each, in any order.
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
	tools []kcodex.DynamicTool // what the till said it has
	late  func(id, text string)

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
		var r result
		if err := in.Decode(&r); err != nil {
			break
		}
		h.mu.Lock()
		ch := h.waiting[r.ID]
		delete(h.waiting, r.ID)
		h.mu.Unlock()
		if ch != nil {
			ch <- r // has room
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
