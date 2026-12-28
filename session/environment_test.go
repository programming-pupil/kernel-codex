package session

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/environment"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// night is a clock that stands at a quarter past four in the afternoon in
// UTC, on 6 May 2031: past midnight in Tokyo.
type night struct{ stopped bool }

func (n night) Now() (time.Time, error) {
	if n.stopped {
		return time.Time{}, errors.New("the clock has stopped")
	}
	return time.Date(2031, 5, 6, 16, 15, 0, 0, time.UTC), nil
}

func (night) Sleep(context.Context, time.Duration) error { return nil }

// TestSearchDay: what the web had is dated by the day the model is told, in
// the user's zone and by the session's clock. Lesson 80.
func TestSearchDay(t *testing.T) {
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	m := modeltest.New(t, modeltest.Calls(run("call_1", lookFor)), modeltest.Answer("3.99.0。"))
	cfg := webRun(m, overWeb())
	cfg.Clock, cfg.Environment = night{}, &environment.Config{Zone: tokyo}
	s := Start(t.Context(), cfg)
	next(t, s)
	if done := turn(t, s, "最新是哪一版？"); done.Err != nil {
		t.Fatal(done.Err)
	}
	shutdownNow(t, s)
	in := m.Prompts()[1].Input
	told := func(it codexapi.Item) bool { return strings.Contains(it.Content[0].Text, "<current_date>2031-05-07<") }
	if found := in[len(in)-1].Output; !told(in[1]) || !strings.HasPrefix(found, "Fetched on 2031-05-07; ") {
		t.Errorf("told %q; found %q", in[1].Content[0].Text, found)
	}

	// Without a clock to go by, and told no time, it is still dated.
	c := Config{Clock: night{stopped: true}, Environment: &environment.Config{NoTime: true, Zone: tokyo}}
	day := func() string { return time.Now().In(tokyo).Format(time.DateOnly) }
	if before, got := day(), c.today(); got != before && got != day() { // midnight may go by here too
		t.Errorf("%s, want %s", got, before)
	}
}
