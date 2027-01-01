package kcodex_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 104: the summary written while the turn goes on, by a session of a program.

// totals is a server whose turns come to so many tokens, one reply after another: a call as long
// as the text it is asked with says so, and an answer else. What asks for a summary is answered
// once gate, if there is one, is open.
type totals struct {
	mu   sync.Mutex
	at   []int // each reply: how many tokens; less than 0: it calls the tool
	n    int
	gate chan struct{}
}

func (s *totals) answer(_ int, p model.Prompt) modeltest.Reply {
	last := p.Input[len(p.Input)-1]
	short := modeltest.Answer(summary)
	if modeltest.Triggered(p.Input) {
		short = modeltest.Items(modeltest.Sealed("gpt-6-luna", 400))
	} else if last.Type != "message" || !strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>") {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.n == len(s.at) {
			return modeltest.Fail(errors.New("no reply left"))
		}
		total := s.at[s.n]
		s.n++
		r := modeltest.Answer(wordy)
		if total < 0 {
			total, r = -total, modeltest.Calls(modeltest.Call(fmt.Sprint("call_", s.n), "look", `{}`))
		}
		return r.Completing(func(c *codexapi.Completed) {
			c.Usage = &codexapi.Usage{InputTokens: total - 10, OutputTokens: 10, TotalTokens: total}
		})
	}
	if s.gate != nil {
		<-s.gate
	}
	return short
}

// aheadAgent is an Agent whose sessions make the conversation short at 2,000 tokens, and begin
// a summary at 1,778. The tool, look, returns what look does, if that is not nil.
func aheadAgent(t *testing.T, m model.Model, look func() string, change func(*kcodex.Config)) *kcodex.Agent {
	t.Helper()
	tool := kcodex.NewTool(kcodex.ToolSpec{Type: "function", Name: "look", Description: "Looks into the till.", Parameters: []byte(`{"type":"object","properties":{}}`)},
		func(context.Context, struct{}) (string, error) {
			if look != nil {
				return look(), nil
			}
			return "17:02 S02 4747", nil
		})
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Tools: []kcodex.Tool{tool}, SessionsDir: filepath.Join(t.TempDir(), "sessions")}
	cfg.ModelOverrides.AutoCompactTokenLimit = 2_000
	if change != nil {
		change(&cfg)
	}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// onSide is what became of the summaries on the side in a turn.
func onSide(t *testing.T, s *kcodex.Session, prompt string) (out []string) {
	t.Helper()
	if _, err := s.Run(t.Context(), prompt, func(ev kcodex.Event) {
		switch e := ev.(type) {
		case kcodex.CompactingAhead:
			out = append(out, "begun")
		case kcodex.Compacted:
			if e.Ahead == nil {
				out = append(out, "compacted")
			} else {
				out = append(out, fmt.Sprintf("put in, %d after it", e.Ahead.Kept))
			}
		case kcodex.AheadDropped:
			out = append(out, "dropped")
		}
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// endsWith says whether text is the last that is said in items.
func endsWith(items []codexapi.Item, text string) bool {
	last := items[len(items)-1]
	return last.Type == "message" && last.Content[0].Text == text
}

// asWords is the input of a request, a word each.
func asWords(in []codexapi.Item) (out []string) {
	for _, it := range in {
		switch {
		case it.Type == "additional_tools":
		case it.Type != "message":
			out = append(out, it.Type)
		case it.Content[0].Text == wordy:
			out = append(out, "wordy")
		default:
			text, _, _ := strings.Cut(it.Content[0].Text, "\n")
			out = append(out, strings.TrimRight(text, "了"))
		}
	}
	return out
}

// TestAheadSaved: a session made short with what was written on the side is resumed, forked and
// taken back as any other is: what came after it is in the file once, and in its place. Taken
// back to before that, the conversation is what it was.
func TestAheadSaved(t *testing.T) {
	for by, what := range map[kcodex.CompactBy]string{kcodex.ByModel: "<conversation_summary>", kcodex.ByServer: "compaction"} {
		t.Run(string(by), func(t *testing.T) {
			srv := &totals{at: []int{-1_000, 1_900, 700, 720, 730, 740, 1_950}}
			m := modeltest.NewFunc(t, srv.answer)
			a := aheadAgent(t, m, nil, func(c *kcodex.Config) { c.CompactBy = by })
			s := a.Start(t.Context())
			id := s.ID()
			if got := onSide(t, s, "一"); !slices.Equal(got, []string{"begun"}) {
				t.Errorf("as the first turn ends: %q", got)
			}
			// So much that the line is passed: it is waited for.
			if got := onSide(t, s, "二"+strings.Repeat("了", 900)); !slices.Equal(got, []string{"put in, 1 after it"}) {
				t.Errorf("the second turn: %q", got)
			}
			short := []string{"一", what, "wordy", "二"}
			check := func(turn string, want ...string) {
				t.Helper()
				ps := m.Prompts()
				if got := asWords(ps[len(ps)-1].Input); !slices.Equal(got, want) {
					t.Errorf("%s: asked with\n%q, want\n%q", turn, got, want)
				}
			}
			check("the second turn", short...)
			run(t, s, "三")
			want := append(short, "wordy", "三")
			check("the third turn", want...)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			for _, c := range []struct {
				name string
				open func() (*kcodex.Session, error)
				want []string
			}{
				{"resumed", func() (*kcodex.Session, error) { return a.ResumeID(t.Context(), id) }, append(slices.Clip(want), "wordy", "五")},
				{"forked", func() (*kcodex.Session, error) {
					return a.Fork(t.Context(), id, kcodex.ForkParams{Before: "3", Copy: true})
				}, append(slices.Clip(short), "wordy", "五")},
				{"taken back to before it", func() (*kcodex.Session, error) {
					return a.Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 3})
				}, []string{"一", "function_call", "function_call_output", "wordy", "五"}},
			} {
				s, err := c.open()
				if err != nil {
					t.Fatalf("%s: %v", c.name, err)
				}
				run(t, s, "五")
				p := m.Prompts() // the last may be for the summary that is due by then
				for len(p) > 0 && !endsWith(p[len(p)-1].Input, "五") {
					p = p[:len(p)-1]
				}
				if len(p) == 0 {
					t.Fatalf("%s: it was not asked", c.name)
				}
				if got := asWords(p[len(p)-1].Input); !slices.Equal(got, c.want) {
					t.Errorf("%s: asked with\n%q, want\n%q", c.name, got, c.want)
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// TestAheadWhether: what a program or a user says of it, and when one is begun then.
func TestAheadWhether(t *testing.T) {
	for _, tc := range []struct {
		name    string
		at      []int
		change  func(*kcodex.Config)
		on      []string
		another string // why New refuses it
	}{
		{"as it comes, within a turn", []int{-1_000, -1_800, 900}, nil, []string{"begun"}, ""},
		{"and as one ends", []int{-1_000, 1_800}, nil, []string{"begun"}, ""},
		{"further on", []int{-1_000, 1_770}, nil, nil, ""},
		{"from half of the window on", []int{-700, -1_300, 900}, func(c *kcodex.Config) {
			c.ModelOverrides.ContextWindow, c.AutoCompact.Ahead = 2_400, 50
		}, []string{"begun"}, ""},
		{"off", []int{-1_000, -1_800, 1_900}, func(c *kcodex.Config) { c.Features = map[string]bool{"async_compaction": false} }, nil, ""},
		{"nothing is made short by itself", []int{-1_000, -1_800, 1_900}, func(c *kcodex.Config) { c.Features = map[string]bool{"auto_compaction": false} }, nil, ""},
		{"one turn, and it is over", []int{-1_000, 1_800}, func(c *kcodex.Config) { c.OneTurn = true }, nil, ""},
		{"one turn, and it goes on", []int{-1_000, -1_800, 900}, func(c *kcodex.Config) { c.OneTurn = true }, []string{"begun"}, ""},
		{"at the line, or after it", nil, func(c *kcodex.Config) { c.AutoCompact.Ahead = 90 }, nil, "want 1 to 89"},
	} {
		srv := &totals{at: tc.at, gate: make(chan struct{})}
		m := modeltest.NewFunc(t, srv.answer)
		if tc.another != "" {
			cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna"}
			tc.change(&cfg)
			if _, err := kcodex.New(cfg); err == nil || !strings.Contains(err.Error(), "Config.AutoCompact") || !strings.Contains(err.Error(), tc.another) {
				t.Errorf("%s: %v", tc.name, err)
			}
			continue
		}
		s := aheadAgent(t, m, nil, tc.change).Start(t.Context())
		if got := onSide(t, s, "一"); !slices.Equal(got, tc.on) {
			t.Errorf("%s: %q", tc.name, got)
		}
		close(srv.gate)
		if err := s.Close(); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

// TestAheadWebSocket: the summary is asked for over HTTP, while the turn's own requests go on
// over the WebSocket, each from its last. If it went over the same, the turn's next would have to
// send all of it again.
func TestAheadWebSocket(t *testing.T) {
	asked, script := make(chan struct{}), &totals{at: []int{-1_000, -1_800, -1_850, 900}, gate: make(chan struct{})}
	var once sync.Once
	srv := apitest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		if last := p.Input[len(p.Input)-1]; last.Type == "message" && strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>") {
			once.Do(func() { close(asked) })
		}
		return script.answer(n, p)
	})
	client := &codexapi.Client{BaseURL: srv.URL(), APIKey: "test", IdleTimeout: 30 * time.Second}
	sock := &model.WebSocket{Client: client, HTTP: model.Streaming{Client: client}}
	defer sock.Close()
	looks := 0
	a := aheadAgent(t, sock, func() string {
		if looks++; looks == 3 { // the third request is answered, and the summary is still being written
			select {
			case <-asked:
			case <-time.After(5 * time.Second):
				t.Error("no summary was asked for")
			}
			close(script.gate)
		}
		return "17:02 S02 4747"
	}, nil)
	s := a.Start(t.Context())
	run(t, s, "一")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	var on, side []string
	for _, r := range srv.Requests() {
		switch {
		case r.Handshake:
		case r.Websocket == 0:
			side = append(side, "whole")
		case r.PreviousResponseID != "":
			on = append(on, fmt.Sprintf("goes on with %d", len(r.Input)))
		default:
			on = append(on, "whole")
		}
	}
	// The fourth may have the summary in it, if that was there in time: then it is whole.
	if len(on) != 4 || !slices.Equal(on[:3], []string{"whole", "goes on with 1", "goes on with 1"}) || !slices.Equal(side, []string{"whole"}) {
		t.Errorf("the turn's requests %q, and beside them %q", on, side)
	}
}

// TestAheadWhole: what came after the summary was written is not in it. So the model gets that as
// it was, the results of four replies ago too, though the server has nothing of the conversation
// in its cache now, and to make old ones short would cost nothing (Lesson 101).
func TestAheadWhole(t *testing.T) {
	srv := &totals{at: []int{-10_000, -17_900, -18_000, -18_100, -18_200, -20_100, 9_000}, gate: make(chan struct{})}
	m := modeltest.NewFunc(t, srv.answer)
	looks := 0
	a := aheadAgent(t, m, func() string {
		if looks++; looks == 6 {
			close(srv.gate)
		}
		return strings.Repeat("17:02 S02 4747\n", 120)
	}, func(c *kcodex.Config) {
		c.ModelOverrides.AutoCompactTokenLimit, c.OutputsDir = 20_000, filepath.Join(t.TempDir(), "tool_outputs")
		c.Tools = append(c.Tools, kcodex.ExecCommand()) // to read a file with
		c.BypassApprovals = true
	})
	s := a.Start(t.Context())
	defer s.Close()
	if got := onSide(t, s, "一"); !slices.Equal(got, []string{"begun", "put in, 10 after it"}) {
		t.Fatalf("%q", got)
	}
	ps := m.Prompts()
	whole := 0
	for _, it := range ps[len(ps)-1].Input {
		if it.IsToolOutput() && strings.Count(it.Result().String(), "4747") == 120 {
			whole++
		}
	}
	if whole != 5 {
		t.Errorf("%d results are as they were, want 5: %q", whole, asWords(ps[len(ps)-1].Input))
	}
}
