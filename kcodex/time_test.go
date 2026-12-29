package kcodex_test

import (
	"context"
	"errors"
	"maps"
	"net"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 68: what the model gets to know of the time, and how it waits.

// plant is a clock of the program's own: it stands at a time of its own.
type plant struct{ at time.Time }

func (p plant) Now() (time.Time, error)                    { return p.at, nil }
func (p plant) Sleep(context.Context, time.Duration) error { return nil }

func clockCall(id, name, arguments string) codexapi.Item {
	it := modeltest.Call(id, name, arguments)
	it.Namespace = "clock"
	return it
}

func outputs(ps []model.Prompt) []string {
	var out []string
	for _, it := range ps[len(ps)-1].Input {
		if it.Type == "function_call_output" {
			out = append(out, it.Output)
		}
	}
	return out
}

// TestCurrTimeInTurn: the model reads the time of Config.Clock; a model
// whose catalog entry does not list clock is not given the tool, and one
// that calls it all the same, for it has seen it called, is answered.
func TestCurrTimeInTurn(t *testing.T) {
	for _, tt := range []struct {
		model string
		given bool
	}{{"gpt-6-luna", true}, {"gpt-5.5", false}} {
		h := kcodextest.NewWith(t, kcodextest.Options{Config: kcodex.Config{
			ModelName: tt.model, Tools: []kcodex.Tool{kcodex.CurrTime()},
			Clock: plant{time.Date(2031, 5, 6, 7, 8, 9, 0, time.UTC)},
		}}, modeltest.Calls(clockCall("c1", "curr_time", "{}")), modeltest.Answer("七点零八。"))
		if _, err := h.Run("几点了？"); err != nil {
			t.Fatal(err)
		}
		if given := len(h.Prompts()[0].Tools) == 1; given != tt.given {
			t.Errorf("%s: the tools are %+v", tt.model, h.Prompts()[0].Tools)
		}
		if got, want := outputs(h.Prompts()), []string{"It is 2031-05-06 07:08:09 UTC."}; !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", tt.model, got, want)
		}
	}
}

// napping starts a turn on a fake clock: it sleeps an hour, then the model
// answers. Its timeout is past any sleep. It is for a synctest bubble.
func napping(t *testing.T, cfg kcodex.Config, first modeltest.Reply) (*kcodextest.Harness, *kcodextest.Turn) {
	t.Helper()
	cfg.ModelName, cfg.Tools = "gpt-6-luna", []kcodex.Tool{kcodex.Sleep()}
	off := maps.Clone(toolsAtHead)
	maps.Copy(off, cfg.Features)
	cfg.Features = off
	h := kcodextest.NewWith(t, kcodextest.Options{Config: cfg, Timeout: 24 * time.Hour}, first, modeltest.Answer("好。"))
	return h, h.Start(t.Context(), "部署好了告诉我")
}

var sleepAnHour = clockCall("c1", "sleep", `{"duration_ms":3600000}`)

// heard is what the model reads after the first message of the turn, in the
// last request: each result, each word of the user's.
func heard(ps []model.Prompt) []string {
	var out []string
	for _, it := range ps[len(ps)-1].Input[1:] {
		switch {
		case it.Type == "function_call_output":
			out = append(out, it.Output)
		case it.Type == "message" && it.Role == "user":
			out = append(out, "user: "+it.Content[0].Text)
		}
	}
	return out
}

const word = "不用等了，明天再说"

// TestSteerWakes: a word from the user ends the sleep, and the next request
// has both, the result first. It does not matter that it came before the
// sleep began, while the reply that asks for it was on its way: with
// instant_interrupt off, nothing drops that reply.
func TestSteerWakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, turn := napping(t, kcodex.Config{TimeReminder: time.Minute}, modeltest.Calls(sleepAnHour))
		time.Sleep(7 * time.Minute)
		if err := h.Session.Steer(t.Context(), word); err != nil {
			t.Fatal(err)
		}
		if _, err := turn.Wait(); err != nil {
			t.Fatal(err)
		}
		want := []string{"Wall time: 420.0000 seconds\nSleep interrupted by new input.", "user: " + word}
		if got := heard(h.Prompts()); !slices.Equal(got, want) {
			t.Errorf("in its sleep: the model read %q, want %q", got, want)
		}
		// The time comes last: after the word, not between it and the sleep.
		ps := h.Prompts()
		if in := ps[len(ps)-1].Input; !strings.Contains(words(in[len(in)-1]), "It is 2000-01-01 00:07:00 UTC.") {
			t.Errorf("the request ends with %+v, not with the time", in[len(in)-1])
		}
	})
	synctest.Test(t, func(t *testing.T) {
		g := modeltest.NewGate()
		h, turn := napping(t, kcodex.Config{Features: map[string]bool{"instant_interrupt": false}}, modeltest.Calls(sleepAnHour).Hold(0, g))
		g.Wait(t)
		if err := h.Session.Steer(t.Context(), word); err != nil {
			t.Fatal(err)
		}
		g.Open()
		if _, err := turn.Wait(); err != nil {
			t.Fatal(err)
		}
		want := []string{"Wall time: 0.0000 seconds\nSleep interrupted by new input.", "user: " + word}
		if got := heard(h.Prompts()); !slices.Equal(got, want) {
			t.Errorf("before it: the model read %q, want %q", got, want)
		}
	})
}

// TestSteerWakesTheReplyToo: the call that sleeps has come, the rest of the
// reply has not: a word from the user ends both waits. One signal would be
// for whoever is first at it, so there are two; hence the many rounds.
func TestSteerWakesTheReplyToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for range 30 {
			g := modeltest.NewGate()
			r := modeltest.Items(sleepAnHour, modeltest.Message("commentary", "我先睡一小时。"))
			h, turn := napping(t, kcodex.Config{}, r.Hold(len(r.Events)-1, g))
			g.Wait(t)
			synctest.Wait()
			if err := h.Session.Steer(t.Context(), word); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			if _, err := turn.Wait(); err != nil {
				t.Fatal(err)
			}
			if d := time.Since(start); d != 0 {
				t.Fatalf("the turn went on %s after the word came", d)
			}
			want := []string{"Wall time: 0.0000 seconds\nSleep interrupted by new input.", "user: " + word}
			if got := heard(h.Prompts()); !slices.Equal(got, want) {
				t.Fatalf("the model read %q, want %q", got, want)
			}
			g.Open()
			_ = h.Session.Close()
		}
	})
}

// TestWordAsTheTimeIsUp: the word and the end of the sleep come at the same
// moment, in any order: the sleep was over, and the model reads the word
// once, in this request or the next; or the turn is over, and Steer says so.
func TestWordAsTheTimeIsUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for range 50 {
			m := modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
				if n == 1 {
					return modeltest.Calls(sleepAnHour)
				}
				return modeltest.Answer("好。")
			})
			a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Tools: []kcodex.Tool{kcodex.Sleep()}, Features: toolsAtHead})
			if err != nil {
				t.Fatal(err)
			}
			s := a.Start(t.Context())
			steered := make(chan error, 1)
			time.AfterFunc(time.Hour, func() { steered <- s.Steer(t.Context(), word) })
			if _, err := s.Run(t.Context(), "部署好了告诉我", nil); err != nil {
				t.Fatal(err)
			}
			want := []string{"Wall time: 3600.0000 seconds\nSleep completed."}
			if err := <-steered; err == nil {
				want = append(want, "user: "+word)
			} else if !errors.Is(err, kcodex.ErrNoTurn) {
				t.Fatal(err)
			}
			if got := heard(m.Prompts()); !slices.Equal(got, want) {
				t.Fatalf("the model read %q, want %q", got, want)
			}
			_ = s.Close()
		}
	})
}

// TestAnswerWakes: the pair to request_user_input_async. The model asks,
// has nothing else to do, and sleeps; the answer ends the sleep.
func TestAnswerWakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, turn := napping(t, kcodex.Config{AskAsync: true}, modeltest.Calls(
			modeltest.Call("c0", "request_user_input_async", `{"questions":[{"title":"3 号删吗？","options":["留着","删"]}]}`), sleepAnHour))
		q := h.WaitFor("the question", func(ev kcodex.Event) bool { _, ok := ev.(kcodex.QuestionsPosted); return ok }).(kcodex.QuestionsPosted).Questions[0]
		time.Sleep(3 * time.Minute)
		if err := h.Session.Steer(t.Context(), kcodex.ReplyMessage(q.Reply("删"))); err != nil {
			t.Fatal(err)
		}
		if _, err := turn.Wait(); err != nil {
			t.Fatal(err)
		}
		got := heard(h.Prompts())
		if len(got) != 3 || got[1] != "Wall time: 180.0000 seconds\nSleep interrupted by new input." || !strings.Contains(got[2], "删") {
			t.Errorf("the model read %q", got)
		}
	})
}

// TestStopWhileAsleep: the user stops the turn two minutes into the sleep:
// it stops then, and the history says how long it slept.
func TestStopWhileAsleep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(sleepAnHour), modeltest.Answer("好。"))
		a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Tools: []kcodex.Tool{kcodex.Sleep()}, Features: toolsAtHead})
		if err != nil {
			t.Fatal(err)
		}
		s := a.Start(t.Context())
		defer s.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		start := time.Now()
		if _, err := s.Run(ctx, "部署好了告诉我", nil); err == nil || time.Since(start) != 2*time.Minute {
			t.Fatalf("Run: %v after %s", err, time.Since(start))
		}
		if _, err := s.Run(t.Context(), "算了，说说进展", nil); err != nil {
			t.Fatal(err)
		}
		if got := heard(m.Prompts()); len(got) == 0 || got[0] != "aborted by user after 120.0s" {
			t.Errorf("the model read %q", got)
		}
	})
}

func words(it codexapi.Item) string {
	if len(it.Content) == 0 {
		return ""
	}
	return it.Content[0].Text
}

// times are the times of day the model has been told by request n, 1 the
// first.
func times(p model.Prompt) []string {
	var out []string
	for _, it := range p.Input {
		if s, ok := strings.CutPrefix(words(it), "<current_time_reminder>It is 2000-01-01 "); ok && it.Role == "developer" {
			out = append(out, strings.TrimSuffix(s, " UTC.</current_time_reminder>"))
		}
	}
	return out
}

// TestTimeReminder: the time is told before the first request, and before
// one that comes a minute or more after it was told, last in it. What was
// told stays, so that each request begins with the one before; a request
// that goes again at once is the same.
func TestTimeReminder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		nap := func(id, ms string) modeltest.Reply {
			return modeltest.Calls(clockCall(id, "sleep", `{"duration_ms":`+ms+`}`))
		}
		m := modeltest.New(t, nap("c1", "30000"), modeltest.Fail(&codexapi.APIError{StatusCode: 500}), nap("c2", "300000"),
			modeltest.Answer("好了。"), modeltest.Answer("22 点。"))
		a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Tools: []kcodex.Tool{kcodex.Sleep()}, TimeReminder: kcodex.DefaultTimeReminder})
		if err != nil {
			t.Fatal(err)
		}
		s := a.Start(t.Context())
		defer s.Close()
		if _, err := s.Run(t.Context(), "等部署", nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(8 * time.Hour)
		if _, err := s.Run(t.Context(), "现在呢", nil); err != nil {
			t.Fatal(err)
		}
		ps := m.Prompts()
		for i, want := range [][]string{
			{"00:00:00"}, {"00:00:00"}, {"00:00:00"}, {"00:00:00", "00:05:30"}, {"00:00:00", "00:05:30", "08:05:30"},
		} {
			got := times(ps[i])
			for j := range got { // the wait before a retry has some chance in it
				got[j] = got[j][:len("00:05:3")] + "0"
			}
			if !slices.Equal(got, want) {
				t.Errorf("request %d: told %q, want %q", i+1, got, want)
			}
			if i > 0 && !reflect.DeepEqual(ps[i].Input[:len(ps[i-1].Input)], ps[i-1].Input) {
				t.Errorf("request %d does not begin with request %d", i+1, i)
			}
			if last := ps[i].Input[len(ps[i].Input)-1]; i != 1 && i != 2 && last.Role != "developer" {
				t.Errorf("request %d ends with %+v, not with the time", i+1, last)
			}
		}
	})
}

// TestTimeReminderAfterwards: what the model was told is in its history, and
// goes where that goes: a session resumed at once is not told again; one
// taken back to before it was told is; and a request that waited for the
// network says what time it is when it goes.
func TestTimeReminderAfterwards(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		down := modeltest.Fail(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED})
		m := modeltest.New(t, modeltest.Answer("在。"), modeltest.Answer("在。"), modeltest.Answer("在。"), // 5+10+20+40 s of waiting:
			down, down, down, down, modeltest.Answer("网好了。"))
		a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", TimeReminder: time.Minute, Store: threadstore.NewMemory(nil)})
		if err != nil {
			t.Fatal(err)
		}
		ctx := t.Context()
		run := func(s *kcodex.Session, words string, want ...string) {
			t.Helper()
			if _, err := s.Run(ctx, words, nil); err != nil {
				t.Fatal(err)
			}
			ps := m.Prompts()
			if got := times(ps[len(ps)-1]); !slices.Equal(got, want) {
				t.Errorf("%s: told %q, want %q", words, got, want)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
		}
		s := a.Start(ctx)
		id := s.ID()
		run(s, "在吗", "00:00:00")
		time.Sleep(10 * time.Second)
		if s, err = a.ResumeID(ctx, id); err != nil {
			t.Fatal(err)
		}
		run(s, "还在吗", "00:00:00")
		if s, err = a.Rollback(ctx, id, kcodex.RollbackParams{Turns: 2}); err != nil {
			t.Fatal(err)
		}
		run(s, "从头来", "00:00:10")
		if s, err = a.ResumeID(ctx, id); err != nil {
			t.Fatal(err)
		}
		run(s, "网断了", "00:00:10", "00:01:25")
	})
}
