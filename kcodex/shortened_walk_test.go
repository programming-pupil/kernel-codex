//go:build unix

package kcodex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/promptcache"
	"github.com/programming-pupil/kernel-codex/shorten"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// doer does what the user says, a line a request: `page {"of":"3"}`; what is to be called at
// once has " + " between. It sums up when it is asked to, and answers once it is done, or once
// it has a summary.
func doer(n int, p model.Prompt) modeltest.Reply {
	if last := p.Input[len(p.Input)-1]; last.Role == "developer" && len(last.Content) > 0 && strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>") {
		return modeltest.Answer(summary)
	}
	done := 0
	for i, it := range slices.Backward(p.Input) {
		if it.FromModel() && (i == 0 || !p.Input[i-1].FromModel()) {
			done++
		}
		if it.Role != "user" || !userinput.ByUser(it) {
			if len(it.Content) > 0 && strings.HasPrefix(it.Content[0].Text, "<conversation_summary>") {
				break
			}
			continue
		}
		steps := strings.Split(it.Content[0].Text, "\n")
		if done >= len(steps) || steps[done] == "" {
			break
		}
		var calls []codexapi.Item
		for k, c := range strings.Split(steps[done], " + ") {
			name, args, _ := strings.Cut(c, " ")
			calls = append(calls, modeltest.Call(fmt.Sprintf("call_%d_%d", n, k), name, args))
		}
		return modeltest.Calls(calls...)
	}
	return modeltest.Answer("好了。")
}

// TestShortenedWalk goes about at random: tools that return much and little, more than is
// read, pictures, scripts, a command that runs on; one at a time and several; another model,
// a summary, the session resumed, forked, taken back; files deleted, no room for more. For
// each request there is:
//
//   - it starts with the one before, to the byte, unless a summary took its place, or it was
//     told that old results were made short;
//   - then those are short, as many as was said, and nothing else is another; none of them
//     is of the last three replies;
//   - whatever is short names a file, or a picture, that is there; the file has what the
//     model had read, or the whole of that;
//   - each call has its result, once.
func TestShortenedWalk(t *testing.T) {
	var mu sync.Mutex
	saw := map[string]int{}
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(24) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				walkShort(t, seed, func(what string) {
					mu.Lock()
					defer mu.Unlock()
					saw[what]++
				})
			})
		}
	})
	t.Log(saw)
	for _, what := range []string{"paid", "cold", "full", "a page", "a part", "a part whose file was gone", "a picture", "a script", "summary", "resumed", "forked", "taken back", "only a start in the file"} {
		if saw[what] < 3 {
			t.Errorf("%s: %d times: the walks do not get there", what, saw[what])
		}
	}
}

func walkShort(t *testing.T, seed uint64, saw func(string)) {
	r := rand.New(rand.NewPCG(seed, 101))
	home := t.TempDir()
	m := &noting{Model: modeltest.NewFunc(t, doer)}
	much := kcodex.NewTool(kcodex.ToolSpec{Type: "function", Name: "page", Description: "Reads a page.", Parameters: json.RawMessage(`{"type":"object","properties":{"of":{"type":"string"},"n":{"type":"integer"}}}`)},
		func(_ context.Context, a struct {
			Of string
			N  int
		}) (string, error) {
			var b strings.Builder
			for i := range a.N {
				fmt.Fprintf(&b, "%s: line %d of the page\n", a.Of, i)
				if i%97 == 11 {
					fmt.Fprintf(&b, "ERROR %s: 第 %d 行没有\n", a.Of, i)
				}
			}
			return b.String(), nil
		})
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Cwd: home, SessionsDir: filepath.Join(home, "sessions"), OutputsDir: filepath.Join(home, "outputs"),
		BypassApprovals: true, Tools: []kcodex.Tool{much, kcodex.ExecCommand(), kcodex.ViewImage(nil), kcodex.CodeMode()}, ToolMode: kcodex.ToolModeCodeMode}
	cfg.ModelOverrides.ContextWindow = []int64{30_000, 60_000, 250_000}[seed%3]
	cfg.Features = map[string]bool{"async_compaction": false} // Lesson 104: each request is the one after the last, and none is sent beside it
	switch seed % 6 {
	case 4:
		cfg.OutputLimits.Output = 60_000 // the longest have only a start in the file
	case 5:
		cfg.OutputLimits.Session = 90_000
	}
	for i := range 4 {
		if err := os.WriteFile(filepath.Join(home, fmt.Sprintf("%d.png", i)), noise(t, 60+i, 60), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	closedAtEnd(t, a)
	s, err := a.StartWith(t.Context(), kcodex.StartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var log []string
	fail := func(format string, args ...any) {
		t.Helper()
		t.Fatalf("seed %d: %s\n%s", seed, fmt.Sprintf(format, args...), strings.Join(log, "\n"))
	}
	said := map[string]string{} // what each call returned, as the model read it first
	deleted := map[string]bool{}
	var before []codexapi.Item // the last request; nil: a summary took its place since
	var past [][]codexapi.Item // before each turn

	// check looks at a request, and at what was told since the one before.
	check := func(is []codexapi.Item, told []kcodex.Shortened) {
		t.Helper()
		if err := modeltest.PairingError(is); err != nil {
			fail("%v", err)
		}
		want := 0
		for _, ev := range told {
			want += ev.Outputs
			saw(string(ev.Why))
		}
		changed := 0
		before, is := read(before), read(is)
		for i, was := range before {
			if i >= len(is) {
				fail("the request has %d items, the one before has %d", len(is), len(before))
			}
			if promptcache.SameItem(was, is[i]) {
				continue
			}
			changed++
			since := 0
			for j := i + 1; j < len(is); j++ {
				if is[j].FromModel() && !is[j-1].FromModel() {
					since++
				}
			}
			if !was.IsToolOutput() || shorten.Done(was.Result().String()) || is[i].CallID != was.CallID || is[i].Type != was.Type || !shorten.Done(is[i].Output) || since < shorten.Recent {
				fail("item %d, %d replies ago, was %.400s, and is %.400s", i, since, describeItem(was), describeItem(is[i]))
			}
		}
		if before != nil && changed != want {
			fail("%d results are another, and it was told of %+v", changed, told)
		}
		for _, it := range is {
			if !it.IsToolOutput() {
				continue
			}
			text := it.Result().String()
			if _, _, notice := it.Notice(); notice {
				if shorten.Done(text) {
					fail("what a script said is short: %q", text)
				}
				continue
			}
			if !shorten.Done(text) {
				if was, ok := said[it.CallID]; ok && was != text {
					fail("%s is another: …%q, and was …%q", it.CallID, text[max(len(text)-300, 0):], was[max(len(was)-300, 0):])
				}
				said[it.CallID] = text
				if names := spill.Notes(text); len(told) > 0 && len(names) > 0 && names[len(names)-1].Start {
					saw("only a start in the file")
				}
				continue
			}
			if path := shorten.PictureIn(text); path != "" {
				saw("a picture")
				if _, err := os.Stat(filepath.Join(home, path)); err != nil {
					fail("%v", err)
				}
				continue
			}
			names := spill.Notes(text)
			if len(names) == 0 {
				fail("%s names no file: %q", it.CallID, text)
			}
			path := names[len(names)-1].Path
			if deleted[path] {
				continue
			}
			b, err := os.ReadFile(path)
			if err != nil {
				fail("%s: %v", it.CallID, err)
			}
			was := said[it.CallID]
			switch cut := spill.Notes(was); {
			case strings.Contains(text, "of which you had a part"):
				saw("a part")
				if len(cut) == 0 || cut[len(cut)-1].Path != path || len(b) < 40_000 {
					fail("%s: %d bytes in the file for %q, was …%q", it.CallID, len(b), text, was[max(len(was)-300, 0):])
				}
			case len(b) < 500 || !strings.HasPrefix(was[max(strings.Index(was, "Output:\n")+8, 0):], string(b[:len(b)-2])) && !strings.HasPrefix(was, string(b[:len(b)-2])):
				fail("%s: the file has %.200q, and the model had read %.200q", it.CallID, b, was)
			case len(cut) > 0:
				saw("a part whose file was gone")
			case strings.HasPrefix(text, "Script "):
				saw("a script")
			default:
				saw("a page")
			}
		}
	}

	// does has the session do something, and checks every request of it.
	does := func(do func(func(kcodex.Event)) error) error {
		sent := len(m.all())
		var told []kcodex.Shortened
		var evs []kcodex.Event
		cut := false
		err := do(func(ev kcodex.Event) { evs = append(evs, ev) })
		all := m.all() // a request is told of before it goes out
		for _, ev := range evs {
			switch ev := ev.(type) {
			case kcodex.Shortened:
				told = append(told, ev)
			case kcodex.SummaryCut:
				cut = true
			case kcodex.Compacted:
				saw("summary")
				before, cut = nil, false
			case kcodex.RequestSent:
				if sent == len(all) {
					fail("told of a request that did not go out: %v", err)
				}
				is := all[sent]
				sent++
				if !cut { // else it is another, for once (Lesson 97)
					check(is, told)
				}
				before, told = is, nil
			}
		}
		if len(told) > 0 {
			fail("told of %+v, and nothing was sent", told)
		}
		return err
	}

	n := 0
	call := func() string {
		n++
		switch by := r.IntN(12); {
		case by < 5:
			return fmt.Sprintf(`page {"of":"p%d","n":%d}`, n, 20+r.IntN(300))
		case by == 5:
			return fmt.Sprintf(`page {"of":"p%d","n":2}`, n)
		case by == 6:
			return fmt.Sprintf(`page {"of":"p%d","n":9000}`, n)
		case by == 7:
			return fmt.Sprintf(`exec_command {"cmd":"i=0; while [ $i -lt %d ]; do i=$((i+1)); echo \"$i: test_%d failed\"; done; exit %d"}`, 50+r.IntN(200), n, n%2)
		case by == 8 || by == 9:
			return fmt.Sprintf(`view_image {"path":"%d.png"}`, r.IntN(4))
		case by == 10:
			return fmt.Sprintf(`exec {"code":"notify(\"half of %d\"); text(await tools.page({of: \"s%d\", n: %d}));"}`, n, n, 20+r.IntN(300))
		}
		return fmt.Sprintf(`exec_command {"cmd":"echo %d is up; exec sleep 30","yield_time_ms":250}`, n)
	}
	for step := range 14 {
		switch by := r.IntN(13); {
		case by < 7:
			var lines []string
			for range r.IntN(9) {
				line := call()
				for r.IntN(4) == 0 {
					line += " + " + call()
				}
				lines = append(lines, line)
			}
			log = append(log, fmt.Sprintf("%d: %q", step, lines))
			past = append(past, before)
			if err := does(func(hear func(kcodex.Event)) error {
				_, err := s.Run(t.Context(), strings.Join(append(lines, ""), "\n"), hear)
				return err
			}); err != nil {
				fail("%v", err)
			}
		case by == 7 || by == 12:
			to := []string{"gpt-6-luna", "gpt-6.2-sol"}[r.IntN(2)]
			log = append(log, fmt.Sprintf("%d: the model is %s", step, to))
			if _, err := s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: kcodex.Value(to)}); err != nil {
				fail("%v", err)
			}
		case by == 8:
			log = append(log, fmt.Sprintf("%d: made short", step))
			was := before
			err := does(func(hear func(kcodex.Event)) error { _, err := s.Compact(t.Context(), "", hear); return err })
			if err != nil {
				if before = was; !errors.Is(err, kcodex.ErrNotShorter) && !errors.Is(err, kcodex.ErrNothingToCompact) {
					fail("%v", err)
				}
			}
			past = append(past, was) // it was a turn, whatever came of it
		case by == 9:
			files, _ := filepath.Glob(filepath.Join(cfg.OutputsDir, "*", "*.txt"))
			if len(files) == 0 {
				continue
			}
			path := files[r.IntN(len(files))]
			log = append(log, fmt.Sprintf("%d: %s is deleted", step, filepath.Base(path)))
			deleted[path] = true
			if err := os.Remove(path); err != nil {
				fail("%v", err)
			}
		case by == 10 && len(past) > 0: // before that there is no file
			next, what := a.ResumeID, "resumed"
			if r.IntN(2) == 0 {
				what = "forked"
				next = func(ctx context.Context, id string) (*kcodex.Session, error) {
					return a.Fork(ctx, id, kcodex.ForkParams{})
				}
			}
			log = append(log, fmt.Sprintf("%d: %s", step, what))
			saw(what)
			if err := s.Close(); err != nil {
				fail("%v", err)
			}
			if s, err = next(t.Context(), s.ID()); err != nil {
				fail("%v", err)
			}
		case len(past) > 1:
			log = append(log, fmt.Sprintf("%d: taken back", step))
			saw("taken back")
			before, past = past[len(past)-1], past[:len(past)-1]
			if s, err = a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1}); err != nil {
				fail("%v", err)
			}
		}
	}
}

// read is items as every model reads them: one of those here is told in the conversation how
// hard to think, and which tools there are, the other is not.
func read(items []codexapi.Item) []codexapi.Item {
	return slices.DeleteFunc(slices.Clone(items), func(it codexapi.Item) bool { return it.Type == "configuration_update" || it.Type == "additional_tools" })
}

func describeItem(it codexapi.Item) string {
	b, _ := json.Marshal(it)
	return string(b)
}
