package trial

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

func noWait(int) time.Duration { return 0 }

// started reads a trial of one task, twice for each version, with its
// replies in dir.
func started(t *testing.T, dir, toml string) (*Trial, *Kept) {
	t.Helper()
	tr, err := Read(inDir(t, "t.toml", toml))
	if err != nil {
		t.Fatal(err)
	}
	reqs, err := tr.Requests(oneMany())
	if err != nil {
		t.Fatal(err)
	}
	k, err := tr.Open(dir, reqs)
	if err != nil {
		t.Fatal(err)
	}
	return tr, k
}

func oneMany() model.Prompt {
	p := base()
	p.Input[0].Content[0].Text = "话要多。"
	return p
}

func kept(t *testing.T, dir string) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range files {
		files[i] = filepath.Base(files[i])
	}
	return strings.Join(files, " ")
}

// TestSend: a request that failed for a while goes again, one that cannot
// work stops the trial, and what came is there for the next time. Halfway,
// nobody is told how it stands.
func TestSend(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "r")
	busy := &codexapi.APIError{StatusCode: 503, Message: "busy"}
	refused := &codexapi.APIError{StatusCode: 401, Message: "no such key"}
	_, k := started(t, dir, versions+oneTask)
	var told []string
	hear := func(r Request, err error) {
		s := k.t.name(r)
		if err != nil {
			s += " failed"
		}
		told = append(told, s)
	}
	err := k.Send(t.Context(), modeltest.New(t,
		modeltest.Answer("在"), modeltest.Reply{Err: busy}, modeltest.Reply{Events: []codexapi.Event{codexapi.OutputItemDone{Item: says("在")}}, End: model.ErrStreamClosed},
		modeltest.Answer("不"), modeltest.Reply{Err: refused}), 10, noWait, hear)
	if !errors.Is(err, refused) {
		t.Errorf("err = %v", err)
	}
	if want := []string{"one-a-01", "one-b-01 failed", "one-b-01 failed", "one-b-01", "one-b-02 failed"}; !slices.Equal(told, want) {
		t.Errorf("told %q", told)
	}
	if got := kept(t, dir); got != "one-a-01.json one-b-01.json plan.json" {
		t.Errorf("kept %s", got)
	}
	if _, _, err := k.Judge(); !errors.Is(err, ErrMissing) || err.Error() != "not all replies are in: 2 of 4 to come" {
		t.Errorf("judged halfway: %v", err)
	}

	// Another day: the two that are missing, and no more.
	_, k = started(t, dir, versions+oneTask)
	m := modeltest.New(t, modeltest.Answer("在"), modeltest.Answer("在"))
	if err := k.Send(t.Context(), m, 2, noWait, nil); err != nil {
		t.Fatal(err)
	}
	if s := m.Prompts()[0].Input[0].Content[0].Text; s != "话要少。" {
		t.Errorf("the first one missing is b's, sent %q", s)
	}
	outs, all, err := k.Judge()
	if err != nil || len(outs) != 1 || outs[0].Tally != (Tally{2, 2, 1}) || len(all) != 4 {
		t.Errorf("%+v, %d replies, %v", outs, len(all), err)
	}
	// All there: nothing goes out, whatever may.
	if err := k.Send(t.Context(), modeltest.New(t), 9, noWait, nil); err != nil {
		t.Error(err)
	}
}

// TestSendNoMore: no request goes out above the number allowed: none if it
// is too small from the start, and a retry counts.
func TestSendNoMore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "r")
	_, k := started(t, dir, versions+oneTask)
	if err := k.Send(t.Context(), modeltest.New(t), 3, noWait, nil); err == nil || !strings.Contains(err.Error(), "4 requests are still to go out, and only 3 may") {
		t.Errorf("%v", err)
	}
	if got := kept(t, dir); got != "" {
		t.Errorf("kept %s", got)
	}
	busy := modeltest.Reply{Err: &codexapi.APIError{StatusCode: 503}}
	m := modeltest.New(t, busy, modeltest.Answer("在"), modeltest.Answer("在"), modeltest.Answer("在"))
	if err := k.Send(t.Context(), m, 4, noWait, nil); err == nil || !strings.Contains(err.Error(), "as many requests went out as may") {
		t.Errorf("%v", err)
	}
	if n := len(m.Prompts()); n != 4 {
		t.Errorf("%d requests, 4 allowed", n)
	}
	// One that keeps failing is given up, long before the number is used up.
	_, k = started(t, filepath.Join(t.TempDir(), "r"), versions+oneTask)
	m = modeltest.New(t, busy, busy, busy, busy)
	if err := k.Send(t.Context(), m, 99, noWait, nil); err == nil || len(m.Prompts()) != maxTries {
		t.Errorf("%v after %d requests", err, len(m.Prompts()))
	}
}

// TestSendStopped: stopped while a reply comes in, or while it waits to try
// again: what is whole is kept, what is not is not, and it goes no further.
func TestSendStopped(t *testing.T) {
	for _, waiting := range []bool{false, true} {
		dir := filepath.Join(t.TempDir(), "r")
		_, k := started(t, dir, versions+oneTask)
		ctx, stop := context.WithCancel(t.Context())
		g := modeltest.NewGate()
		second := modeltest.Answer("在").Hold(1, g)
		wait := noWait
		if waiting {
			second = modeltest.Reply{Err: &codexapi.APIError{StatusCode: 503}}
			wait = func(int) time.Duration { stop(); return time.Hour }
		} else {
			go func() { <-g.Reached(); stop() }()
		}
		m := modeltest.New(t, modeltest.Answer("在"), second)
		if err := k.Send(ctx, m, 9, wait, nil); !errors.Is(err, context.Canceled) {
			t.Errorf("waiting %v: %v", waiting, err)
		}
		g.Open()
		if got := kept(t, dir); got != "one-a-01.json plan.json" || len(m.Prompts()) != 2 {
			t.Errorf("waiting %v: kept %s after %d requests", waiting, got, len(m.Prompts()))
		}
	}
}

// TestChangedAfterwards: with replies in, the trial is what it was: other
// words, tasks or numbers are another trial. The rules may change, and it is
// said.
func TestChangedAfterwards(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "r")
	_, k := started(t, dir, versions+oneTask)
	if err := k.Send(t.Context(), modeltest.New(t, modeltest.Answer("在"), modeltest.Answer("在"), modeltest.Answer("在"), modeltest.Answer("没")), 4, noWait, nil); err != nil {
		t.Fatal(err)
	}
	for _, changed := range []string{
		strings.Replace(versions, "runs = 2", "runs = 3", 1) + oneTask,
		strings.Replace(versions, "runs = 2", "runs = 1", 1) + oneTask, // the ones that came out right
		strings.Replace(versions, `put = "少"`, `put = "短"`, 1) + oneTask,
		versions + strings.Replace(oneTask, "在吗", "在不在", 1),
	} {
		tr, err := Read(inDir(t, "t.toml", changed))
		if err != nil {
			t.Fatal(err)
		}
		reqs, err := tr.Requests(oneMany())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tr.Open(dir, reqs); err == nil || !strings.Contains(err.Error(), "has the replies to another trial") {
			t.Errorf("%s: %v", changed, err)
		}
	}
	_, k = started(t, dir, versions+strings.Replace(oneTask, `says = "在"`, `says = "没"`, 1))
	outs, _, err := k.Judge()
	if err != nil || !k.Rejudged || outs[0].A+outs[0].B != 1 {
		t.Errorf("other rules: %+v, rejudged %v, %v", outs, k.Rejudged, err)
	}
	if _, k = started(t, dir, versions+oneTask); k.Rejudged {
		t.Error("the same rules: rejudged")
	}
}

// TestWriteRequests: what goes out some other way comes back the same way:
// the requests are there to send, and a reply put beside them is counted.
func TestWriteRequests(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "r")
	_, k := started(t, dir, versions+oneTask)
	if err := k.WriteRequests(); err != nil {
		t.Fatal(err)
	}
	if got := kept(t, dir); got != "one-a.request.json one-b.request.json plan.json" {
		t.Errorf("kept %s", got)
	}
	b, err := os.ReadFile(filepath.Join(dir, "one-b.request.json"))
	if err != nil || !strings.Contains(string(b), "话要少。") || !strings.Contains(string(b), "在吗") {
		t.Errorf("%s, %v", b, err)
	}
	const reply = `{"status": "completed", "output": [{"type": "message", "content": [{"type": "output_text", "text": "在"}]}]}`
	if err := os.WriteFile(filepath.Join(dir, "one-b-02.json"), []byte(reply), 0o666); err != nil {
		t.Fatal(err)
	}
	if _, k = started(t, dir, versions+oneTask); len(k.Missing()) != 3 {
		t.Errorf("%d missing, want 3", len(k.Missing()))
	}
}
