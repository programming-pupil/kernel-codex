package kcodex

import (
	"context"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// echo is a tool of the tests' own, made the way a program makes one.
var echo = NewTool(FunctionTool("echo", "说回参数。", []byte(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"],"additionalProperties":false}`)),
	func(_ context.Context, a struct{ Text string }) (string, error) { return a.Text, nil })

func TestNewChecksConfig(t *testing.T) {
	fake := modeltest.New(t)
	for _, c := range []struct {
		name string
		cfg  Config
		want string // in the error; "" for none
	}{
		{"fake model", Config{Model: fake, ModelName: "gpt-6-luna"}, ""},
		{"api key", Config{APIKey: "k", ModelName: "gpt-6-luna"}, ""},
		{"no model name", Config{Model: fake}, "ModelName is empty"},
		{"no key", Config{ModelName: "gpt-6-luna"}, "APIKey is empty"},
		{"same tool twice", Config{Model: fake, ModelName: "m", Tools: []Tool{echo, echo}}, "echo"},
		{"negative MaxTurns", Config{Model: fake, ModelName: "m", MaxTurns: -1}, "MaxTurns"},
	} {
		_, err := New(c.cfg)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: error %v, want one about %q", c.name, err, c.want)
		}
	}
}

// TestNewDefaults: what a program leaves out is Codex's default, not the
// zero value of the packages below, which keeps the lessons' old behavior.
func TestNewDefaults(t *testing.T) {
	a, err := New(Config{APIKey: "k", ModelName: "gpt-6-luna", Tools: []Tool{echo}})
	if err != nil {
		t.Fatal(err)
	}
	e := a.cfg.Engine
	if e.Process != engine.Streaming {
		t.Errorf("Process = %v, want Streaming", e.Process)
	}
	if e.Retry.Max != DefaultMaxRetries || e.Retry.Offline == nil {
		t.Errorf("Retry = {Max: %d, Offline set: %v}, want %d and set", e.Retry.Max, e.Retry.Offline != nil, DefaultMaxRetries)
	}
	if !a.cfg.InstantInterrupt {
		t.Error("InstantInterrupt is off")
	}
	if e.Parallel == nil || e.RunTool == nil || len(e.Tools) != 1 {
		t.Errorf("tools not wired: Parallel %v, RunTool %v, %d specs", e.Parallel != nil, e.RunTool != nil, len(e.Tools))
	}
	if e.Reasoning != nil {
		t.Errorf("Reasoning = %+v, want none sent", e.Reasoning)
	}
	s, ok := e.Model.(model.Streaming)
	if !ok || s.Client.BaseURL != codexapi.DefaultBaseURL || s.Client.APIKey != "k" {
		t.Errorf("Model = %#v, want the Responses API with the key", e.Model)
	}
}

func TestNewMaxRetries(t *testing.T) {
	for _, c := range []struct {
		max     int
		want    int
		offline bool
	}{{0, DefaultMaxRetries, true}, {2, 2, true}, {-1, 0, false}} {
		a, err := New(Config{Model: modeltest.New(t), ModelName: "m", MaxRetries: c.max})
		if err != nil {
			t.Fatal(err)
		}
		if r := a.cfg.Engine.Retry; r.Max != c.want || (r.Offline != nil) != c.offline {
			t.Errorf("MaxRetries %d: Max %d, Offline set %v; want %d, %v", c.max, r.Max, r.Offline != nil, c.want, c.offline)
		}
	}
}

func TestToolSpecs(t *testing.T) {
	a, err := New(Config{Model: modeltest.New(t), ModelName: "m", Tools: []Tool{echo, ReadFile(nil), ListDir(nil)}})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range a.ToolSpecs() {
		names = append(names, s.Name)
	}
	if got := strings.Join(names, " "); got != "echo read_file list_dir" {
		t.Errorf("tools %q, want them in the order given", got)
	}
}

func TestCloseTwice(t *testing.T) {
	a, err := New(Config{Model: modeltest.New(t), ModelName: "m"})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(context.Background())
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}
