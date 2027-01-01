//go:build unix

package kcodex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/wash"
)

// savedIn is what the model is told of a file: how many bytes are in it, and
// where it is. Group 1 is set if they are the first ones only.
var savedIn = regexp.MustCompile(`(?:All|(Only the start)) of it (?:as it was written )?\([0-9,]+ lines?, ([0-9,]+) bytes\) is in (/\S+/([0-9a-f-]{36})/[0-9]+\.txt)[:,]`)

// strolled is a session of TestWalkOutputs.
type strolled struct {
	turns int
	sent  []string        // the items of its last request
	kin   map[string]bool // itself, and those it goes on from
	names []string        // the files its history may name
}

// TestWalkOutputs goes through sessions at random: commands, tools and scripts
// that return anything, short and long, at once and in turn; closed, resumed,
// forked, rolled back, deleted; now and then their folder cannot be written to,
// or nothing is to be saved.
// After each step:
//
//   - every file a history names is there and has what the tool returned, byte
//     for byte, or as much of it as it was said to have, until the session that
//     saved it is deleted;
//   - there is no file that no history was told of, and none of a session that
//     was deleted;
//   - no file, and no session's files together, are more than they may be;
//   - whatever the model got a part of, it has a file for, or the client a
//     reason, unless nothing is to be saved;
//   - the model finds in the files what is in them, and nothing in those of a
//     session that has nothing to do with its own;
//   - what a command wrote it reads washed, unless that is turned off, and nothing
//     that another tool returned (Lesson 93);
//   - what was sent once is sent the same from then on.
func TestWalkOutputs(t *testing.T) {
	seeds := uint64(12)
	if testing.Short() {
		seeds = 3
	}
	saved, looked, partly, failed, washed := 0, 0, 0, 0, 0
	for seed := range seeds {
		r := rand.New(rand.NewPCG(92, seed))
		home, files := t.TempDir(), t.TempDir()
		outputs := filepath.Join(home, "tool_outputs")
		limits := kcodex.OutputLimits{Output: 120_000 + r.Int64N(100_000), Session: 300_000 + r.Int64N(500_000)}
		root, err := os.OpenRoot(files)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = root.Close() })

		returned := map[string]string{} // by call
		commands := map[string]bool{}   // those of them that a command wrote
		pieces := []string{"the ", "ok\n", "2031-05-06T07:00:00 ", "\n", `{"id": 48213}`, "夜里开店", "👨‍👩‍👧", "é", strings.Repeat("a", 90), "\r\n", "\x1b[32m", "\u2028", "<tag>", "\r", "\r\x1b[K", "\b"}
		some := func(id string, text bool) string {
			var b strings.Builder
			most := []int{200, 20_000, 300_000}[r.IntN(3)]
			for n, at := r.IntN(most), r.IntN(most); b.Len() < n; {
				if b.Len() >= at {
					fmt.Fprintf(&b, "\n%s FAILED\n", id)
					at = most
				}
				b.WriteString(pieces[r.IntN(len(pieces))])
				if r.IntN(300) == 0 {
					b.WriteString(strings.Repeat("\nretry\nrefused", 1+r.IntN(90)))
				}
				if !text && r.IntN(50) == 0 {
					b.WriteString([]string{"\x00", "\xff", "\xe5\xa4"}[r.IntN(3)])
				}
			}
			return b.String()
		}
		type which struct {
			ID string `json:"id"`
		}
		own := tools.New(codexapi.FunctionTool("own", "x", []byte(`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`)),
			func(_ context.Context, w which) (string, error) { return returned[w.ID], nil })

		var next []modeltest.Reply
		var last []codexapi.Item
		m := modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
			last = p.Input
			if len(next) == 0 {
				return modeltest.Answer("好。")
			}
			now := next[0]
			next = next[1:]
			return now
		})
		cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", SessionsDir: filepath.Join(home, "sessions"), OutputsDir: outputs, OutputLimits: limits,
			BypassApprovals: true, Tools: []kcodex.Tool{own, kcodex.ReadFile(root), kcodex.ExecCommand(), kcodex.WriteStdin(), kcodex.CodeMode(), kcodex.CodeModeWait()}}
		cfg.ModelOverrides.ToolOutputTokenLimit = 1000 + r.Int64N(1500)
		cfg.Features = map[string]bool{"shortened_outputs": false} // Lesson 101: what was sent once is not the same then
		a, err := kcodex.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		s := a.Start(t.Context())
		all := map[string]*strolled{s.ID(): {kin: map[string]bool{s.ID(): true}}}
		has := map[string]string{} // by path: what must be in it
		read := map[string]bool{}  // the calls whose results were looked at
		calls, off, asItCame := 0, false, false
		var log []string
		fail := func(format string, args ...any) {
			t.Helper()
			t.Fatalf("seed %d: %s\n%s", seed, fmt.Sprintf(format, args...), strings.Join(log, "\n"))
		}
		opened := func(what string, now *kcodex.Session, err error) {
			t.Helper()
			if err != nil {
				fail("%s: %v", what, err)
			}
			s = now
		}

		turn := func() {
			st := all[s.ID()]
			dir := filepath.Join(outputs, s.ID())
			broken := r.IntN(6) == 0 && os.Getuid() != 0 && os.Chmod(dir, 0o500) == nil
			looks := map[string]string{} // by call: what a look must find
			for range 1 + r.IntN(2) {
				var its []codexapi.Item
				for range 1 + r.IntN(3) {
					calls++
					id := fmt.Sprintf("call_%d", calls)
					switch n := r.IntN(8); {
					case n < 2:
						returned[id], commands[id] = some(id, false), true
						if err := os.WriteFile(filepath.Join(files, id), []byte(returned[id]), 0o600); err != nil {
							t.Fatal(err)
						}
						its = append(its, modeltest.Call(id, "exec_command", fmt.Sprintf(`{"cmd":"cat '%s'","yield_time_ms":30000}`, filepath.Join(files, id))))
					case n < 5:
						returned[id] = some(id, false)
						its = append(its, modeltest.Call(id, "own", `{"id":"`+id+`"}`))
					case n < 6:
						returned[id] = some(id, true)
						its = append(its, modeltest.CustomCall(id, "exec", `text(await tools.own({id: "`+id+`"}))`))
					default: // look into a file: one this history names, or any
						path := ""
						if ps := st.names; len(ps) > 0 && r.IntN(4) > 0 {
							path = ps[r.IntN(len(ps))]
						} else if ps := slices.Sorted(maps.Keys(has)); len(ps) > 0 {
							path = ps[r.IntN(len(ps))]
						} else {
							continue
						}
						of := filepath.Base(filepath.Dir(path))
						mark := regexp.MustCompile(`call_\d+ FAILED\n`).FindString(has[path])
						switch {
						case !st.kin[of]:
							looks[id] = "error: that is an output another session saved"
						case all[of] == nil:
							looks[id] = itsGone
						case mark == "":
							looks[id] = "No line has"
						default:
							looks[id] = ": " + mark
						}
						its = append(its, modeltest.Call(id, "read_file", `{"path":"`+path+`","find":"FAILED"}`))
					}
				}
				if len(its) > 0 {
					next = append(next, modeltest.Calls(its...))
				}
			}
			cuts := map[string]kcodex.OutputCut{}
			if _, err := s.Run(t.Context(), "接着来", func(ev kcodex.Event) {
				if c, ok := ev.(kcodex.OutputCut); ok {
					cuts[c.CallID] = c
				}
			}); err != nil {
				fail("%v", err)
			}
			if broken {
				if err := os.Chmod(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			st.turns++
			var now []string
			for _, it := range last {
				b, err := json.Marshal(it)
				if err != nil {
					t.Fatal(err)
				}
				now = append(now, string(b))
				if !it.IsToolOutput() {
					continue
				}
				text := it.Output
				for _, p := range it.OutputParts {
					text += p.Text
				}
				if want, ok := looks[it.CallID]; ok {
					looked++
					if !strings.Contains(text, want) {
						fail("%s looked for %q, and got %.300q", it.CallID, want, text)
					}
				}
				said := savedIn.FindStringSubmatch(text)
				c, cut := cuts[it.CallID]
				delete(cuts, it.CallID)
				if cut && !off && c.File == "" && c.NotSaved == "" || off && (c.File != "" || c.NotSaved != "") ||
					cut && (c.File != "") != (said != nil) || !cut && said != nil && !slices.Contains(st.names, said[3]) {
					fail("%s: the client is told %+v, the model %q", it.CallID, c, said)
				}
				if raw, ok := returned[it.CallID]; ok && !cut && !read[it.CallID] && !strings.HasPrefix(text, "Script ") {
					want, got := raw, text
					if commands[it.CallID] {
						_, got, _ = strings.Cut(text, "Output:\n")
						if !asItCame {
							want, washed = wash.String(raw), washed+1
							got, _, _ = strings.Cut(got, "\n"+wash.InColor)
						}
					}
					if want = strings.ToValidUTF8(want, "\uFFFD"); strings.TrimSuffix(got, "\n") != strings.TrimSuffix(want, "\n") {
						fail("%s returned %.300q, and the model reads %.300q", it.CallID, want, got)
					}
				}
				read[it.CallID] = true
				if !cut || said == nil {
					if cut && !off {
						failed++
					}
					continue
				}
				whole, n := returned[it.CallID], 0
				_, _ = fmt.Sscan(strings.ReplaceAll(said[2], ",", ""), &n)
				if n > len(whole) || (said[1] == "") != (n == len(whole)) {
					fail("%s returned %d bytes, and %q", it.CallID, len(whole), said[0])
				}
				if saved++; said[1] != "" {
					partly++
				}
				has[said[3]] = whole[:n]
				st.names = append(st.names, said[3])
			}
			if len(cuts) != 0 {
				fail("the client is told of %v, which the model does not have", cuts)
			}
			for i, was := range st.sent {
				if i >= len(now) || now[i] != was {
					fail("item %d was sent as\n%.400s\nand is now\n%.400s", i, was, now[min(i, len(now)-1)])
				}
			}
			st.sent = now
			log = append(log, fmt.Sprintf("a turn of %s, its folder broken: %v", s.ID(), broken))
		}

		check := func() {
			there := 0
			err := filepath.WalkDir(outputs, func(path string, d fs.DirEntry, err error) error {
				if err != nil || path == outputs {
					return err
				}
				if d.IsDir() {
					if all[d.Name()] == nil {
						fail("the folder of %s, which was deleted, is there", d.Name())
					}
					return nil
				}
				there++
				want, ok := has[path]
				b, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if !ok || string(b) != want || int64(len(b)) > limits.Output {
					fail("%s: named: %v, %d bytes, want %d", path, ok, len(b), len(want))
				}
				return nil
			})
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			sums := map[string]int64{}
			for path, b := range has {
				if of := filepath.Base(filepath.Dir(path)); all[of] != nil {
					there--
					sums[of] += int64(len(b))
				}
			}
			if there != 0 {
				fail("%d files too many", there)
			}
			for of, sum := range sums {
				if sum > limits.Session {
					fail("%s saved %d bytes, of %d", of, sum, limits.Session)
				}
			}
		}

		for range 16 {
			ids := slices.Sorted(maps.Keys(all))
			any := ids[r.IntN(len(ids))]
			switch n := r.IntN(12); {
			case n < 6:
				turn()
			case n < 7 && all[any].turns > 0:
				_ = s.Close()
				log = append(log, "resume "+any)
				now, err := a.ResumeID(t.Context(), any)
				opened("resume", now, err)
			case n < 9 && all[s.ID()].turns > 0:
				from := s.ID()
				_ = s.Close()
				p := kcodex.ForkParams{Copy: r.IntN(2) == 0}
				log = append(log, fmt.Sprintf("fork %s %+v", from, p))
				now, err := a.Fork(t.Context(), from, p)
				opened("fork", now, err)
				kin := maps.Clone(all[from].kin)
				kin[s.ID()] = true
				all[s.ID()] = &strolled{turns: all[from].turns, sent: all[from].sent, kin: kin, names: slices.Clone(all[from].names)}
			case n < 10 && all[s.ID()].turns > 1:
				log = append(log, "rollback "+s.ID())
				old := s
				now, err := a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1})
				opened("rollback", now, err)
				_ = old.Close()
				st := all[s.ID()]
				st.turns, st.sent = st.turns-1, nil
			case n < 11 && any != s.ID() && all[any].turns > 0:
				err := a.Delete(any)
				log = append(log, fmt.Sprintf("delete %s: %v", any, err))
				if errors.Is(err, threadstore.ErrReferenced) {
					break
				}
				if err != nil {
					fail("%v", err)
				}
				delete(all, any)
			default: // another process: nothing is left open, and maybe nothing saved
				if all[s.ID()].turns == 0 {
					break
				}
				_ = s.Close()
				off, asItCame = r.IntN(4) == 0, r.IntN(4) == 0
				cfg.Features = map[string]bool{"saved_outputs": !off, "washed_outputs": !asItCame, "shortened_outputs": false}
				if a, err = kcodex.New(cfg); err != nil {
					t.Fatal(err)
				}
				log = append(log, fmt.Sprintf("another process resumes %s, saves nothing: %v", s.ID(), off))
				now, err := a.ResumeID(t.Context(), s.ID())
				opened("another process", now, err)
			}
			check()
		}
		_ = s.Close()
	}
	t.Logf("%d outputs saved, %d of them in part, %d not; %d looks; %d washed", saved, partly, failed, looked, washed)
	if !testing.Short() && (saved < 50 || partly < 5 || failed < 5 || looked < 20 || washed < 10) {
		t.Error("too little happened")
	}
}
