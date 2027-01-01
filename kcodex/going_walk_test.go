//go:build unix

package kcodex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 99.

// puppet is a model that does what the user says: a tool's name, a space, and the
// arguments; anything else it answers. It sums up in no word of what was started.
func puppet(n int, p model.Prompt) modeltest.Reply {
	if last := p.Input[len(p.Input)-1]; last.Role == "developer" && len(last.Content) > 0 && strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>") {
		return modeltest.Answer(summary)
	}
	for _, it := range slices.Backward(p.Input) {
		if _, _, notice := it.Notice(); it.IsToolOutput() && !notice || fragment.Last([]codexapi.Item{it}, fragment.ConversationSummary) == 0 {
			break
		}
		if !userinput.ByUser(it) {
			continue
		}
		if name, args, ok := strings.Cut(it.Content[0].Text, " {"); ok && !strings.Contains(name, "<") {
			return modeltest.Calls(modeltest.Call(fmt.Sprintf("call_%d", n), name, "{"+args))
		}
		break
	}
	return modeltest.Answer(wordy)
}

// afoot is what the test knows of a session: what is started in it, and what its
// conversation says of that.
type afoot struct {
	commands map[int]string // that nobody has read the end of, by session
	scripts  map[int]string // by cell
	over     map[int]bool   // the scripts among them that are done
	stored   []string

	put  []string // by scripts, since the last turn
	said spoken
	past []spoken // before each turn
}

type spoken struct {
	calls []string // that started something, and are in it
	note  string   // what was started before the summary
	gone  bool     // and that nothing of it is there
	alien bool     // the note is of a session that is closed
	open  string   // the question that waits
	words []string // of scripts
	cell  int      // the last script it had
}

func (g *afoot) turn() {
	s := g.said
	s.calls, s.words = slices.Clone(s.calls), slices.Clone(s.words)
	g.past = append(g.past, s)
}

// reopened is what a new session of the same conversation has.
func (g *afoot) reopened() {
	g.commands, g.scripts, g.over, g.stored = map[int]string{}, map[int]string{}, map[int]bool{}, nil
	for i := range g.past {
		g.past[i].alien = true
	}
	g.said.alien, g.put = true, nil
}

func (g *afoot) text() string {
	var b strings.Builder
	for _, id := range slices.Sorted(maps.Keys(g.commands)) {
		fmt.Fprintf(&b, "session %d: %s\n", id, g.commands[id])
	}
	for _, id := range slices.Sorted(maps.Keys(g.scripts)) {
		state := ""
		if g.over[id] {
			state = ", over, wait to collect"
		}
		fmt.Fprintf(&b, "script cell %d%s: %s\n", id, state, g.scripts[id])
	}
	if len(g.stored) > 0 {
		b.WriteString("stored by scripts, for load: ")
		for i, k := range g.stored {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "%q (1 B)", k)
		}
	}
	return strings.TrimSpace(b.String())
}

// short is what becomes of it when the conversation is made short.
func (g *afoot) short() (want *kcodex.Going) {
	g.said = spoken{note: g.text(), open: g.said.open, cell: g.said.cell}
	if g.said.note == "" && g.said.open == "" {
		return nil
	}
	want = &kcodex.Going{Stored: len(g.stored), Commands: slices.Sorted(maps.Keys(g.commands)), Scripts: slices.Sorted(maps.Keys(g.scripts))}
	if g.said.open != "" {
		want.Questions = 1
	}
	return want
}

// TestGoingWalk: the model starts commands and scripts, stops them, reads their end,
// stores something, asks the user and does not wait; the user answers, or says something
// else; a script says something when nobody listens; the conversation is made short, when
// the user wants it or in the middle of a turn; the session is closed and resumed, forked,
// taken back a turn. In each request what goes on is there once: by the call that started
// it, or, if that is gone, in the note after the summary. What does not go on is not
// spoken of as if it did; the question that waits is there, whole; what a script said is
// there once; and what the model was sent before is what the next request starts with.
func TestGoingWalk(t *testing.T) {
	var mu sync.Mutex
	saw := map[string]int{}
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(24) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				walkGoing(t, seed, func(what string) {
					mu.Lock()
					defer mu.Unlock()
					saw[what]++
				})
			})
		}
	})
	t.Log(saw)
	for _, what := range []string{"made short", "made short within a turn", "a note", "gone", "a question after a summary", "words without their call", "words behind it"} {
		if saw[what] < 3 {
			t.Errorf("%s: %d times: the walks do not get there", what, saw[what])
		}
	}
}

func walkGoing(t *testing.T, seed uint64, saw func(string)) {
	r := rand.New(rand.NewPCG(seed, 99))
	var mu sync.Mutex
	gates := map[int]chan struct{}{}
	gate := kcodex.Parallel(kcodex.NewTool(kcodex.ToolSpec{Type: "function", Name: "gate", Description: "Waits.", Parameters: json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer"}}}`)},
		func(ctx context.Context, a struct{ N int }) (string, error) {
			mu.Lock()
			c := gates[a.N]
			mu.Unlock()
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-c:
				return "open", nil
			}
		}))
	m := &noting{Model: modeltest.NewFunc(t, puppet)}
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", AskAsync: true, ToolMode: kcodex.ToolModeCodeMode, SessionsDir: filepath.Join(t.TempDir(), "sessions"),
		BypassApprovals: true, Tools: []kcodex.Tool{kcodex.ExecCommand(), kcodex.WriteStdin(), kcodex.CodeMode(), kcodex.CodeModeWait(), kcodex.Parallel(big()), gate}}
	cfg.ModelOverrides.ContextWindow = 14_000
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer func() { _ = s.Close() }()
	g := &afoot{commands: map[int]string{}, scripts: map[int]string{}, over: map[int]bool{}}
	waiting := map[int]int{} // the cells that wait for a gate, and for which
	asked := map[string]ask.Posted{}
	var log []string
	var before []codexapi.Item // what the next request starts with; nil: another
	fail := func(format string, args ...any) {
		t.Helper()
		var in []string
		for _, it := range m.now() {
			in = append(in, short(it))
		}
		t.Fatalf("seed %d: %s\n%s\nthe model reads\n%s", seed, fmt.Sprintf(format, args...), strings.Join(log, "\n"), strings.Join(in, "\n"))
	}
	reopen := func(next *kcodex.Session, err error) {
		t.Helper()
		if err != nil {
			fail("%v", err)
		}
		s = next
		g.reopened()
		clear(waiting)
	}

	for step := range 22 {
		words, by := "", 0 // what the user says, and what comes of it
		size := 0
		some := func(ids map[int]string) int {
			all := slices.Sorted(maps.Keys(ids))
			return all[r.IntN(len(all))]
		}
		by = r.IntN(17)
		if g.said.open != "" && r.IntN(2) == 0 { // a question waits for one turn, no longer
			by = []int{8, 10, 12}[r.IntN(3)]
		} else if len(waiting) > 0 && r.IntN(3) == 0 {
			by = []int{10, 15}[r.IntN(2)]
		}
		switch {
		case step == 0:
			by, words = -1, "say 0"
		case by <= 1 && len(g.commands) < 3:
			words = fmt.Sprintf(`exec_command {"cmd":"echo up-%d; sleep 600","yield_time_ms":250}`, step)
		case by == 2 && len(g.commands) > 0:
			size = some(g.commands)
			words = fmt.Sprintf(`write_stdin {"session_id":%d,"chars":"\u0003","yield_time_ms":5000}`, size)
		case by == 3 && len(g.scripts) < 3:
			words = fmt.Sprintf(`exec {"code":"store(\"k%d\", 1); yield_control(); await new Promise(f => setTimeout(f, 600000));"}`, step)
		case by == 4 && len(g.scripts) < 3:
			mu.Lock()
			gates[step] = make(chan struct{})
			mu.Unlock()
			words = fmt.Sprintf(`exec {"code":"const g = tools.gate({n: %d}); yield_control(); await g; notify(\"word-%d\");"}`, step, step)
		case by == 5 && len(g.scripts) > 0:
			size = some(g.scripts)
			words = fmt.Sprintf(`wait {"cell_id":"%d","terminate":true}`, size)
		case by == 6 || by == 7:
			words = fmt.Sprintf(`request_user_input_async {"questions":[{"title":"q-%d","options":["a","b"]}]}`, step)
		case by == 8 && g.said.open != "":
			words = kcodex.ReplyMessage(asked[g.said.open].Reply("a"))
		case by == 9:
			words = "big {}"
		case by == 10 || by == 11:
			log = append(log, fmt.Sprintf("%d: made short", step))
			g.turn()
			was := g.said
			want := g.short()
			switch c, err := s.Compact(t.Context(), "", nil); {
			case errors.Is(err, kcodex.ErrNothingToCompact), errors.Is(err, kcodex.ErrNotShorter):
				g.said = was // it was a turn, though
			case err != nil:
				fail("%v", err)
			case !reflect.DeepEqual(c.Going, want):
				fail("the user is told of %+v, want %+v", c.Going, want)
			default:
				for _, w := range g.put {
					if !slices.ContainsFunc(m.now(), func(it codexapi.Item) bool { _, text, _ := it.Notice(); return text == w }) {
						fail("the summary was made without %s", w)
					}
				}
				before, g.put = nil, nil
				saw("made short")
			}
			continue
		case by == 12:
			log = append(log, fmt.Sprintf("%d: resumed", step))
			_ = s.Close()
			g.said.words = append(g.said.words, g.put...) // in the file by now
			reopen(a.ResumeID(t.Context(), s.ID()))
			continue
		case by == 13:
			log = append(log, fmt.Sprintf("%d: forked", step))
			old := s
			reopen(a.Fork(t.Context(), s.ID(), kcodex.ForkParams{}))
			defer func() { _ = old.Close() }() // it goes on, and is another's
			continue
		case by == 14 && len(g.past) > 1:
			log = append(log, fmt.Sprintf("%d: taken back", step))
			g.said, g.past = g.past[len(g.past)-1], g.past[:len(g.past)-1]
			reopen(a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1}))
			before = nil
			continue
		case by == 15 && len(waiting) > 0:
			id := slices.Sorted(maps.Keys(waiting))[0]
			n := waiting[id]
			delete(waiting, id)
			log = append(log, fmt.Sprintf("%d: script %d says word-%d, and is done", step, id, n))
			close(gates[n])
			for end := time.Now().Add(time.Minute); slices.Contains(s.RunningScripts(), id); time.Sleep(time.Millisecond) {
				if time.Now().After(end) {
					fail("script %d runs on", id)
				}
			}
			g.over[id] = true
			g.put = append(g.put, fmt.Sprintf("word-%d", n))
			continue
		case by == 16 && r.IntN(2) == 0 && len(g.commands)+len(g.scripts) > 0:
			log = append(log, fmt.Sprintf("%d: the user stops all of it", step))
			if err := s.CleanBackgroundTerminals(t.Context()); err != nil {
				fail("%v", err)
			}
			for id := range g.scripts {
				g.over[id] = true // how far it got is there for who asks
			}
			clear(g.commands)
			clear(waiting)
			continue
		default:
			by, words = -1, fmt.Sprintf("say %d", step)
		}

		log = append(log, fmt.Sprintf("%d: %s", step, words))
		g.turn()
		g.said.words, g.put = append(g.said.words, g.put...), nil
		if g.said.alien && g.said.note != "" {
			g.said.gone = true
		}
		if by != 8 {
			g.said.open = ""
		}
		var told *kcodex.Going
		shorts, sent := 0, len(m.all())
		if _, err := s.Run(t.Context(), words, func(ev kcodex.Event) {
			switch ev := ev.(type) {
			case kcodex.Compacted:
				shorts++
				told = ev.Going
			case kcodex.QuestionsPosted:
				asked[ev.Questions[0].Title] = ev.Questions[0]
			}
		}); err != nil {
			fail("%v", err)
		}
		if first := m.all()[sent]; before != nil && (len(first) < len(before) || !reflect.DeepEqual(first[:len(before)], before)) {
			fail("the request does not start with the last one, but as\n%+v", first)
		}
		if shorts > 0 {
			saw("made short within a turn")
			if by != 9 {
				fail("it was made short %d times", shorts)
			}
			g.said.calls, g.said.gone = nil, false
			if want := g.short(); !reflect.DeepEqual(told, want) {
				fail("within the turn the user is told of %+v, want %+v", told, want)
			}
		}
		in := m.now()
		out := ""
		for _, it := range slices.Backward(in) {
			if _, _, notice := it.Notice(); it.IsToolOutput() && !notice {
				out = it.Output
				for _, c := range it.Result().Parts {
					out += c.Text
				}
				break
			}
		}
		switch by {
		case 0, 1:
			line := fmt.Sprintf("echo up-%d; sleep 600", step)
			id := 0
			for _, b := range s.BackgroundTerminals() {
				if b.Command == line {
					id = b.ID
				}
			}
			if id == 0 {
				fail("it does not run: %s", out)
			}
			g.commands[id] = line
			g.said.calls = append(g.said.calls, line)
		case 2:
			delete(g.commands, size)
		case 3, 4:
			g.said.cell++
			cell := g.said.cell
			if !strings.Contains(out, fmt.Sprintf("cell ID %d", cell)) {
				fail("script %d: %s", cell, out)
			}
			line := fmt.Sprintf(`const g = tools.gate({n: %d}); yield_control(); await g; notify("word-%d");`, step, step)
			if by == 3 {
				line = fmt.Sprintf(`store("k%d", 1); yield_control(); await new Promise(f => setTimeout(f, 600000));`, step)
				g.stored = append(g.stored, fmt.Sprintf("k%d", step))
				slices.Sort(g.stored)
			} else {
				waiting[cell] = step
			}
			g.scripts[cell] = line
			g.said.calls = append(g.said.calls, line)
		case 5:
			delete(g.scripts, size)
			delete(g.over, size)
			delete(waiting, size)
		case 6, 7:
			g.said.open = fmt.Sprintf("q-%d", step)
		}

		// What it reads.
		var notes, calls []string
		heard := map[string]int{}
		question := 0
		for i, it := range in {
			if key, _ := fragment.HostKey(it); key == fragment.StartedEarlier {
				_, text, listed := strings.Cut(it.Output, "still there:\n")
				if !listed {
					text = "gone"
				}
				notes = append(notes, strings.TrimSpace(text))
			}
			if it.IsToolCall() {
				var args struct{ Cmd, Code string }
				_ = json.Unmarshal([]byte(it.Arguments), &args)
				if line := args.Cmd + args.Code; line != "" {
					calls = append(calls, line)
				}
				if g.said.open != "" && strings.Contains(it.Arguments, `"`+g.said.open+`"`) && i+1 < len(in) && in[i+1].CallID == it.CallID {
					question++
				}
			}
			if _, text, ok := it.Notice(); ok {
				if heard[text]++; it.IsContextOutput() {
					saw("words without their call")
				} else {
					saw("words behind it")
				}
			}
		}
		var want []string
		if g.said.note != "" {
			want = append(want, g.said.note)
			saw("a note")
		}
		if g.said.gone {
			want = append(want, "gone")
			saw("gone")
		}
		if !slices.Equal(notes, want) {
			fail("told of what was started:\n%q\nwant\n%q", notes, want)
		}
		if !slices.Equal(calls, g.said.calls) {
			fail("the calls that started something are\n%q\nwant\n%q", calls, g.said.calls)
		}
		for _, line := range slices.Concat(slices.Collect(maps.Values(g.commands)), slices.Collect(maps.Values(g.scripts))) {
			if by != 0 && by != 1 && by != 3 && by != 4 && slices.Contains(calls, line) == strings.Contains(g.said.note, line) {
				fail("%q goes on, and it is not there once", line)
			}
		}
		if g.said.open != "" && fragment.Last(in, fragment.ConversationSummary) > slices.IndexFunc(in, func(it codexapi.Item) bool {
			return it.IsToolCall() && strings.Contains(it.Arguments, `"`+g.said.open+`"`)
		}) {
			saw("a question after a summary")
		}
		if g.said.open != "" && question != 1 {
			fail("%s waits, and is there %d times", g.said.open, question)
		}
		for _, w := range g.said.words {
			if heard[w] != 1 {
				fail("a script said %s, and it is there %d times", w, heard[w])
			}
		}
		if len(heard) != len(g.said.words) {
			fail("the scripts said %q, and it reads %v", g.said.words, heard)
		}
		if by == 8 {
			g.said.open = ""
		}
		before = in
	}
}
