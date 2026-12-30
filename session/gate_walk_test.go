package session

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// keeps are the models of TestGateWalk, and what each keeps of a tool's output.
var keeps = map[string]excerpt.Limit{
	"tiny":  excerpt.InTokens(1),
	"small": excerpt.InTokens(150),
	"bytes": {Mode: models.Bytes, Limit: 900},
	"big":   excerpt.InTokens(4000),
	"unset": {},
}

// anyResult is what a tool may return: text of every kind, bytes that are none,
// one line, nothing; pictures between; or its own cut of it, with a head, as a
// command's is.
func anyResult(r *rand.Rand, limit excerpt.Limit, picture string) codexapi.Result {
	pieces := []string{"the ", "ok\n", "2031-05-06T07:00:00 ", "\n", "{\"id\": 48213}", "夜里开店", "👨‍👩‍👧", "é", "9f3a", strings.Repeat("a", 90),
		strings.Repeat(" ", 60), "\r", "\x00", "\xff", "\xe5\xa4", "\u2028", "<tag>"}
	some := func() string {
		var b strings.Builder
		for range r.IntN(1 << r.IntN(12)) {
			b.WriteString(pieces[r.IntN(len(pieces))])
		}
		return b.String()
	}
	switch r.IntN(4) {
	case 0:
		var parts []codexapi.ContentPart
		for range 1 + r.IntN(6) {
			if r.IntN(3) == 0 {
				parts = append(parts, codexapi.ImagePart(picture))
			} else {
				parts = append(parts, codexapi.TextPart(some()))
			}
		}
		return codexapi.Result{Parts: parts}
	case 1:
		text, cut := excerpt.Warned(strings.ToValidUTF8(some(), "\uFFFD"), excerpt.Least(r.IntN(3000), limit))
		return codexapi.Result{Text: "Chunk ID: 3f9a1c\nWall time: 0.0147 seconds\nProcess running with session ID 1000\nOriginal token count: 1227250\nOutput:\n" + text, Cut: cut}
	}
	return codexapi.Result{Text: some()}
}

// TestGateWalk goes through sessions at random: tools that return anything, one
// after the other and several at once, on models that keep more or less of it,
// closed and resumed, and made short, in between, or short by themselves (Lesson
// 96). Whatever happens, no result is longer than the model that asked for it
// keeps, none is cut twice, and none has half a character in it; the client is
// told of those that were cut and of no others; and what was sent once is sent the
// same from then on, until the conversation is made short (Lesson 95): then nothing
// of the model's is sent any more, nor of a tool's. And after every turn the file
// has what the session has.
func TestGateWalk(t *testing.T) {
	names := []string{"tiny", "small", "bytes", "big", "unset"}
	picture := images.DataURL("image/png", flat(t, 32, 32))
	calls, cutAt, shorts, bySelf := 0, 0, 0, 0
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(91, seed))
		name, path := "small", ""
		returned, limits, told := map[string]codexapi.Result{}, map[string]excerpt.Limit{}, map[string]bool{}
		line := int64(seed%2) * 2_500 // of every second one: its conversation is made short by itself
		var sent []string             // the items of the last request, as they went out
		for range 1 + r.IntN(4) {     // the session runs, is closed, and goes on
			var replies []modeltest.Reply
			turns := make([][]string, 1+r.IntN(3)) // the calls in each
			short := make([]bool, len(turns))      // which start with the conversation made short
			said := path != ""                     // and there is something of it
			for i := range turns {
				short[i] = said && r.IntN(3) == 0
				said = true
				for range r.IntN(3) {
					var its []codexapi.Item
					for range 1 + r.IntN(3) {
						calls++
						turns[i] = append(turns[i], fmt.Sprint("call_", calls))
						its = append(its, modeltest.Call(fmt.Sprint("call_", calls), "lookup", "{}"))
					}
					replies = append(replies, modeltest.Calls(its...))
				}
				replies = append(replies, modeltest.Answer("好。"))
			}
			m := modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
				if asksToSum(p) {
					return modeltest.Answer("## Task\n查")
				}
				reply := replies[0]
				replies = replies[1:]
				return reply
			})
			cfg := config(m)
			cfg.Engine.ModelName = name
			cfg.Lookup = func(name string) models.Info {
				info := models.Fallback(name)
				info.TruncationPolicy, info.AutoCompactTokenLimit = keeps[name], cmp.Or(line, info.AutoCompactTokenLimit)
				return info
			}
			results := map[string]codexapi.Result{}
			cfg.Engine.RunTool = nil
			cfg.Engine.RunOutput = func(_ context.Context, call codexapi.Item) (codexapi.Result, bool) {
				return results[call.CallID], true
			}
			var s *Session
			if path == "" {
				cfg.Rollout = newRollout(t, t.TempDir(), nil)
				path = cfg.Rollout.Path()
				s = Start(t.Context(), cfg)
			} else {
				s, _ = resume(t, path, cfg)
			}
			var gone []bool // for each time, whether it was made short
			filed := func() {
				if _, saved := fromFile(t, path); saved != now(t, s) {
					t.Fatalf("seed %d: the file has\n%.3000s\nthe session\n%.3000s", seed, saved, now(t, s))
				}
			}
			for i, ids := range turns {
				if short[i] {
					_, done := compactNow(t, s, "")
					if done.Err != nil && !errors.Is(done.Err, ErrNotShorter) {
						t.Fatalf("seed %d: %v", seed, done.Err)
					}
					if gone = append(gone, done.Err == nil); done.Err == nil {
						shorts++
					}
					filed()
				}
				if r.IntN(2) == 0 {
					name = names[r.IntN(len(names))]
					if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: &name}); err != nil {
						t.Fatal(err)
					}
				}
				for _, id := range ids {
					results[id] = anyResult(r, keeps[name], picture)
					returned[id], limits[id] = results[id], keeps[name]
				}
				start, err := s.StartTurn(t.Context(), "接着来")
				if err != nil {
					t.Fatal(err)
				}
				for done := false; !done; {
					switch ev := next(t, s); msg := ev.Msg.(type) {
					case TurnEvent:
						if c, ok := msg.Event.(engine.OutputCut); ok {
							if told[c.CallID] || c.Of <= c.Read {
								t.Fatalf("seed %d: %+v", seed, c)
							}
							told[c.CallID] = true
						}
						if _, ok := msg.Event.(engine.Compacting); ok {
							gone = append(gone, false) // unless it is done
						}
						if _, ok := msg.Event.(engine.Compacted); ok {
							gone[len(gone)-1] = true
							bySelf++
						}
					case TurnComplete:
						if done = ev.ID == start.TurnID; msg.Err != nil {
							t.Fatalf("seed %d: %v", seed, msg.Err)
						}
					}
				}
				filed()
			}
			if err := s.ShutdownAndWait(t.Context()); err != nil {
				t.Fatal(err)
			}
			for _, p := range m.Prompts() {
				input, asked := p.Input, false
				if last := input[len(input)-1]; last.Role == "developer" && strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>") {
					input, asked = input[:len(input)-1], true
				}
				var now []string
				for _, it := range input {
					b, err := json.Marshal(it)
					if err != nil {
						t.Fatal(err)
					}
					now = append(now, string(b))
				}
				for i, was := range sent {
					if i >= len(now) || now[i] != was {
						t.Fatalf("seed %d: item %d was sent as\n%.400s\nand is now\n%.400s", seed, i, was, now[min(i, len(now)-1)])
					}
				}
				if sent = now; asked {
					if gone[0] {
						sent = nil
					}
					gone = gone[1:]
				}
			}
			last := m.Prompts()[len(m.Prompts())-1].Input
			for _, it := range last {
				if !it.IsToolOutput() {
					continue
				}
				text := func(parts []codexapi.ContentPart, s string) string {
					for _, p := range parts {
						s += p.Text
					}
					return s
				}
				was, got, limit := returned[it.CallID], text(it.OutputParts, it.Output), limits[it.CallID]
				all := strings.ToValidUTF8(was.Text, "\uFFFD")
				for _, p := range was.Parts {
					all += strings.ToValidUTF8(p.Text, "\uFFFD")
				}
				if !excerpt.Fits(got, excerpt.Gate(limit)) || !utf8.ValidString(got) {
					t.Fatalf("seed %d: %s, for a model that keeps %v, is %d tokens, %d bytes: %.300q", seed, it.CallID, limit, excerpt.Tokens(got), len(got), got)
				}
				if n := strings.Count(got, " truncated…"); n > 1 || n != strings.Count(got, "Warning: truncated output") {
					t.Fatalf("seed %d: %s is cut %d times: %.300q", seed, it.CallID, n, got)
				}
				if cut := strings.Contains(got, " truncated…"); cut != told[it.CallID] || !cut && got != all {
					t.Fatalf("seed %d: %s, cut %v, the client told %v: %.300q of %.300q", seed, it.CallID, cut, told[it.CallID], got, all)
				}
			}
		}
		cutAt += len(told)
	}
	if t.Logf("%d results, %d cut; made short %d times, and %d by themselves", calls, cutAt, shorts, bySelf); shorts < 10 || bySelf < 10 {
		t.Error("too few to say anything of")
	}
	if cutAt < calls/10 || cutAt > calls*9/10 {
		t.Errorf("%d of %d results were cut: too few, or too many, to say anything", cutAt, calls)
	}
}
