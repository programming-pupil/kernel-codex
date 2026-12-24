package kcodex_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

func asyncCall(id string, titles ...string) modeltest.Reply {
	var qs []string
	for _, title := range titles {
		qs = append(qs, `{"title":"`+title+`","options":["留着","删"]}`)
	}
	return modeltest.Calls(modeltest.Call(id, "request_user_input_async", `{"questions":[`+strings.Join(qs, ",")+`]}`))
}

// lastWords is what the model read last, if it is a message of the user's.
func lastWords(h *kcodextest.Harness) string {
	ps := h.Prompts()
	input := ps[len(ps)-1].Input
	if it := input[len(input)-1]; it.Type == "message" && it.Role == "user" {
		return it.Content[0].Text
	}
	return ""
}

// TestAskAsync, at both layers: the program hears the question, the turn
// goes on; the answer is steered in, or, the turn over, starts one.
func TestAskAsync(t *testing.T) {
	for _, l := range kcodextest.Layers {
		g := modeltest.NewGate()
		h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{ModelName: "gpt-6-luna", AskAsync: true}},
			asyncCall("c1", "1 号删吗？", "3 号删吗？"), modeltest.Answer("写着导出……").Hold(0, g),
			modeltest.Answer("1 号留着，3 号等你定。"), modeltest.Answer("3 号删了。"))
		turn := h.Start(t.Context(), "把过期的笔记删掉，再加一个导出")
		qs := h.WaitFor("the questions", func(ev kcodex.Event) bool { _, ok := ev.(kcodex.QuestionsPosted); return ok }).(kcodex.QuestionsPosted).Questions
		if want := []kcodex.PostedQuestion{
			{ID: `["request_user_input_async","c1",0]`, Title: "1 号删吗？", Options: []string{"留着", "删"}},
			{ID: `["request_user_input_async","c1",1]`, Title: "3 号删吗？", Options: []string{"留着", "删"}},
		}; !reflect.DeepEqual(qs, want) {
			t.Fatalf("%s: asked %+v\nwant %+v", l, qs, want)
		}
		g.Wait(t)
		first := kcodex.ReplyMessage(qs[0].Reply("留着"))
		if err := h.Session.Steer(t.Context(), first); err != nil {
			t.Fatal(err)
		}
		g.Open()
		if res, err := turn.Wait(); err != nil || res.LastMessage != "1 号留着，3 号等你定。" || lastWords(h) != first {
			t.Fatalf("%s: %+v, %v; the model read last %q", l, res, err, lastWords(h))
		}
		second := kcodex.ReplyMessage(qs[1].Reply("删"))
		if err := h.Session.Steer(t.Context(), second); !errors.Is(err, kcodex.ErrNoTurn) {
			t.Fatalf("%s: the turn is over: Steer: %v, want ErrNoTurn", l, err)
		}
		if res, err := h.Run(second); err != nil || res.LastMessage != "3 号删了。" || lastWords(h) != second {
			t.Fatalf("%s: %+v, %v; the model read last %q", l, res, err, lastWords(h))
		}
	}
}

// TestSteerAfterTheEnd: the turn has ended, and Run has not said so yet.
// The words were not taken, and the error is the one that says so.
func TestSteerAfterTheEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := kcodextest.New(t, kcodextest.Engine, modeltest.Answer("没删，等你定。"), modeltest.Answer("删了。"))
		var steered error
		if _, err := h.Session.Run(t.Context(), "把过期的笔记删掉", func(ev kcodex.Event) {
			if _, ok := ev.(kcodex.ReplyReceived); ok {
				synctest.Wait() // for the turn to end
				steered = h.Session.Steer(t.Context(), "删")
			}
		}); err != nil {
			t.Fatal(err)
		}
		if !errors.Is(steered, kcodex.ErrNoTurn) {
			t.Fatalf("Steer: %v, want ErrNoTurn", steered)
		}
		if res, err := h.Run("删"); err != nil || res.LastMessage != "删了。" {
			t.Errorf("%+v, %v", res, err)
		}
	})
}

// TestAskAsyncTool: who gets which question tool: the model's entry says
// whether it may go on without the answer, the program what it can do.
func TestAskAsyncTool(t *testing.T) {
	ask := func(context.Context, kcodex.AskRequest) (kcodex.Answers, error) { return nil, nil }
	for _, tt := range []struct {
		model string
		cfg   kcodex.Config
		want  []string
	}{
		{"gpt-6-luna", kcodex.Config{}, []string{"update_plan"}},
		{"gpt-6-luna", kcodex.Config{Ask: ask}, []string{"update_plan", "request_user_input"}},
		{"gpt-6-luna", kcodex.Config{AskAsync: true}, []string{"update_plan", "request_user_input_async"}},
		{"gpt-6-luna", kcodex.Config{Ask: ask, AskAsync: true}, []string{"update_plan", "request_user_input_async"}},
		{"gpt-5.6-sol", kcodex.Config{AskAsync: true}, []string{"update_plan"}},
		{"gpt-5.6-sol", kcodex.Config{Ask: ask, AskAsync: true}, []string{"update_plan", "request_user_input"}},
	} {
		tt.cfg.Model, tt.cfg.ModelName, tt.cfg.Tools = modeltest.New(t), tt.model, []kcodex.Tool{kcodex.UpdatePlan()}
		a, err := kcodex.New(tt.cfg)
		if err != nil {
			t.Fatal(err)
		}
		specs, err := a.ToolsFor(tt.model)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range specs {
			got = append(got, s.Name)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s, Ask %v, AskAsync %v: %v, want %v", tt.model, tt.cfg.Ask != nil, tt.cfg.AskAsync, got, tt.want)
		}
	}
}

// TestOpenQuestions: the process is gone, and another reads the session
// back: the question not answered is there, id and all. Once answered it
// is not; rolled back to before the answer, it is again.
func TestOpenQuestions(t *testing.T) {
	dir := t.TempDir()
	cfg := kcodex.Config{ModelName: "gpt-6-luna", AskAsync: true, SessionsDir: dir}
	h := kcodextest.NewWith(t, kcodextest.Options{Config: cfg}, asyncCall("c1", "1 号删吗？", "3 号删吗？"), modeltest.Answer("没删，等你定。"))
	if _, err := h.Run("把过期的笔记删掉"); err != nil {
		t.Fatal(err)
	}
	path := h.Session.RolloutPath()
	if err := h.Session.Close(); err != nil {
		t.Fatal(err)
	}
	saved, err := rollout.Open(path, rollout.LockDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	open := kcodex.OpenQuestions(saved)
	if len(open) != 2 || open[1].Title != "3 号删吗？" || !slices.Equal(open[1].Options, []string{"留着", "删"}) {
		t.Fatalf("open: %+v, want both", open)
	}
	h = kcodextest.NewWith(t, kcodextest.Options{Config: cfg, Resume: saved}, modeltest.Answer("3 号删了。"))
	if _, err := h.Run(kcodex.ReplyMessage(open[1].Reply("删"))); err != nil {
		t.Fatal(err)
	}
	if err := h.Session.Close(); err != nil {
		t.Fatal(err)
	}
	if saved, err = rollout.Load(path); err != nil {
		t.Fatal(err)
	}
	if left := kcodex.OpenQuestions(saved); len(left) != 1 || left[0].ID != open[0].ID {
		t.Errorf("after one answer: %+v, want %+v", left, open[:1])
	}

	cfg.Model = modeltest.New(t)
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s, err := a.Rollback(t.Context(), saved.Meta.ID, kcodex.RollbackParams{Turns: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if saved, err = rollout.LoadHistory(s.RolloutPath(), dir); err != nil {
		t.Fatal(err)
	}
	if back := kcodex.OpenQuestions(saved); !reflect.DeepEqual(back, open) {
		t.Errorf("rolled back to before the answer: %+v, want %+v", back, open)
	}
}
