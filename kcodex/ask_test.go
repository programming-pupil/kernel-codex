package kcodex_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

func askCall(id string) modeltest.Reply {
	return modeltest.Calls(modeltest.Call(id, "request_user_input",
		`{"questions":[{"id":"which","header":"范围","question":"删哪几条？","options":[{"label":"只删 1","description":"季度总结还留着"}]}]}`))
}

// lastOutput is what the model read as the result of its last call.
func lastOutput(h *kcodextest.Harness) string {
	ps := h.Prompts()
	input := ps[len(ps)-1].Input
	for i := len(input) - 1; i >= 0; i-- {
		if input[i].IsToolOutput() {
			return input[i].Output
		}
	}
	return ""
}

// TestAsk, at both layers: the program gets the question, with where it
// comes from, and the model the program's answer.
func TestAsk(t *testing.T) {
	for _, l := range kcodextest.Layers {
		var got kcodex.AskRequest
		h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{
			Ask: func(_ context.Context, r kcodex.AskRequest) (kcodex.Answers, error) {
				got = r
				return kcodex.Answers{"which": {"只删 1"}}, nil
			}}},
			askCall("c1"), modeltest.Answer("删了 1。"))
		if _, err := h.Run("把过期的笔记删掉"); err != nil {
			t.Fatal(err)
		}
		want := kcodex.AskRequest{SessionID: h.Session.ID(), TurnID: "1", CallID: "c1", Questions: []kcodex.Question{
			{ID: "which", Header: "范围", Question: "删哪几条？", Options: []kcodex.QuestionOption{{Label: "只删 1", Description: "季度总结还留着"}}}}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: asked %+v\nwant %+v", l, got, want)
		}
		if out := lastOutput(h); out != `{"answers":{"which":{"answers":["只删 1"]}}}` {
			t.Errorf("%s: the model reads %q", l, out)
		}
	}
}

// TestAskTool: the model gets the tool only if the program can ask.
func TestAskTool(t *testing.T) {
	names := func(cfg kcodex.Config) []string {
		cfg.Model, cfg.ModelName = modeltest.New(t), "fake"
		a, err := kcodex.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		specs, err := a.ToolsFor("fake")
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, s := range specs {
			names = append(names, s.Name)
		}
		return names
	}
	cfg := kcodex.Config{Tools: []kcodex.Tool{kcodex.UpdatePlan()}}
	if got := names(cfg); !reflect.DeepEqual(got, []string{"update_plan"}) {
		t.Errorf("without Ask: %v", got)
	}
	cfg.Ask = func(context.Context, kcodex.AskRequest) (kcodex.Answers, error) { return nil, nil }
	if got := names(cfg); !reflect.DeepEqual(got, []string{"update_plan", "request_user_input"}) {
		t.Errorf("with Ask: %v", got)
	}
}

// TestAskFails: the program cannot ask after all, or answers a question
// nobody asked. The turn does not hang on it: the model reads there is no
// answer, and whoever watches, why.
func TestAskFails(t *testing.T) {
	for _, c := range []struct {
		name string
		a    kcodex.Answers
		err  error
		want string
	}{
		{"an error", nil, errors.New("the window is closed"), "Config.Ask: the window is closed: the model is told the user did not answer"},
		{"another question", kcodex.Answers{"what": {"x"}}, nil, `Config.Ask: ask: an answer to a question that was not asked: "what": the model is told the user did not answer`},
	} {
		h := kcodextest.NewWith(t, kcodextest.Options{Config: kcodex.Config{
			Ask: func(context.Context, kcodex.AskRequest) (kcodex.Answers, error) { return c.a, c.err }}},
			askCall("c1"), modeltest.Answer("没删，等你定。"))
		var got []string
		if _, err := h.Session.Run(t.Context(), "把过期的笔记删掉", func(ev kcodex.Event) {
			switch ev := ev.(type) {
			case kcodex.Warning:
				got = append(got, ev.Message)
			case kcodex.ToolDone:
				got = append(got, "done")
			}
		}); err != nil {
			t.Fatal(err)
		}
		if out := lastOutput(h); !strings.HasPrefix(out, "The question was closed without an answer.") {
			t.Errorf("%s: the model reads %q", c.name, out)
		}
		if !reflect.DeepEqual(got, []string{c.want, "done"}) {
			t.Errorf("%s: events %q, want the warning, then the call done", c.name, got)
		}
	}
}

// TestAskTimeout: the user does not come back. ctx has the deadline, for a
// program that counts down; when it is over, the turn goes on, whatever
// Ask does.
func TestAskTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stuck := make(chan struct{})
		defer close(stuck)
		began := time.Now()
		h := kcodextest.NewWith(t, kcodextest.Options{Timeout: time.Hour, Config: kcodex.Config{AskTimeout: 2 * time.Minute,
			Ask: func(ctx context.Context, _ kcodex.AskRequest) (kcodex.Answers, error) {
				if d, ok := ctx.Deadline(); !ok || d.Sub(began) != 2*time.Minute {
					t.Errorf("the deadline: %v, %v; want 2m from now", d.Sub(began), ok)
				}
				<-stuck // does not heed ctx
				return kcodex.Answers{"which": {"只删 1"}}, nil
			}}},
			askCall("c1"), modeltest.Answer("没删，等你定。"))
		if _, err := h.Run("把过期的笔记删掉"); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took != 2*time.Minute {
			t.Errorf("Run returned after %v, want 2m", took)
		}
		if out := lastOutput(h); !strings.HasPrefix(out, "The user did not answer within 2m0s;") {
			t.Errorf("the model reads %q", out)
		}
	})
}

// TestAskTimeoutHeardLate: the program takes a second for each of the turn's
// events, so it hears of the question, or of a call to a tool of its own,
// when some of the two minutes is gone. Its ctx has the turn's deadline,
// not two minutes of its own, and ends by it: "canceled" would say that the
// question was closed some other way, and kcodex exec would not tell the user
// that their time was up.
func TestAskTimeoutHeardLate(t *testing.T) {
	for _, c := range []struct {
		name string
		opts func(heard func(context.Context)) kcodextest.Options
		call modeltest.Reply
	}{
		{"a question", func(heard func(context.Context)) kcodextest.Options {
			return kcodextest.Options{Config: kcodex.Config{AskTimeout: 2 * time.Minute,
				Ask: func(ctx context.Context, _ kcodex.AskRequest) (kcodex.Answers, error) {
					heard(ctx)
					return nil, ctx.Err()
				}}}
		}, askCall("c1")},
		{"a tool of the host's", func(heard func(context.Context)) kcodextest.Options {
			return atTill(func(ctx context.Context, _ kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
				heard(ctx)
				return kcodex.ToolResult{}, ctx.Err()
			}, func(o *kcodextest.Options) { o.Config.DynamicToolTimeout = 2 * time.Minute })
		}, tillCall("c1", "refund")},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ended := make(chan error, 1)
				o := c.opts(func(ctx context.Context) {
					<-ctx.Done()
					ended <- ctx.Err()
				})
				o.Timeout = time.Hour
				h := kcodextest.NewWith(t, o, c.call, modeltest.Answer("没等到。"))
				if _, err := h.Session.Run(t.Context(), "把过期的笔记删掉", func(kcodex.Event) { time.Sleep(time.Second) }); err != nil {
					t.Fatal(err)
				}
				if err := <-ended; !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("ctx ended with %v, want its deadline", err)
				}
			})
		})
	}
}

// TestAskClosed: what else closes a question ends the ctx of Ask: Run's
// ctx, or a message of the user's (Steer). What Ask says after that is
// not taken for an answer to anything.
func TestAskClosed(t *testing.T) {
	for _, how := range []string{"interrupt", "steer"} {
		asked, ended := make(chan struct{}), make(chan struct{})
		cfg := kcodex.Config{Ask: func(ctx context.Context, _ kcodex.AskRequest) (kcodex.Answers, error) {
			close(asked)
			<-ctx.Done()
			close(ended)
			return kcodex.Answers{"which": {"只删 1"}}, nil
		}}
		script := []modeltest.Reply{askCall("c1")}
		if how == "steer" {
			// The turn is not over before the ctx of Ask is: it ends with
			// the question, not with the turn.
			g := modeltest.NewGate()
			go func() { <-ended; g.Open() }()
			script = append(script, modeltest.Answer("好，不删。").Hold(0, g))
		}
		h := kcodextest.NewWith(t, kcodextest.Options{Config: cfg}, script...)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		go func() {
			<-asked
			if how == "interrupt" {
				cancel()
			} else if err := h.Session.Steer(t.Context(), "先别删"); err != nil {
				t.Error(err)
			}
		}()
		_, err := h.Session.Run(ctx, "把过期的笔记删掉", nil)
		if how == "interrupt" != errors.Is(err, kcodex.ErrInterrupted) || how == "steer" && err != nil {
			t.Errorf("%s: Run: %v", how, err)
		}
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Errorf("%s: the ctx of Ask did not end", how)
		}
		if out := lastOutput(h); how == "steer" && !strings.HasPrefix(out, "The user did not answer the question, but sent a message instead") {
			t.Errorf("the model reads %q", out)
		}
	}
}

// asksItself is a tool of the program's own that asks the user, though the
// program set no Config.Ask.
type asksItself struct{ kcodex.Tool }

func (asksItself) Handle(ctx context.Context, call tools.Call) (string, error) {
	a, err := call.Turn.Ask(ctx, call.ID, []ask.Question{{ID: "sure", Question: "确定？", Options: []ask.Option{{Label: "是"}}}})
	if err != nil {
		return "", err
	}
	if !a.Answered() {
		return "nobody answered", nil
	}
	return "answered", nil
}

// TestAskNobody: a question with no Config.Ask to put it to does not hold
// the turn up.
func TestAskNobody(t *testing.T) {
	deploy := kcodex.NewTool(codexapi.Tool{Type: "function", Name: "deploy"}, func(context.Context, struct{}) (string, error) { return "", nil })
	h := kcodextest.NewWith(t, kcodextest.Options{Config: kcodex.Config{Tools: []kcodex.Tool{asksItself{deploy}}}},
		modeltest.Calls(modeltest.Call("c1", "deploy", "{}")), modeltest.Answer("没发。"))
	if _, err := h.Run("发版"); err != nil {
		t.Fatal(err)
	}
	if out := lastOutput(h); out != "nobody answered" {
		t.Errorf("the tool returns %q", out)
	}
}
