package apitest_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// layers runs f once with each fake: the model behind its interface, and
// the API behind a local port with the real HTTP client in front. Both
// play the same script.
func layers(t *testing.T, f func(t *testing.T, m model.Model, prompts func() []model.Prompt), script ...modeltest.Reply) {
	t.Run("model", func(t *testing.T) {
		m := modeltest.New(t, script...)
		f(t, m, m.Prompts)
	})
	t.Run("http", func(t *testing.T) {
		s := apitest.New(t, script...)
		f(t, client(s), s.Prompts)
	})
}

func client(s *apitest.Server) model.Model {
	return model.Streaming{Client: &codexapi.Client{BaseURL: s.URL(), APIKey: "test", IdleTimeout: 200 * time.Millisecond}}
}

// One script, two layers: the same turn, the same events, the same
// requests. The model asks to read a file, then answers. The tool runs as
// the reply comes in, so it may be done before the reply is, or after:
// the reply's events come in their order, the tool's in theirs, and how
// the two interleave is the scheduler's to say, at either layer.
func TestSameScriptBothLayers(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/a.txt", []byte("42\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })

	var got [2][2][]string // the reply's events, the tool's
	var sent [2][]model.Prompt
	i := 0
	layers(t, func(t *testing.T, m model.Model, prompts func() []model.Prompt) {
		a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "fake", Tools: []kcodex.Tool{kcodex.ReadFile(root)}})
		if err != nil {
			t.Fatal(err)
		}
		s := a.Start(context.Background())
		defer func() { _ = s.Close() }()
		var reply, tool []string
		res, err := s.Run(context.Background(), "a.txt 里写的是几？", func(ev kcodex.Event) {
			switch ev.(type) {
			case kcodex.ToolStarted, kcodex.ToolDone:
				tool = append(tool, fmt.Sprintf("%T", ev))
			default:
				reply = append(reply, fmt.Sprintf("%T", ev))
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		got[i] = [2][]string{append(reply, res.LastMessage), tool}
		sent[i] = prompts()
		i++
	},
		modeltest.Calls(modeltest.Call("c1", "read_file", `{"path":"a.txt"}`)),
		modeltest.Answer("是 42。"),
	)
	if !reflect.DeepEqual(got[0], got[1]) {
		t.Errorf("events differ:\nmodel %q\nhttp  %q", got[0], got[1])
	}
	if !reflect.DeepEqual(sent[0], sent[1]) {
		t.Errorf("requests differ:\nmodel\n%s\nhttp\n%s", modeltest.Snapshot(sent[0]), modeltest.Snapshot(sent[1]))
	} else if len(sent[1]) != 2 || len(sent[1][1].Input) != 3 {
		t.Errorf("both layers sent, but not the turn the script plays:\n%s", modeltest.Snapshot(sent[1]))
	}
}

// A request the API would refuse gets the API's 400 at either layer, and
// uses no reply.
func TestRefusedTheSame(t *testing.T) {
	var errs []*codexapi.APIError
	layers(t, func(t *testing.T, m model.Model, _ func() []model.Prompt) {
		_, err := m.Stream(context.Background(), model.Prompt{Model: "fake", Input: []codexapi.Item{
			{Type: "function_call_output", CallID: "c9", Output: "孤儿结果"}}})
		var ae *codexapi.APIError
		if !errors.As(err, &ae) {
			t.Fatalf("err = %v", err)
		}
		errs = append(errs, ae)
	})
	if len(errs) != 2 || *errs[0] != *errs[1] {
		t.Errorf("errors differ: %+v", errs)
	}
}

// Every way a reply can fail reaches the turn as the same kind of error
// at either layer: Classify says the same of it, and so does Collect.
func TestErrorsTheSame(t *testing.T) {
	soon := time.Now().Add(30 * time.Second)
	half := modeltest.Calls(modeltest.Call("c1", "read_file", `{}`))
	half.Events = half.Events[:2] // Created and the call, no Completed
	cases := []struct {
		name  string
		reply modeltest.Reply
		want  string
	}{
		{"429 with Retry-After", modeltest.Fail(&codexapi.APIError{StatusCode: 429, Type: "requests",
			Code: "rate_limit_exceeded", Message: "Rate limit reached", RetryAt: soon}), "again, at +30s"},
		{"429 without", modeltest.Fail(&codexapi.APIError{StatusCode: 429, Type: "requests",
			Code: "rate_limit_exceeded", Message: "Rate limit reached"}), "fatal"},
		{"500", modeltest.Fail(&codexapi.APIError{StatusCode: 500, Type: "server_error", Message: "oops"}), "again"},
		{"no quota", modeltest.Fail(&codexapi.APIError{StatusCode: 429, Type: "insufficient_quota",
			Code: "insufficient_quota", Message: "You exceeded your current quota"}), "fatal"},
		{"cut short", half, "again"},
		// The script says when to try again, as kcodex's reader works it
		// out of the message: the fake model hands the error over as it
		// is, the fake server writes it out and the reader reads it back.
		{"error event", modeltest.Reply{Events: half.Events, End: &codexapi.StreamError{Event: "error",
			Code: "rate_limit_exceeded", Message: "Please try again in 3s.", RetryAt: time.Now().Add(3 * time.Second)}}, "again, at +3s"},
		{"response.failed", modeltest.Reply{Events: half.Events, End: &codexapi.StreamError{
			Event: "response.failed", Code: "server_error", Message: "The server had an error"}}, "again"},
		{"response.incomplete", modeltest.Reply{Events: half.Events, End: &codexapi.StreamError{
			Event: "response.incomplete", Code: "max_output_tokens", Message: "the reply stopped before it was finished"}}, "fatal"},
		{"gone quiet", modeltest.Reply{Events: half.Events, End: codexapi.ErrIdleTimeout}, "again"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var errs []error
			layers(t, func(t *testing.T, m model.Model, _ func() []model.Prompt) {
				errs = append(errs, collect(m))
				if got := verdict(errs[len(errs)-1]); got != c.want {
					t.Errorf("verdict = %q, want %q (err %v)", got, c.want, errs[len(errs)-1])
				}
			}, c.reply)
			if len(errs) == 2 && errText(errs[0]) != errText(errs[1]) {
				t.Errorf("errors differ:\nmodel %v\nhttp  %v", errs[0], errs[1])
			}
		})
	}
}

func collect(m model.Model) error {
	s, err := m.Stream(context.Background(), model.Prompt{Model: "fake"})
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	_, err = model.Collect(s)
	return err
}

// verdict is what Classify says, with when to try again rounded to the
// second: the HTTP layer says it in whole seconds.
func verdict(err error) string {
	v := model.Classify(err)
	if v.At.IsZero() {
		return v.Retry.String()
	}
	return fmt.Sprintf("%s, at +%ds", v.Retry, int(time.Until(v.At).Round(time.Second).Seconds()))
}

// errText is the error without what only one layer can say: the URL of
// the request, the time to try again.
func errText(err error) string {
	var ae *codexapi.APIError
	if errors.As(err, &ae) {
		return fmt.Sprintf("HTTP %d %s %s %s", ae.StatusCode, ae.Type, ae.Code, ae.Message)
	}
	var se *codexapi.StreamError
	if errors.As(err, &se) {
		return fmt.Sprintf("%s %s %s", se.Event, se.Code, se.Message)
	}
	return err.Error()
}

// One request more than the script gets a 500 and fails the test; a reply
// never asked for fails it too.
func TestScriptCount(t *testing.T) {
	f := &failures{}
	s := apitest.New(f, modeltest.Answer("一"))
	m := client(s)
	if err := collect(m); err != nil {
		t.Fatal(err)
	}
	var ae *codexapi.APIError
	if err := collect(m); !errors.As(err, &ae) || ae.StatusCode != 500 || ae.Message != "no responses queued" {
		t.Errorf("request 2: err = %v", err)
	}
	f.end()
	if len(f.errs) != 1 || !strings.Contains(f.errs[0], "request 2 has no reply: the script has 1") {
		t.Errorf("failures = %q", f.errs)
	}

	f = &failures{}
	apitest.New(f, modeltest.Answer("一"), modeltest.Answer("二"))
	f.end()
	if len(f.errs) != 1 || !strings.Contains(f.errs[0], "2 of 2 scripted replies were never asked for") {
		t.Errorf("failures = %q", f.errs)
	}
}

// failures stands in for *testing.T to catch the failures the fake
// reports; any other method of testing.TB would panic.
type failures struct {
	testing.TB
	errs     []string
	cleanups []func()
}

func (f *failures) Helper() {}
func (f *failures) Errorf(format string, args ...any) {
	f.errs = append(f.errs, fmt.Sprintf(format, args...))
}
func (f *failures) Cleanup(fn func()) { f.cleanups = append(f.cleanups, fn) }
func (f *failures) end() {
	for i := len(f.cleanups) - 1; i >= 0; i-- {
		f.cleanups[i]()
	}
}

// A stream recorded from the real API, played back by the fake server,
// reads as the same events: the fake writes SSE the way the API does, as
// far as kcodex can tell.
func TestRecordedStream(t *testing.T) {
	raw, err := os.ReadFile("../testdata/stream_commentary_calls.sse")
	if err != nil {
		t.Fatal(err)
	}
	real := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write(raw)
	}))
	defer real.Close()
	want := events(t, model.Streaming{Client: &codexapi.Client{BaseURL: real.URL, APIKey: "test"}})

	s := apitest.New(t, modeltest.Reply{Events: want})
	got := events(t, client(s))
	for i := range max(len(got), len(want)) {
		if g, w := at(got, i), at(want, i); g != w {
			t.Fatalf("event %d of %d/%d:\nplayed back %s\nrecorded    %s", i, len(got), len(want), g, w)
		}
	}
	if len(want) < 10 {
		t.Errorf("only %d events recorded", len(want))
	}
}

// at is event i as JSON, the way kcodex would send it on: an empty list
// and no list at all are the same to kcodex (the API sends "content": []
// on a reasoning item; kcodex leaves an empty content out).
func at(evs []codexapi.Event, i int) string {
	if i >= len(evs) {
		return "(none)"
	}
	b, err := json.Marshal(evs[i])
	if err != nil {
		return err.Error()
	}
	return fmt.Sprintf("%T %s", evs[i], b)
}

func events(t *testing.T, m model.Model) []codexapi.Event {
	t.Helper()
	s, err := m.Stream(context.Background(), model.Prompt{Model: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	var out []codexapi.Event
	for {
		ev, err := s.Recv()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, ev)
	}
}
