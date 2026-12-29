package kcodex_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 80: what the model is told of where it works, and what of it again.

// wall is a clock that stands until a test sets it, or somebody sleeps.
type wall struct {
	mu sync.Mutex
	at time.Time
}

func (w *wall) Now() (time.Time, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.at.IsZero() {
		return time.Time{}, errors.New("the clock has stopped")
	}
	return w.at, nil
}

func (w *wall) Sleep(_ context.Context, d time.Duration) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.at = w.at.Add(d)
	return nil
}

func (w *wall) set(at time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.at = at
}

// evening is eleven at night in Tokyo, on 6 May 2031.
var evening = time.Date(2031, 5, 6, 14, 0, 0, 0, time.UTC)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// atShop is a Config whose sessions work in /Users/lin/shop, told so.
func atShop(t *testing.T, m kcodex.Model, w *wall) kcodex.Config {
	return kcodex.Config{Model: m, ModelName: "gpt-6-luna", Instructions: "你是木匠。", Cwd: "/Users/lin/shop",
		Shell: kcodex.Shell{Kind: "zsh", Path: "/bin/zsh"}, Clock: w, Features: toolsAtHead,
		Environment: &kcodex.Environment{OS: "macOS", Zone: zone(t, "Asia/Tokyo")}}
}

// toldWhere is what a request tells of the environment, message by message,
// without the marks and the spaces; and what is said right after each.
func toldWhere(p model.Prompt) (says, before []string) {
	for i, it := range p.Input {
		if it.Type != "message" || it.Role != "user" || !strings.HasPrefix(it.Content[0].Text, "<environment_context>\n") {
			continue
		}
		var lines []string
		for _, l := range strings.Split(it.Content[0].Text, "\n") {
			if l = strings.TrimSpace(l); !strings.HasSuffix(l, "environment_context>") {
				lines = append(lines, l)
			}
		}
		next := "" // nothing: the request ends with it
		if i+1 < len(p.Input) {
			next = p.Input[i+1].Content[0].Text
		}
		says, before = append(says, strings.Join(lines, " ")), append(before, next)
	}
	return says, before
}

const shopThen = "<cwd>/Users/lin/shop</cwd> <shell>zsh</shell> <os>macOS</os> <current_date>2031-05-06</current_date> <timezone>Asia/Tokyo</timezone>"

// checkWhere fails the test unless the last request of m tells want of the
// environment, in so many messages.
func checkWhere(t *testing.T, m *modeltest.Model, when string, want ...string) {
	t.Helper()
	ps := m.Prompts()
	if got, _ := toldWhere(ps[len(ps)-1]); !slices.Equal(got, want) {
		t.Errorf("%s: told\n  %s\nwant\n  %s", when, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func say(t *testing.T, s *kcodex.Session, words string) {
	t.Helper()
	if _, err := s.Run(t.Context(), words, nil); err != nil {
		t.Fatal(err)
	}
}

// TestEnvironment: the model is told before the user's first words, after the
// instructions, and not again while nothing changes. A program that does not
// ask for it sends none of it.
func TestEnvironment(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("在。"), modeltest.Answer("在。"))
	a, err := kcodex.New(atShop(t, m, &wall{at: evening}))
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	say(t, s, "在吗")
	checkWhere(t, m, "the first turn", shopThen)
	if in := m.Prompts()[0].Input; len(in) != 3 || in[0].Role != "developer" || in[2].Content[0].Text != "在吗" {
		t.Errorf("the first request is %+v", in)
	}
	say(t, s, "还在吗")
	checkWhere(t, m, "the next", shopThen)

	m = modeltest.New(t, modeltest.Answer("在。"))
	cfg := atShop(t, m, &wall{at: evening})
	cfg.Environment = nil
	if a, err = kcodex.New(cfg); err != nil {
		t.Fatal(err)
	}
	quiet := a.Start(t.Context())
	defer quiet.Close()
	say(t, quiet, "在吗")
	checkWhere(t, m, "not asked for")
}

// TestEnvironmentChanges: midnight goes by between two turns, or while the
// model sleeps in the middle of one; the directory is another; the clock
// stops. Each is told once, before what the user says next, or last in the
// next request; what was told before stays, and each request begins with the
// one before it.
func TestEnvironmentChanges(t *testing.T) {
	w := &wall{at: evening}
	m := modeltest.New(t, modeltest.Answer("好。"), modeltest.Answer("好。"),
		modeltest.Calls(clockCall("c1", "sleep", `{"duration_ms":36000000}`)), modeltest.Answer("醒了。"), // ten hours
		modeltest.Answer("好。"), modeltest.Answer("好。"), modeltest.Answer("好。"))
	cfg := atShop(t, m, w)
	cfg.Tools = []kcodex.Tool{kcodex.Sleep()}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	want := []string{shopThen}
	say(t, s, "一")
	w.set(evening.Add(59 * time.Minute))
	say(t, s, "二")
	checkWhere(t, m, "a minute to midnight", want...)

	say(t, s, "睡到早上")
	want = append(want, "<current_date>2031-05-07</current_date>")
	checkWhere(t, m, "after midnight, the turn still on", want...)
	if says, before := toldWhere(m.Prompts()[3]); before[len(says)-1] != "" {
		t.Errorf("the new day is told before %q, not last", before[len(says)-1])
	}

	w.set(evening.Add(5 * 24 * time.Hour))
	if _, err := s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Cwd: kcodex.Value("/Users/lin/blog")}); err != nil {
		t.Fatal(err)
	}
	say(t, s, "换个活")
	want = append(want, "<cwd>/Users/lin/blog</cwd> <current_date>2031-05-11</current_date>")
	checkWhere(t, m, "elsewhere, days later", want...)
	if says, before := toldWhere(m.Prompts()[4]); before[len(says)-1] != "换个活" {
		t.Errorf("it is told before %q, not before what the user says", before[len(says)-1])
	}

	w.set(time.Time{})
	say(t, s, "几号")
	want = append(want, `<current_date status="unavailable" /> <timezone status="unavailable" />`)
	checkWhere(t, m, "the clock has stopped", want...)
	say(t, s, "还停着")
	checkWhere(t, m, "it still stands", want...)

	ps := m.Prompts()
	for i := 1; i < len(ps); i++ {
		if n := len(ps[i-1].Input); !reflect.DeepEqual(ps[i].Input[:n], ps[i-1].Input) {
			t.Errorf("request %d does not begin with request %d", i+1, i)
		}
	}
}

// TestEnvironmentNotSaid: what the model is told of where it works comes
// first in the session, and is not what the user said first: not the
// session's title, nothing a search finds. Nor is it an answer: a question
// the model asked before midnight is as open after it.
func TestEnvironmentNotSaid(t *testing.T) {
	w := &wall{at: evening}
	store := threadstore.NewMemory(nil)
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "request_user_input_async", `{"questions":[{"title":"刷什么漆？","options":["清漆","白漆"]}]}`)),
		modeltest.Calls(clockCall("c2", "sleep", `{"duration_ms":36000000}`)), modeltest.Answer("还没定漆。"))
	cfg := atShop(t, m, w)
	cfg.Store, cfg.AskAsync, cfg.Tools = store, true, []kcodex.Tool{kcodex.Sleep()}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	say(t, s, "做一张桌子")
	checkWhere(t, m, "after midnight", shopThen, "<current_date>2031-05-07</current_date>")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	page, err := a.List(threadstore.ListParams{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Preview != "做一张桌子" {
		t.Errorf("the sessions are %+v", page.Items)
	}
	for term, want := range map[string]int{"桌子": 1, "lin": 0, "Tokyo": 0} {
		hits, err := a.Search(threadstore.SearchParams{Term: term})
		if err != nil {
			t.Fatal(err)
		}
		if len(hits.Items) != want {
			t.Errorf("%q is in %d sessions, want %d", term, len(hits.Items), want)
		}
	}
	saved, err := store.Load(s.ID())
	if err != nil {
		t.Fatal(err)
	}
	if qs := kcodex.OpenQuestions(saved); len(qs) != 1 {
		t.Errorf("%d questions are open, want the one", len(qs))
	}
}

// TestEnvironmentAfterwards: what the model was told is in its history, and
// goes where that goes. A session resumed a week later is told the day, and
// not the rest again; one forked, what is another in the fork; one taken back
// to before it was told of a change, the change; and one with nothing left,
// all of it.
func TestEnvironmentAfterwards(t *testing.T) {
	w := &wall{at: evening}
	m := modeltest.NewFunc(t, func(int, model.Prompt) modeltest.Reply { return modeltest.Answer("好。") })
	cfg := atShop(t, m, w)
	cfg.Store = threadstore.NewMemory(nil)
	agent := func(cwd string) *kcodex.Agent {
		cfg.Cwd = cwd
		a, err := kcodex.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	open := func(s *kcodex.Session, err error) *kcodex.Session {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	shut := func(s *kcodex.Session) {
		t.Helper()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	const (
		week = "<current_date>2031-05-13</current_date>"
		blog = "<cwd>/Users/lin/blog</cwd>"
	)
	shop := agent("/Users/lin/shop")
	s := open(shop.Start(t.Context()), nil)
	id := s.ID()
	say(t, s, "一")
	shut(s)

	w.set(evening.Add(7 * 24 * time.Hour))
	s = open(shop.ResumeID(t.Context(), id))
	say(t, s, "二")
	checkWhere(t, m, "resumed", shopThen, week)
	shut(s)
	s = open(shop.ResumeID(t.Context(), id))
	say(t, s, "三")
	checkWhere(t, m, "resumed again, the same day", shopThen, week)
	shut(s)

	other := agent("/Users/lin/blog")
	f := open(other.Fork(t.Context(), id, kcodex.ForkParams{}))
	say(t, f, "四")
	checkWhere(t, m, "forked, elsewhere", shopThen, week, blog)

	s = open(shop.Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 1}))
	say(t, s, "还是三")
	checkWhere(t, m, "taken back to after the day was told", shopThen, week)
	s = open(shop.Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 2}))
	say(t, s, "还是二")
	checkWhere(t, m, "to before it was", shopThen, week)
	s = open(shop.Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 2}))
	say(t, s, "从头来")
	checkWhere(t, m, "to nothing", strings.Replace(shopThen, "2031-05-06", "2031-05-13", 1))
}

// TestEnvironmentSuspended: a turn suspended before midnight goes on after
// it, in another process: it is told the new day, and nothing twice.
func TestEnvironmentSuspended(t *testing.T) {
	w := &wall{at: evening}
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Answer("读完了。").Hold(0, g), modeltest.Answer("读完了。"))
	cfg := atShop(t, m, w)
	cfg.Store = threadstore.NewMemory(nil)
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	ended := make(chan error, 1)
	go func() {
		_, err := s.Run(t.Context(), "把 go.mod 读一遍", nil)
		ended <- err
	}()
	g.Wait(t)
	turn, err := s.Suspend(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := <-ended; !errors.Is(err, kcodex.ErrSuspended) {
		t.Fatalf("Run: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	w.set(evening.Add(8 * time.Hour))
	next, err := a.ResumeID(t.Context(), s.ID())
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if _, err := next.Recover(t.Context(), turn, nil); err != nil {
		t.Fatal(err)
	}
	checkWhere(t, m, "gone on with", shopThen, "<current_date>2031-05-07</current_date>")
	in := m.Prompts()[1].Input
	if said := in[2].Content[0].Text; len(in) != 4 || said != "把 go.mod 读一遍" {
		t.Errorf("the request going on is %+v", in)
	}
}
