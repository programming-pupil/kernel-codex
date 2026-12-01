package main

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// timed is a fake model whose replies come in at set times, as a real
// one's do: each event at its offset from when the request went out.
type timed struct {
	mu      sync.Mutex
	replies [][]at
}

type at struct {
	after time.Duration
	ev    codexapi.Event
}

func (m *timed) Stream(ctx context.Context, _ model.Prompt) (model.Stream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.replies[0]
	m.replies = m.replies[1:]
	return &timedStream{ctx: ctx, start: time.Now(), events: r}, nil
}

type timedStream struct {
	ctx    context.Context
	start  time.Time
	events []at
}

func (s *timedStream) Recv() (codexapi.Event, error) {
	if len(s.events) == 0 {
		return nil, io.EOF
	}
	e := s.events[0]
	s.events = s.events[1:]
	select {
	case <-time.After(time.Until(s.start.Add(e.after))):
		return e.ev, nil
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	}
}

func (s *timedStream) Close() error { return nil }

// TestDebugPipelineTimes is Lesson 13's experiment, in four runs of debug
// pipeline. The model asks for three files, one call every 100ms, and the
// reply is whole at 400ms; every call takes 300ms (-delay). The runs
// differ in when calls start (-mode) and whether they may run together
// (-serial). Run with -v to see each timeline.
func TestDebugPipelineTimes(t *testing.T) {
	read := func(id, path string) codexapi.Item {
		return modeltest.Call(id, "read_file", `{"path":"`+path+`"}`)
	}
	ms := time.Millisecond
	for _, tt := range []struct {
		mode   string
		serial bool
		want   time.Duration // when the answer is in: the last call's end, then 50ms for the answer
	}{
		{"after-complete", true, (400 + 3*300 + 50) * ms},
		{"after-complete", false, (400 + 300 + 50) * ms},
		{"streaming", true, (100 + 3*300 + 50) * ms},
		{"streaming", false, (300 + 300 + 50) * ms},
	} {
		name := tt.mode + map[bool]string{true: "/serial", false: "/together"}[tt.serial]
		t.Run(name, func(t *testing.T) {
			useModel(t, &timed{replies: [][]at{{
				{0, codexapi.Created{ResponseID: "resp_1"}},
				{100 * ms, codexapi.OutputItemDone{Item: read("call_1", "go.mod")}},
				{200 * ms, codexapi.OutputItemDone{Item: read("call_2", "Makefile")}},
				{300 * ms, codexapi.OutputItemDone{Item: read("call_3", ".github/workflows/ci.yml")}},
				{400 * ms, codexapi.Completed{ResponseID: "resp_1"}},
			}, {
				{50 * ms, codexapi.OutputItemDone{Item: modeltest.Message("final_answer", "Go 1.25。")}},
				{50 * ms, codexapi.Completed{ResponseID: "resp_2"}},
			}}})
			workDir(t)
			args := []string{"debug", "pipeline", "-mode", tt.mode, "-delay", "300ms"}
			if tt.serial {
				args = append(args, "-serial")
			}
			var stdout, stderr bytes.Buffer
			start := time.Now()
			if code := run(append(args, "要哪个 Go 版本？"), &stdout, &stderr); code != 0 {
				t.Fatalf("exit %d: %s", code, stderr.String())
			}
			took := time.Since(start)
			t.Logf("took %.2fs, want about %.2fs\n%s", took.Seconds(), tt.want.Seconds(), stdout.String())
			if took < tt.want-20*ms || took > tt.want+250*ms {
				t.Errorf("took %v, want about %v", took, tt.want)
			}
			if !strings.Contains(stdout.String(), "answer: Go 1.25。") {
				t.Errorf("no answer:\n%s", stdout.String())
			}
		})
	}
}
