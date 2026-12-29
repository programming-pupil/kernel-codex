package session

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/hostcontext"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 82: what the program brings, on the ways an input can go that end in
// no request of its turn.

func withFile(file, words string) userinput.Input {
	return userinput.Input{userinput.Text(words), userinput.Context(hostcontext.Context{Key: "open_file", Text: file})}
}

// TestContextSuspended: a turn suspended before it wrote its input leaves in
// the file what was brought with it as well, before what the user said.
func TestContextSuspended(t *testing.T) {
	entered, hold := make(chan struct{}), make(chan struct{})
	cfg := config(modeltest.New(t))
	cfg.UntrustedAsMessages = true // the file's lines are easier to read
	cfg.Admit = func(ctx context.Context, _ string) (func(), error) {
		close(entered)
		<-hold // deaf to ctx
		return nil, ctx.Err()
	}
	cfg.Rollout, _ = lockedRollout(t)
	t.Cleanup(func() { close(hold) })
	s := Start(t.Context(), cfg)
	if _, err := s.StartTurnInput(t.Context(), withFile("a.go", "读一遍"), SettingsUpdate{}); err != nil {
		t.Fatal(err)
	}
	<-entered
	if out, err := s.Suspend(t.Context()); err != nil || out.TurnID != "1" {
		t.Fatalf("Suspend = %+v, %v; want turn 1 suspended", out, err)
	}
	lines := describeLines(readRollout(t, cfg.Rollout.Path()))
	want := []string{"response_item message user <external_open_file>a.go</external_open_file>", "response_item message user 读一遍"}
	if !slices.Equal(lines[len(lines)-2:], want) {
		t.Errorf("the file is\n%s\nwant it to end with\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}

// TestContextLeftAfterError: what was brought with input steered into a turn
// that failed goes into the history with it: what of it is new by then.
func TestContextLeftAfterError(t *testing.T) {
	m := modeltest.New(t, modeltest.Fail(errServer))
	g := gate(m)
	s := Start(t.Context(), config(g))
	next(t, s) // SessionConfigured
	if _, err := s.StartOrSteerInput(t.Context(), withFile("a.go", "一"), SettingsUpdate{}); err != nil {
		t.Fatal(err)
	}
	arrived(t, g, "request 1")
	for _, in := range []userinput.Input{withFile("a.go", "二"), withFile("b.go", "三"), withFile("b.go", "四")} {
		if r, err := s.StartOrSteerInput(t.Context(), in, SettingsUpdate{}); err != nil || !r.Steered {
			t.Fatalf("StartOrSteer = %+v, %v; want steered", r, err)
		}
	}
	close(g.gate)
	upTo(t, s, "1")
	var got []string
	for _, it := range s.history.ForPrompt() {
		if it.IsContextOutput() {
			got = append(got, it.Name+" "+it.Output)
		} else {
			got = append(got, it.Content[0].Text)
		}
	}
	if want := []string{"open_file a.go", "一", "二", "open_file b.go", "三", "四"}; len(got) < len(want) || !slices.Equal(got[len(got)-len(want):], want) {
		t.Errorf("the history is %q, want it to end with %q", got, want)
	}
}
