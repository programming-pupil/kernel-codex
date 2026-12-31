//go:build unix

package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/handoff"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
)

// Lesson 109: what another session needs for a job.

const handedText = "## The user said\n- 1：别动 legacy/\n## Tried and dropped\n按名字找，漏了两处\n## Look first at\n`main.go`"

// opened is what a session starts with.
var opened = &handoff.Brief{Job: "x", From: handoff.From{Session: "s"}, Said: []handoff.Said{{Text: "只用自带库"}}, Wrote: "### Found out\n三处"}

// handOff has s hand off for job, or try to, and returns what it heard.
func handOff(t *testing.T, s *Session, job string) (b *handoff.Brief, events []Event, done TurnComplete) {
	t.Helper()
	start, err := s.StartHandoff(t.Context(), job)
	if err != nil || start.TurnID == "" {
		t.Fatalf("StartHandoff = %+v, %v", start, err)
	}
	for {
		ev := next(t, s)
		if ev.ID != start.TurnID {
			continue
		}
		events = append(events, ev)
		switch m := ev.Msg.(type) {
		case TurnEvent:
			if e, ok := m.Event.(engine.HandedOff); ok {
				b = e.Brief
			}
		case TurnComplete:
			return b, events, m
		}
	}
}

// itemLines are the lines of the file at path that make up its conversation.
func itemLines(t *testing.T, path string) (n int) {
	t.Helper()
	for _, l := range readRollout(t, path) {
		if l.Type == rollout.ResponseItemLine || l.Type == rollout.CompactedLine {
			n++
		}
	}
	return n
}

// TestHandoff: the request is the next one of the conversation, with what asks after it; what
// comes of it is told, and the conversation is the same as before, here and in the file.
func TestHandoff(t *testing.T) {
	s, m, path := worked(t, nil, withUsage(modeltest.Items(modeltest.Message("final_answer", handedText)), 1700), modeltest.Answer("好。"))
	before, lines := now(t, s), itemLines(t, path)
	asked := wire(s.history.ForPrompt())
	b, events, done := handOff(t, s, "  把 b 也改了\n")
	if done.Err != nil || done.Result.Requests != 1 {
		t.Fatalf("TurnComplete %+v", done)
	}
	var kinds []string
	for _, ev := range events {
		kinds = append(kinds, strings.TrimPrefix(describe(ev), ev.ID+" "))
	}
	if want := []string{"session.TurnStarted", "engine.HandingOff", "engine.RequestSent", "engine.HandedOff", "session.TurnComplete"}; !slices.Equal(kinds, want) {
		t.Errorf("events %q, want %q", kinds, want)
	}
	if n := len(m.Prompts()[2].Input) - 1; n < len(asked) {
		t.Fatalf("the request has %d items before the one that asks, want %d", n, len(asked))
	}
	p := m.Prompts()[2]
	if n := len(p.Input) - 1; n != len(asked) || !reflect.DeepEqual(wire(p.Input[:n]), asked) {
		t.Errorf("the request does not start with the conversation")
	}
	last := p.Input[len(p.Input)-1]
	if text := last.Content[0].Text; !strings.HasPrefix(text, "<handoff_prompt>") || !strings.Contains(text, "<next_job>\n把 b 也改了\n</next_job>") ||
		!strings.Contains(text, "1. 查一下 a，别动 legacy/\n</user_said>") {
		t.Errorf("it asks %+v", last)
	}
	if p.ToolChoice == nil || p.ToolChoice.Mode != codexapi.ToolChoiceNone || !reflect.DeepEqual(p.Tools, m.Prompts()[1].Tools) {
		t.Errorf("tool_choice %+v", p.ToolChoice)
	}
	want := &handoff.Brief{Job: "把 b 也改了", From: handoff.From{Session: s.id, Dir: s.cfg.Load().Cwd},
		Said: []handoff.Said{{Text: "查一下 a，别动 legacy/"}}, Wrote: "### Tried and dropped\n按名字找，漏了两处\n### Look first at\n`main.go`"}
	if !reflect.DeepEqual(b, want) {
		t.Errorf("Brief %+v\nwant %+v", b, want)
	}
	if now(t, s) != before || itemLines(t, path) != lines {
		t.Error("the conversation is another")
	}
	saved, err := rollout.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if es := spend.In(s.id, saved.Lines); len(es) != 3 || es[2].For != spend.Handoff || es[2].Counts.Total() != 1700 {
		t.Errorf("spent %+v", es)
	}
	runTurn(t, s, "接着")
	if next := wire(m.Prompts()[3].Input); len(next) != len(asked)+1 || !reflect.DeepEqual(next[:len(asked)], asked) {
		t.Errorf("the next turn sends %d items, want %d", len(next), len(asked)+1)
	}
}

// Whatever goes wrong, there is no hand-off, and the conversation is as it was.
func TestHandoffFails(t *testing.T) {
	calls := modeltest.Calls(modeltest.Call("c", "lookup", `{"q":"b"}`))
	for _, c := range []struct {
		name    string
		replies []modeltest.Reply
		want    string
	}{
		{"it goes on with the job", []modeltest.Reply{calls, calls, calls}, "it called lookup"},
		{"it writes something else", []modeltest.Reply{modeltest.Answer("我先看 main.go"), modeltest.Answer("好"), modeltest.Answer("好")}, "none of the headings is in it"},
		{"no such number", []modeltest.Reply{modeltest.Answer("## The user said\n2"), modeltest.Answer("## The user said\n3"), modeltest.Answer("## The user said\n4")}, "it named number 4 of what the user said, and there are 1"},
		{"the server", []modeltest.Reply{modeltest.Fail(&codexapi.APIError{StatusCode: 401, Message: "bad key"})}, "bad key"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _, path := worked(t, nil, c.replies...)
			before, lines := now(t, s), itemLines(t, path)
			b, _, done := handOff(t, s, "x")
			if b != nil || done.Err == nil || !strings.Contains(done.Err.Error(), c.want) || !strings.Contains(done.Err.Error(), "as it was") {
				t.Errorf("Brief %+v, error %v", b, done.Err)
			}
			if now(t, s) != before || itemLines(t, path) != lines {
				t.Error("the conversation is another")
			}
		})
	}
	t.Run("asked again, it does", func(t *testing.T) {
		s, m, _ := worked(t, nil, calls, modeltest.Answer(handedText))
		b, _, done := handOff(t, s, "x")
		if done.Err != nil || b == nil || done.Result.Requests != 2 {
			t.Fatalf("Brief %+v, %+v", b, done)
		}
		if p := m.Prompts()[3].Input; !strings.Contains(p[len(p)-1].Content[0].Text, "what came was not that: it called lookup") {
			t.Error("it is not told what was wrong")
		}
	})
	t.Run("stopped", func(t *testing.T) {
		g := modeltest.NewGate()
		s, _, path := worked(t, nil, modeltest.Answer(handedText).Hold(0, g))
		before, lines := now(t, s), itemLines(t, path)
		start, err := s.StartHandoff(t.Context(), "x")
		if err != nil {
			t.Fatal(err)
		}
		g.Wait(t)
		if st, err := s.StartTurn(t.Context(), "等等"); err != nil || st.NotStarted != NotIdle {
			t.Errorf("a turn meanwhile: %+v, %v", st, err)
		}
		if st, err := s.Steer(t.Context(), "等等", start.TurnID); err != nil || st.NotStarted != NotSteerable {
			t.Errorf("steered: %+v, %v", st, err)
		}
		if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
			t.Fatal(err)
		}
		for ev := next(t, s); ; ev = next(t, s) {
			if _, ok := ev.Msg.(TurnAborted); ok {
				break
			}
		}
		if now(t, s) != before || itemLines(t, path) != lines {
			t.Error("the conversation is another")
		}
	})
	t.Run("a question left open", func(t *testing.T) {
		g := modeltest.NewGate()
		s, m, _ := worked(t, nil, modeltest.Answer("我").Hold(0, g), modeltest.Answer(handedText))
		asked := len(s.history.ForPrompt())
		if _, err := s.StartTurn(t.Context(), "今天星期几？"); err != nil {
			t.Fatal(err)
		}
		g.Wait(t)
		submit(t, s, Interrupt{})
		for ev := next(t, s); ; ev = next(t, s) {
			if _, ok := ev.Msg.(TurnAborted); ok {
				break
			}
		}
		if b, _, done := handOff(t, s, "x"); b == nil {
			t.Fatalf("%+v", done)
		}
		p := m.Prompts()[3].Input
		if text := p[len(p)-1].Content[0].Text; len(p) != asked+1 || !strings.Contains(text, "\n2. 今天星期几？\n</user_said>") {
			t.Errorf("%d items, want %d, and the last is\n%s", len(p), asked+1, text)
		}
	})
	t.Run("nothing to say", func(t *testing.T) {
		m := modeltest.New(t)
		cfg := config(m)
		cfg.HandedOff = opened // what was said before was not said here
		s := Start(t.Context(), cfg)
		t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
		if _, err := s.StartHandoff(t.Context(), " \n"); !errors.Is(err, ErrNoJob) {
			t.Errorf("no job: %v", err)
		}
		if _, _, done := handOff(t, s, "x"); !errors.Is(done.Err, ErrNothingToHandOff) || done.Result.Requests != 0 {
			t.Errorf("%+v", done)
		}
	})
}

// What the user said before the conversation was made short is in the list once, though the
// conversation has it no more, or has it in another place; and so is what they had said in the
// session before this one.
func TestHandoffOfAllThatWasSaid(t *testing.T) {
	b := &handoff.Brief{From: handoff.From{Session: "s"}, Said: []handoff.Said{{Text: "只用自带库"}}}
	s, m, _ := worked(t, func(c *Config) { c.HandedOff = b }, modeltest.Answer(aSummary), modeltest.Answer("好"), modeltest.Answer("## The user said\n1、3\n"))
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Fatal(done.Err)
	}
	runTurn(t, s, "群里先别发\n\n改 c")
	got, _, done := handOff(t, s, "x")
	if done.Err != nil {
		t.Fatal(done.Err)
	}
	p := m.Prompts()[4].Input
	if want := "<user_said>\n1. 只用自带库\n2. 查一下 a，别动 legacy/\n3. 群里先别发\n4. 改 c\n</user_said>"; !strings.Contains(p[len(p)-1].Content[0].Text, want) {
		t.Errorf("the list is not %q in\n%s", want, p[len(p)-1].Content[0].Text)
	}
	if want := []handoff.Said{{Text: "只用自带库"}, {Text: "群里先别发"}}; !reflect.DeepEqual(got.Said, want) || len(got.Left) != 2 {
		t.Errorf("Said %+v, Left %+v", got.Said, got.Left)
	}
}

// The conversation has room for some of what they said, made short, and the file has all.
func TestHandoffOfWhatIsOnlyInTheFile(t *testing.T) {
	s, m, _ := worked(t, nil, modeltest.Answer("好"), modeltest.Answer(aSummary), modeltest.Answer("## The user said\n1\n"))
	runTurn(t, s, "看日志 "+strings.Repeat("一行 ", 60_000))
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Fatal(done.Err)
	}
	if text := strings.Join(describeItems(s.history.ForPrompt()), "\n"); strings.Contains(text, "legacy/") {
		t.Fatalf("the conversation has it still:\n%.300s", text)
	}
	b, _, done := handOff(t, s, "x")
	if done.Err != nil || len(b.Said) != 1 || b.Said[0].Text != "查一下 a，别动 legacy/" || len(b.Left) != 1 {
		t.Fatalf("%+v", done)
	}
	if p := m.Prompts()[4].Input; !strings.Contains(p[len(p)-1].Content[0].Text, "\n1. 查一下 a，别动 legacy/\n2. 看日志 ") {
		t.Error("the list does not have it")
	}
}

// openedIn says where in input, as it was sent, the model is told of the session before, by
// kind, and what the user said.
func openedIn(input []codexapi.Item) (all []string) {
	for _, it := range input {
		if key, ok := fragment.HostKey(it); ok {
			all = append(all, key)
		} else if it.Role == "user" {
			text := it.Content[0].Text
			if name, _, marked := strings.Cut(strings.TrimPrefix(text, "<"), ">"); marked {
				text = name
			}
			all = append(all, text)
		}
	}
	return all
}

// wire is items as a request has them: without the notes, and the ids kcodex gave.
func wire(items []codexapi.Item) (all []string) {
	for _, it := range items {
		b, _ := json.Marshal(it)
		all = append(all, string(b))
	}
	return all
}

// TestHandedOff: the model is told before the user's first words, once; and again after the
// conversation has been made short, before the next words; a session resumed from its file goes
// by what is in its conversation.
func TestHandedOff(t *testing.T) {
	b := opened
	told := []string{"handed_off_session", "said_before", "handoff_notes"}
	s, m, path := worked(t, func(c *Config) { c.HandedOff = b }, modeltest.Answer("好"), modeltest.Answer(aSummary), modeltest.Answer("好"), modeltest.Answer("好"))
	runTurn(t, s, "二")
	first := append(slices.Clone(told), "查一下 a，别动 legacy/")
	for i, want := range [][]string{first, first, append(slices.Clone(first), "二")} {
		if got := openedIn(m.Prompts()[i].Input); !slices.Equal(got, want) {
			t.Errorf("request %d has %q, want %q", i+1, got, want)
		}
	}
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Fatal(done.Err)
	}
	runTurn(t, s, "三")
	want := append(append([]string{"查一下 a，别动 legacy/", "二", "conversation_summary"}, told...), "三")
	if got := openedIn(m.Prompts()[4].Input); !slices.Equal(got, want) {
		t.Errorf("after the summary: %q, want %q", got, want)
	}
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	r, _ := fromFile(t, path)
	cfg := config(m)
	cfg.Restored, cfg.HandedOff = r, b
	s = Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	runTurn(t, s, "四")
	if got := openedIn(m.Prompts()[5].Input); !slices.Equal(got, append(want, "四")) {
		t.Errorf("resumed: %q", got)
	}
}

// The files it changed, in whichever turn, as they are now; the commands that run on.
func TestHandoffFiles(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(change("c1", "2", "二")), modeltest.Answer("好"),
		modeltest.Calls(change("c2", "3", "三")), modeltest.Calls(change("c3", "1", "一")), modeltest.Answer("好"),
		modeltest.Answer("## Found out\n`out/x.csv`"))
	cfg, dir := patchConfig(t, m)
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	runTurn(t, s, "改")
	runTurn(t, s, "再改")
	var lines []string
	for _, l := range readRollout(t, cfg.Rollout.Path()) {
		if s := fmt.Sprint(l.Payload); strings.Contains(s, "files_changed") {
			lines = append(lines, s)
		}
	}
	if len(lines) != 2 {
		t.Errorf("%d lines tell of the files, want one a turn: %q", len(lines), lines)
	}
	b, _, done := handOff(t, s, "x")
	if done.Err != nil {
		t.Fatal(done.Err)
	}
	if len(b.From.Files) != 1 || b.From.Files[0].How != "changed" || b.From.Files[0].ID == "" || !strings.HasSuffix(b.From.Files[0].Path, "/a.txt") || b.From.Untold {
		t.Errorf("From %+v", b.From)
	}
	if !slices.Equal(b.From.Missing, []string{"out/x.csv"}) || b.From.Dir != dir {
		t.Errorf("Missing %q in %s", b.From.Missing, b.From.Dir)
	}
}

// A command says nothing of what it changes: what its line names is looked at, and the rest is
// not known.
func TestHandoffFilesOfACommand(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "exec_command", `{"cmd":"echo 1 > named.txt; echo 1 > $(echo un)named.txt"}`)), modeltest.Answer("好。"), modeltest.Answer(handedText))
	cfg, dir := execConfig(t, m)
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	runTurn(t, s, "写两个文件，别动 legacy/")
	b, _, done := handOff(t, s, "x")
	if done.Err != nil {
		t.Fatal(done.Err)
	}
	if _, err := os.Stat(filepath.Join(dir, "unnamed.txt")); err != nil {
		t.Fatal(err)
	}
	if len(b.From.Files) != 1 || b.From.Files[0].How != "added" || filepath.Base(b.From.Files[0].Path) != "named.txt" {
		t.Errorf("Files = %+v", b.From.Files)
	}
}

// The command goes on where it was, and the other session is told that there is one.
func TestHandoffRunning(t *testing.T) {
	const cmd = "echo $$ > pid; sleep 60"
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "exec_command", `{"cmd":"echo $$ > pid; sleep 60","yield_time_ms":250}`)), modeltest.Answer("好。"), modeltest.Answer(handedText))
	cfg, _ := execConfig(t, m)
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	runTurn(t, s, "跑一下迁移，别动 legacy/")
	b, _, done := handOff(t, s, "x")
	if done.Err != nil || !slices.Equal(b.From.Running, []string{cmd}) {
		t.Fatalf("%+v, %+v", b, done)
	}
	if got := s.BackgroundTerminals(); len(got) != 1 || !got[0].Running {
		t.Errorf("BackgroundTerminals = %v", got)
	}
	// It has no file: what is in the conversation has to do, and that may not be all.
	if !b.From.Untold || !slices.Equal(b.Said, []handoff.Said{{Text: "跑一下迁移，别动 legacy/"}}) {
		t.Errorf("without a file: %+v", b)
	}
}

// fullDisk is a Recorder that has lines it cannot write.
type fullDisk struct{ *rollout.Recorder }

func (fullDisk) Flush() error { return errFull }

// The last lines are not in the file: it is not taken for all there is.
func TestHandoffOfAFileThatIsBehind(t *testing.T) {
	s, _, _ := worked(t, func(c *Config) { c.Rollout = fullDisk{newRollout(t, t.TempDir(), nil)} }, modeltest.Answer(handedText))
	b, evs, done := handOff(t, s, "x")
	if done.Err != nil || !b.From.Untold || len(b.Said) != 1 {
		t.Fatalf("%+v, %+v", b, done)
	}
	if !slices.ContainsFunc(of[engine.Warning](evs), func(w engine.Warning) bool {
		return strings.HasPrefix(w.Message, "the session's file cannot be read (disk full)")
	}) {
		t.Errorf("nobody is told: %+v", evs)
	}
}

// Whoever makes the conversation short, only a model can write this.
func TestHandoffNotByServer(t *testing.T) {
	s, m, _ := worked(t, byServer, modeltest.Answer(handedText))
	b, _, done := handOff(t, s, "x")
	if done.Err != nil || b == nil || done.Result.Requests != 1 || modeltest.Triggered(m.Prompts()[2].Input) {
		t.Errorf("%+v, %+v", b, done)
	}
}

// The conversation fits the one that answered last, and not the one that was picked since: so
// it writes.
func TestHandoffByWhom(t *testing.T) {
	pl := looked()
	first := pl.reply
	pl.reply = func(n int, p model.Prompt) modeltest.Reply {
		if k, _ := fragment.KindOf(p.Input[len(p.Input)-1]); k == fragment.HandoffPrompt {
			return modeltest.Answer(handedText)
		}
		return first(n, p)
	}
	s, _ := at(t, pl, reads)
	turn(t, s, "别动 legacy/")
	switchTo(t, s, "small")
	before := now(t, s)
	b, evs, done := handOff(t, s, "x")
	if done.Err != nil || len(b.Said) != 1 {
		t.Fatalf("%+v, %+v", b, done)
	}
	if want := []string{"big turn", "big turn", "big turn"}; !slices.Equal(pl.asked, want) {
		t.Errorf("asked %q, want %q", pl.asked, want)
	}
	if h := of[engine.HandingOff](evs); len(h) != 1 || h[0].By != "big" || h[0].Why != engine.SmallerWindow || h[0].Said != 1 {
		t.Errorf("HandingOff %+v", h)
	}
	if now(t, s) != before {
		t.Error("the conversation is another")
	}
}
