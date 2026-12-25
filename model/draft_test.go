package model

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// TestDraft: a request is kept as the API takes it, the tools of Responses
// Lite in the input; its reply is whole, and says nothing; it carries what
// the Model it stands for does.
func TestDraft(t *testing.T) {
	d := &Draft{As: Chat{}}
	if got := CapabilitiesOf(d); got != (Chat{}).Capabilities() {
		t.Errorf("capabilities %+v, want those of Chat", got)
	}
	if got := CapabilitiesOf(&Draft{}); got != AllCapabilities {
		t.Errorf("capabilities %+v, standing for no Model", got)
	}
	p := Prompt{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("你好")}, ResponsesLite: true,
		Tools: []codexapi.Tool{{Type: "function", Name: "f"}}}
	s, err := d.Stream(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Collect(s)
	if err != nil || len(r.Output) != 0 || r.Status != "completed" {
		t.Errorf("the reply: %+v, %v", r, err)
	}
	if _, err := s.Recv(); !errors.Is(err, io.EOF) {
		t.Errorf("after the reply: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := d.Stream(ctx, p); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
	reqs := d.Requests()
	if len(reqs) != 1 || len(reqs[0].Input) != 2 || reqs[0].Input[0].Type != "additional_tools" || len(reqs[0].Tools) != 0 {
		t.Errorf("kept %+v", reqs)
	}
}
