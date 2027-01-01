package kcodex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 113; and 115, with rules for commands.

// ruleReader makes of a conversation what the model would: what comes of a command, by the
// last it was told. It knows the words, and nothing of how they come to be there.
type ruleReader struct {
	heard  bool // it was told something that holds
	asks   bool // the user is asked about what is not in the list
	all    bool // everything runs
	listed map[string]bool
	// By what the rules say, as it was told: the words a command begins with.
	free, each, never []string
}

// ruledBy are the words told behind before.
func ruledBy(text, before string) (words []string) {
	_, rest, ok := strings.Cut(text, before)
	for ok {
		var w string
		d := json.NewDecoder(strings.NewReader(rest))
		if d.Decode(&w) != nil {
			break
		}
		words = append(words, w)
		rest, ok = strings.CutPrefix(rest[d.InputOffset():], ", ")
	}
	return words
}

func readRules(input []codexapi.Item) (r ruleReader) {
	r.all, r.listed = true, map[string]bool{} // told nothing, it takes it that what it calls runs
	for _, it := range input {
		if k, ok := fragment.KindOf(it); !ok || k != fragment.Permissions {
			continue
		}
		text := it.Content[0].Text
		if !strings.Contains(text, "has agreed to this too") {
			r = ruleReader{heard: true, listed: map[string]bool{}, all: strings.Contains(text, "Every call runs at once now"), asks: strings.Contains(text, "says yes or no")}
			if strings.Contains(text, "may not hold any more") {
				r.heard = false
			}
			r.all = r.all || strings.Contains(text, "Every call runs at once, and nobody is asked.")
			r.free, r.never = ruledBy(text, "with nobody asked, runs "), ruledBy(text, "whoever asks for it, is ")
			r.each = append(ruledBy(text, "The user is asked each time about "), ruledBy(text, "has to be asked each time about ")...)
		}
		for _, line := range strings.Split(text, "\n- ")[1:] {
			var cmd string
			_ = json.NewDecoder(strings.NewReader(line)).Decode(&cmd)
			r.listed[cmd] = true
		}
	}
	return r
}

// expects is what comes of cmd, by what was read.
func (r ruleReader) expects(cmd string) string {
	begins := func(with []string) bool {
		return slices.ContainsFunc(with, func(w string) bool { return strings.HasPrefix(cmd+" ", w+" ") })
	}
	switch {
	case begins(r.never), begins(r.each) && !r.asks:
		return "refused"
	case begins(r.each):
		return "asked"
	case begins(r.free):
		return "runs"
	case r.all, r.listed[cmd]:
		return "runs"
	case r.asks:
		return "asked"
	}
	return "refused"
}

// TestPermissionsWalk goes through sessions at random: the model runs commands, the user
// says yes, no, or yes from now on; the policy changes, and the model, with what it goes
// by; the conversation is made short; the session is resumed, forked, taken back a turn,
// by a program that asks, one in which nobody is there, one where every call runs, and one
// that tells the model nothing. Each time the model calls, it has read, in the request
// that it answers, what comes of that call: and that comes of it. What it reads is the
// last it was told, and stands after the instructions it goes by.
func TestPermissionsWalk(t *testing.T) {
	var mu sync.Mutex
	saw := map[string]int{}
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(80) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					walkPermissions(t, seed, func(what string) {
						mu.Lock()
						defer mu.Unlock()
						saw[what]++
					})
				})
			})
		}
	})
	t.Log(saw)
	for _, what := range []string{"asked", "runs", "refused", "runs: in the list", "runs: in the list, where nobody is asked", "asked: agreed to before the session was opened again", "told only what is new", "told nothing", "told that it is not told",
		"other instructions", "made short", "resumed", "forked", "taken back",
		"a rule: runs", "a rule: asked", "a rule: refused", "a rule, and every other call runs: refused"} {
		if saw[what] < 10 {
			t.Errorf("%s: %d times: the walks do not get there", what, saw[what])
		}
	}
}

func walkPermissions(t *testing.T, seed uint64, saw func(string)) {
	r := rand.New(rand.NewPCG(seed, 113))
	var mu sync.Mutex
	var log []string
	expect := map[string]string{} // by call: what the model read
	came := map[string]string{}   // by call: what came of it
	of := map[string]string{}     // by call: the command
	once := map[string]bool{}     // commands agreed to from now on, in any session
	hushed := false               // the program tells the model nothing
	fail := func(format string, args ...any) {
		t.Errorf("seed %d: "+format+"\n%s", append(append([]any{seed}, args...), strings.Join(log, "\n"))...)
	}
	left, calls := 0, 0
	words := []string{"make test", "make lint", "sh 'a b.sh'\necho \"<好>\"", "make test | tail -5", "git add a", "git push", "gh pr"} // the rules are for the last three
	m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		if last := p.Input[len(p.Input)-1]; last.Role == "developer" && len(last.Content) > 0 && strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>") {
			return modeltest.Answer(summary)
		}
		mu.Lock()
		defer mu.Unlock()
		now := readRules(p.Input)
		at := fragment.Last(p.Input, fragment.Permissions)
		if i := fragment.Last(p.Input, fragment.ModelInstructions); i >= 0 {
			saw("other instructions")
			if i > at && (now.heard && !now.all) {
				fail("the instructions are item %d, and what runs was said in %d", i, at)
			}
		}
		if at >= 0 && strings.Contains(p.Input[at].Content[0].Text, "agreed to this too") {
			saw("told only what is new")
		}
		if left == 0 {
			return modeltest.Answer("好。")
		}
		left--
		calls++
		id, cmd := fmt.Sprintf("c%d", calls), words[r.IntN(len(words))]
		of[id] = cmd
		if expect[id] = now.expects(cmd); hushed {
			expect[id] = "?"
			if at >= 0 && now.heard {
				fail("nothing is to be told, and the last was %s", p.Input[at].Content[0].Text)
			}
			saw(map[bool]string{true: "told that it is not told", false: "told nothing"}[at >= 0])
		}
		if len(now.free)+len(now.each)+len(now.never) > 0 && slices.Contains(words[4:], cmd) && expect[id] != "?" {
			saw("a rule: " + expect[id])
			if now.all && expect[id] == "refused" {
				saw("a rule, and every other call runs: refused")
			}
		}
		if now.listed[cmd] && expect[id] == "runs" && !now.all {
			saw("runs: in the list")
			if !now.asks {
				saw("runs: in the list, where nobody is asked")
			}
		}
		if expect[id] == "asked" && once[cmd] {
			saw("asked: agreed to before the session was opened again")
		}
		log = append(log, fmt.Sprintf("%s calls %q, and expects: %s", id, cmd, expect[id]))
		args, _ := json.Marshal(map[string]string{"cmd": cmd})
		return modeltest.Calls(modeltest.Call(id, "exec_command", string(args)))
	})
	approve := func(_ context.Context, q kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
		mu.Lock()
		defer mu.Unlock()
		came[q.CallID] = "asked"
		d := []kcodex.ApprovalDecision{kcodex.Approved, kcodex.Denied, kcodex.ApprovedForSession, kcodex.ApprovedForSession}[r.IntN(4)]
		log = append(log, fmt.Sprintf("%s: the user says %s", q.CallID, d))
		once[q.Text] = once[q.Text] || d == kcodex.ApprovedForSession
		return kcodex.ApprovalAnswer{Decision: d}, nil
	}
	ran := func(id string) {
		mu.Lock()
		defer mu.Unlock()
		if came[id] == "" {
			came[id] = "runs"
		}
	}
	st, err := threadstore.NewLocal(t.TempDir(), threadstore.LocalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	catalog := models.BundledCatalog()
	for i := range catalog.Models {
		own := "你是 " + catalog.Models[i].Slug + "。"
		catalog.Models[i].ModelMessages.InstructionsTemplate = &own
	}
	ruled := func(add, push, pr string) *execpolicy.Policy {
		p, err := execpolicy.Read("shop.rules", fmt.Sprintf("prefix_rule([\"git\", \"add\"], %q)\nprefix_rule([\"git\", \"push\"], %q)\nprefix_rule([\"gh\"], %q)\n", add, push, pr))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	programs := map[string]func(*kcodex.Config){
		"asks":    func(c *kcodex.Config) { c.Approve = approve },
		"nobody":  func(*kcodex.Config) {},
		"all run": func(c *kcodex.Config) { c.BypassApprovals = true },
		"hushed":  func(c *kcodex.Config) { c.Approve, c.NoPermissionsInstructions = approve, true },

		// Lesson 115: what a rule says in one program, it need not say in the next.
		"asks, with rules":    func(c *kcodex.Config) { c.Approve, c.Rules = approve, ruled("allow", "forbidden", "prompt") },
		"asks, with others":   func(c *kcodex.Config) { c.Approve, c.Rules = approve, ruled("forbidden", "prompt", "allow") },
		"nobody, with rules":  func(c *kcodex.Config) { c.Rules = ruled("allow", "forbidden", "prompt") },
		"all run, with rules": func(c *kcodex.Config) { c.BypassApprovals, c.Rules = true, ruled("allow", "forbidden", "prompt") },
	}
	agents := map[string]*kcodex.Agent{}
	for name, change := range programs {
		cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Catalog: &catalog, ModelInstructions: true, Store: st, Tools: []kcodex.Tool{shell{ran}}}
		change(&cfg)
		if agents[name], err = kcodex.New(cfg); err != nil {
			t.Fatal(err)
		}
	}
	pick := func() *kcodex.Agent {
		name := []string{"asks", "asks", "asks", "asks", "nobody", "all run", "hushed", "asks, with rules", "asks, with others", "nobody, with rules", "all run, with rules"}[r.IntN(11)]
		mu.Lock()
		defer mu.Unlock()
		log, hushed = append(log, "the program: "+name), name == "hushed"
		return agents[name]
	}
	s := pick().Start(t.Context())
	defer func() { _ = s.Close() }()
	reopen := func(next *kcodex.Session, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("seed %d: %v\n%s", seed, err, strings.Join(log, "\n"))
		}
		s = next
	}
	noted := func(what string) {
		mu.Lock()
		defer mu.Unlock()
		log = append(log, "the session is "+what)
		saw(what)
	}
	for step := range 16 {
		switch by := r.IntN(10); {
		case step == 0 || by < 6:
			policy := []string{kcodex.ApprovalOnRequest, kcodex.ApprovalUntrusted, kcodex.ApprovalNever}[r.IntN(3)]
			name := []string{"gpt-6-luna", "gpt-6-luna", "gpt-5.5"}[r.IntN(3)]
			mu.Lock()
			left = 1 + r.IntN(4)
			log = append(log, fmt.Sprintf("a turn: %s, %s", policy, name))
			mu.Unlock()
			if _, err := s.RunWith(t.Context(), fmt.Sprintf("第 %d 步", step), kcodex.SettingsUpdate{Approval: &policy, Model: &name}, nil); err != nil {
				t.Fatalf("seed %d: %v\n%s", seed, err, strings.Join(log, "\n"))
			}
		case by == 6:
			if _, err := s.Compact(t.Context(), "", nil); err == nil {
				noted("made short")
			}
		case by == 7:
			_ = s.Close()
			reopen(pick().ResumeID(t.Context(), s.ID()))
			noted("resumed")
		case by == 8:
			_ = s.Close()
			reopen(pick().Fork(t.Context(), s.ID(), kcodex.ForkParams{Copy: r.IntN(2) == 0}))
			noted("forked")
		default:
			_ = s.Close()
			a := pick()
			next, err := a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1 + r.IntN(2)})
			if errors.Is(err, threadstore.ErrTooFewTurns) {
				next, err = a.ResumeID(t.Context(), s.ID())
			} else {
				noted("taken back")
			}
			reopen(next, err)
		}
		synctest.Wait()
		mu.Lock()
		for _, id := range slices.Sorted(maps.Keys(expect)) {
			got := came[id]
			if got == "" {
				got = "refused"
			}
			if want := expect[id]; want != "?" {
				if saw(want); got != want {
					fail("%s, %q: the model read that it is %s, and it was %s", id, of[id], want, got)
				}
			}
			delete(expect, id)
		}
		mu.Unlock()
		if t.Failed() {
			return
		}
	}
}
