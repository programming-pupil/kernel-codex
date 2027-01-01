package kcodex_test

import (
	"cmp"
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
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 110.

// desk is where the user sits, and what TestApprovalWalk knows of what they said.
// The tools ask it before they do anything: did they say yes to this?
type desk struct {
	mu     sync.Mutex
	r      *rand.Rand
	script string // the file that "sh fix.sh" runs

	open     []context.Context   // of the questions on the screen
	stopped  bool                // no turn runs, or it was told to stop: only what a script does may be asked about
	never    bool                // the policy of the turn
	yes      map[string]string   // by call: what the user said yes to, sign
	good     map[string]bool     // by sign: what they said yes to for the session
	kept     execpolicy.Policy   // what they said yes to from now on, and it is written down: Lesson 116
	no       map[string]bool     // by call
	ran      map[string]bool     // by call: that somebody had to agree to
	free     map[string]bool     // by call: that nobody had to
	went     map[string][]string // by call: what came of it
	wrong    []string
	log      []string
	began    time.Time
	question map[string]int // by call: how often it was asked about
	counted  func(string)
}

func (d *desk) noted(format string, args ...any) {
	d.log = append(d.log, fmt.Sprintf("%v ", time.Since(d.began).Round(time.Second))+fmt.Sprintf(format, args...))
}

// saw counts it, for the test to know that the walks get there, and notes it.
func (d *desk) saw(what string) {
	d.counted(what)
	d.noted("(%s)", what)
}

func (d *desk) fail(format string, args ...any) {
	d.wrong = append(d.wrong, fmt.Sprintf(format, args...))
	d.noted("WRONG: "+format, args...)
}

// sign is what somebody says yes to: the words, and what is in the file they name.
func (d *desk) sign(tool, text string) string {
	text = strings.TrimSpace(text)
	if strings.Contains(text, "fix.sh") {
		b, _ := os.ReadFile(d.script)
		text += " = " + string(b)
	}
	return tool + ": " + text
}

// Rules and Keep are remember.Keeper: a file that cannot be written one time in four.
func (d *desk) Rules() *execpolicy.Policy {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.kept.Clone()
}

func (d *desk) Keep(words [][]string, from remember.From) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.r.IntN(4) == 0 {
		d.saw("could not be kept")
		return "", errors.New("the disk is full")
	}
	for _, w := range words {
		d.noted("%s: kept %q", from.Call, w)
		d.kept.Rules = append(d.kept.Rules, remember.Rule(w))
	}
	return "a drawer", nil
}

// approve is the user: they think for up to three minutes, and there are two. (Never
// for two, to the second: which of the two comes first then is anybody's guess.)
func (d *desk) approve(ctx context.Context, r kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.noted("asked about %s of turn %s: %s", r.CallID, r.TurnID, r.Text)
	for _, o := range d.open { // one that is over, and has yet to hear of it, is none
		if o.Err() == nil {
			d.fail("two questions at once")
		}
	}
	d.open = append(d.open, ctx)
	defer func() { d.open = slices.DeleteFunc(d.open, func(o context.Context) bool { return o == ctx }) }()
	if d.stopped && r.Script == "" {
		d.fail("asked when the turn was stopped")
	}
	if d.never && r.Script == "" {
		d.fail("asked, and the policy is never")
	}
	if r.Tool == "look" {
		d.fail("asked about what is free")
	}
	if d.good[d.sign(r.Tool, r.Text)] && !r.Once {
		d.fail("asked again about %s", r.Text)
	}
	if !r.Once && d.kept.Allow(strings.Fields(r.Text)) != nil {
		d.fail("asked about %s, and from now on is from now on", r.Text)
	}
	if d.question[r.CallID]++; d.question[r.CallID] > 1 {
		d.saw("asked anew about the same call")
	}
	if len(r.Changed) > 0 {
		d.saw("told that the file is another")
	}
	if r.Script != "" {
		d.saw("a script's call")
	}
	what, thinks := d.r.IntN(13), []time.Duration{0, 30 * time.Second, time.Minute, 3 * time.Minute}[d.r.IntN(4)]
	seen := d.sign(r.Tool, r.Text)
	d.mu.Unlock()
	if what == 0 {
		<-ctx.Done()
	} else {
		select {
		case <-ctx.Done():
		case <-time.After(thinks):
		}
	}
	d.mu.Lock()
	yes := kcodex.ApprovalAnswer{Decision: kcodex.Approved}
	switch {
	case ctx.Err() != nil:
		d.saw("too late: " + ctx.Err().Error())
		return yes, nil // to nobody
	case what == 1:
		d.no[r.CallID] = true
		return kcodex.ApprovalAnswer{}, errors.New("the window is gone")
	case what == 2:
		d.no[r.CallID] = true
		return kcodex.ApprovalAnswer{Decision: "maybe"}, nil
	case what == 3:
		d.no[r.CallID], d.stopped = true, d.stopped || r.Script == ""
		d.noted("no, and stop")
		return kcodex.ApprovalAnswer{Decision: kcodex.Abort}, nil
	case what <= 6:
		d.no[r.CallID] = true
		d.noted("no")
		return kcodex.ApprovalAnswer{Decision: kcodex.Denied, Note: "别这样"}, nil
	case what <= 8 && !r.Once:
		// What the user read is what they agree to; the file may be another by now.
		d.good[seen], d.yes[r.CallID] = true, seen
		d.noted("yes to %s, from now on", r.CallID)
		return kcodex.ApprovalAnswer{Decision: kcodex.ApprovedForSession}, nil
	}
	d.yes[r.CallID] = seen
	if what == 12 && len(r.Keep) > 0 {
		d.noted("yes to what begins as %s", r.CallID)
		return kcodex.ApprovalAnswer{Decision: kcodex.ApprovedFromNowOn}, nil
	}
	d.noted("yes to %s", r.CallID)
	return yes, nil
}

// minutes has a yes from now on be for whatever takes as long.
var minutes, _ = remember.Parse("0 | | a |\n1 | | b |\n2 | | c |")

// deskTool does nothing, for as many minutes as its first word says, and says so if
// it was not to.
type deskTool struct {
	name string
	need approval.Need
	once bool
	d    *desk
}

func (k deskTool) Spec() codexapi.Tool {
	return codexapi.FunctionTool(k.name, "", json.RawMessage(`{"type":"object","properties":{"cmd":{"type":"string"}},"required":["cmd"],"additionalProperties":false}`))
}

func (k deskTool) command(c tools.Call) string {
	var args struct{ Cmd string }
	_ = json.Unmarshal([]byte(c.Arguments), &args)
	return args.Cmd
}

func (k deskTool) Approval(_ context.Context, c tools.Call) approval.Request {
	cmd := k.command(c)
	runs, unclear := approval.Programs(filepath.Dir(k.d.script), strings.TrimLeft(cmd, "0123456789 "))
	var keep []remember.Offer // what begins with the same minutes, whatever it is
	if words := strings.Fields(cmd); k.need == approval.Must && !k.once {
		if h, ok := minutes.Allowed(k.d.Rules(), words, cmd); ok {
			return approval.Request{Need: approval.Free, Kind: approval.Command, Text: cmd, Dir: filepath.Dir(k.d.script), Rules: []execpolicy.Hit{h}}
		}
		if cut, why := minutes.Cut(words); why == "" {
			keep = []remember.Offer{{Words: cut.Words}}
		}
	}
	return approval.Request{Keep: keep, Need: k.need, Kind: approval.Command, Text: cmd, Dir: filepath.Dir(k.d.script), Once: k.once, Runs: runs, Unclear: unclear}
}

func (k deskTool) Handle(ctx context.Context, c tools.Call) (string, error) {
	d, cmd := k.d, k.command(c)
	d.mu.Lock()
	if k.need == approval.Free {
		d.free[c.ID] = true
	} else {
		d.ran[c.ID] = true
	}
	d.noted("%s runs", c.ID)
	is := d.sign(k.name, cmd)
	switch {
	case k.need == approval.Free:
	case d.yes[c.ID] == is:
		d.saw("ran: yes")
	case d.good[is] && !k.once:
		d.saw("ran: yes from now on")
	case d.kept.Allow(strings.Fields(cmd)) != nil && !k.once:
		d.saw("ran: kept")
	default:
		d.fail("%s ran, %q, and nobody had said yes to it: %q", c.ID, is, d.yes[c.ID])
	}
	d.mu.Unlock()
	var minutes int
	_, _ = fmt.Sscan(cmd, &minutes)
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(time.Duration(minutes) * time.Minute):
		return "ran " + cmd, nil
	}
}

// TestApprovalWalk goes through sessions at random. The model calls tools, one after
// the other and side by side, and from scripts that run on when their turn is over; the
// user says yes, yes from now on, and to what begins so, which cannot be written down now and
// then, no, no and stop, too late, or nothing; the window
// they are asked in breaks, or says what is no answer; the file a command runs is written
// anew before they are asked, while they think, and after; the turn is interrupted, or
// suspended and gone on with; the policy changes; the conversation is made short; the
// session is closed and resumed, forked, taken back a turn. Whatever happens:
//
//   - nothing runs that nobody said yes to, to that call, or to the same from now on in
//     this very session, with the file as it was when they read it, or to what begins so, in
//     any session, if that was written down;
//   - what they said no to never runs, and the model reads that it did not;
//   - they are asked one thing at a time, nothing twice that they said yes to from now on,
//     nothing under the policy never, and nothing once the turn is stopped;
//   - the session's file says of each call that ran who said yes, and of no other.
func TestApprovalWalk(t *testing.T) {
	var mu sync.Mutex
	saw := map[string]int{}
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(60) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					walkApprovals(t, seed, func(what string) {
						mu.Lock()
						defer mu.Unlock()
						saw[what]++
					})
				})
			})
		}
	})
	t.Log(saw)
	for _, what := range []string{"ran: yes", "ran: yes from now on", "ran: kept", "could not be kept", "did not run: denied by user", "did not run: abort by user", "did not run: denied by timeout", "did not run: denied by nobody",
		"did not run: denied by policy", "did not run: abort by stop", "stopped by the user's no", "too late: context canceled", "too late: context deadline exceeded", "asked anew about the same call",
		"told that the file is another", "a script's call", "interrupted", "suspended", "gone on with", "resumed", "forked", "taken back", "made short"} {
		if saw[what] < 5 {
			t.Errorf("%s: %d times: the walks do not get there", what, saw[what])
		}
	}
}

func walkApprovals(t *testing.T, seed uint64, counted func(string)) {
	r := rand.New(rand.NewPCG(seed, 110))
	home := t.TempDir()
	d := &desk{r: rand.New(rand.NewPCG(seed, 1)), script: filepath.Join(home, "fix.sh"), counted: counted, began: time.Now(), stopped: true,
		yes: map[string]string{}, good: map[string]bool{}, no: map[string]bool{}, ran: map[string]bool{}, free: map[string]bool{}, went: map[string][]string{}, question: map[string]int{}}
	version := 0
	rewrite := func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		version++
		d.noted("fix.sh is version %d", version)
		if err := os.WriteFile(d.script, fmt.Appendf(nil, "echo %d\n", version), 0o644); err != nil {
			t.Error(err)
		}
	}
	rewrite()
	saw := func(what string) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.saw(what)
	}

	var rounds [][]codexapi.Item // what the model says next
	m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		if last := p.Input[len(p.Input)-1]; last.Role == "developer" && len(last.Content) > 0 && strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>") {
			return modeltest.Answer(summary)
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if len(rounds) == 0 {
			return modeltest.Answer(wordy)
		}
		reply := rounds[0]
		rounds = rounds[1:]
		return modeltest.Calls(reply...)
	})
	calls := 0
	words := []string{"0 a", "1 b", "2 c", " 0 a ", "0 sh fix.sh", "1 sh fix.sh"}
	plan := func() (rs [][]codexapi.Item) {
		for range 1 + r.IntN(3) {
			var its []codexapi.Item
			for range 1 + r.IntN(3) {
				calls++
				id := fmt.Sprintf("c%d", calls)
				tool := []string{"run", "run", "side", "side", "look", "pay"}[r.IntN(6)]
				if r.IntN(5) == 0 {
					code := ""
					for range 1 + r.IntN(3) {
						code += fmt.Sprintf("try { await tools.%s({cmd: %q}) } catch (e) {}; ", tool, words[r.IntN(len(words))])
					}
					its = append(its, codexapi.Item{Type: "custom_tool_call", CallID: id, Name: "exec", Input: code})
					continue
				}
				args, _ := json.Marshal(map[string]string{"cmd": words[r.IntN(len(words))]})
				its = append(its, modeltest.Call(id, tool, string(args)))
			}
			rs = append(rs, its)
		}
		return rs
	}
	st, err := threadstore.NewLocal(filepath.Join(home, "sessions"), threadstore.LocalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := kcodex.Config{Model: m, ModelName: "fake", Store: st, ToolMode: kcodex.ToolModeCodeMode, Approve: d.approve, ApprovalTimeout: 2 * time.Minute, Remember: d, Rememberable: minutes,
		Tools: []kcodex.Tool{deskTool{"run", approval.Must, false, d}, kcodex.Parallel(deskTool{"side", approval.Must, false, d}), kcodex.Parallel(deskTool{"look", approval.Free, false, d}),
			deskTool{"pay", approval.Must, true, d}, kcodex.CodeMode(), kcodex.CodeModeWait()}}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer func() { _ = s.Close() }()
	on := func(ev kcodex.Event) {
		d.mu.Lock()
		defer d.mu.Unlock()
		switch ev := ev.(type) {
		case kcodex.ApprovalResolved:
			d.went[ev.CallID] = append(d.went[ev.CallID], fmt.Sprintf("%s by %s", ev.Decision, ev.By))
			d.noted("%s: %s by %s", ev.CallID, ev.Decision, ev.By)
		case kcodex.ToolRefused:
			went := d.went[ev.Call.CallID]
			if len(went) == 0 && !ev.Stopped {
				d.fail("%s was refused by nobody", ev.Call.CallID)
			}
			if len(went) > 0 {
				d.saw("did not run: " + went[len(went)-1])
			}
			if ev.Output == "" || strings.HasPrefix(ev.Output, "ran") {
				d.fail("%s did not run, and the model reads %q", ev.Call.CallID, ev.Output)
			}
		}
	}
	look := func() {
		t.Helper()
		synctest.Wait()
		d.mu.Lock()
		defer d.mu.Unlock()
		saved, err := st.Load(s.ID())
		if err != nil {
			t.Fatal(err)
		}
		last := map[string]rollout.Approval{}
		for _, a := range rollout.Approvals(saved.Lines) {
			last[a.CallID] = a
			if a.By == approval.ByUser && a.Decision.Allows() && d.yes[a.CallID] == "" {
				d.fail("the file has that the user said yes to %s", a.CallID)
			}
		}
		for id, a := range last {
			if a.Decision.Allows() != d.ran[id] && (d.ran[id] || a.Decided.IsZero() || !d.stopped) {
				d.fail("the file has %q by %q of %s, which ran: %v", a.Decision, a.By, id, d.ran[id])
			}
		}
		for _, l := range saved.Lines {
			var it codexapi.Item
			if l.Type != rollout.ResponseItemLine || json.Unmarshal(l.Payload, &it) != nil {
				continue
			}
			if it.Type == "function_call" && it.Name != "look" && it.Name != "wait" && d.ran[it.CallID] != last[it.CallID].Decision.Allows() && !last[it.CallID].Decided.IsZero() {
				d.fail("%s ran: %v; the file has %+v", it.CallID, d.ran[it.CallID], last[it.CallID])
			}
			if it.IsToolOutput() && strings.HasPrefix(it.Output, "ran ") && !d.ran[it.CallID] && !d.free[it.CallID] {
				d.fail("%s did not run, and the model reads %q", it.CallID, it.Output)
			}
		}
		for id := range d.ran {
			if !last[id].Decision.Allows() {
				d.fail("%s ran, and the file does not say who let it: %+v", id, last[id])
			}
		}
		for id := range d.no {
			if d.ran[id] {
				d.fail("%s ran, and the user said no", id)
			}
		}
		if len(d.wrong) > 0 {
			t.Fatalf("seed %d: %s\n%s", seed, strings.Join(d.wrong, "\n"), strings.Join(d.log, "\n"))
		}
	}
	reopen := func(next *kcodex.Session, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("seed %d: %v\n%s", seed, err, strings.Join(d.log, "\n"))
		}
		s = next
		clear(d.good) // whoever is at the desk now has agreed to nothing
	}
	goesOn := "" // the turn that was suspended
	for step := range 14 {
		switch by := r.IntN(12); {
		case step == 0 || by < 6 || goesOn != "":
			ctx, cancel := context.WithCancel(t.Context())
			policy := []string{kcodex.ApprovalOnRequest, kcodex.ApprovalUntrusted, kcodex.ApprovalOnRequest, kcodex.ApprovalNever}[r.IntN(4)]
			d.mu.Lock()
			d.stopped = false
			if goesOn == "" {
				rounds, d.never = plan(), policy == kcodex.ApprovalNever
				d.noted("step %d, %s", step, policy)
			}
			d.mu.Unlock()
			over := make(chan struct{})
			// What happens meanwhile, at a time nothing else happens at.
			after := time.Duration(r.IntN(6))*time.Minute + 7*time.Second
			what := r.IntN(5)
			var others sync.WaitGroup
			var suspended string
			others.Go(func() {
				select {
				case <-over:
					return
				case <-time.After(after):
				}
				switch what {
				case 0:
					d.mu.Lock()
					d.stopped = true
					d.saw("interrupted")
					d.mu.Unlock()
					cancel()
				case 1, 2:
					rewrite()
				case 3:
					d.mu.Lock()
					was := d.stopped
					d.stopped = true
					d.mu.Unlock()
					id, err := s.Suspend(t.Context())
					if err != nil {
						t.Error(err)
					}
					if suspended = id; id == "" && !was { // it was over
						return
					}
					saw("suspended")
				}
			})
			var err error
			if goesOn != "" {
				saw("gone on with")
				_, err = s.Recover(ctx, goesOn, on)
				goesOn = ""
			} else {
				_, err = s.RunWith(ctx, fmt.Sprintf("第 %d 步", step), kcodex.SettingsUpdate{Approval: &policy}, on)
			}
			close(over)
			others.Wait()
			d.mu.Lock()
			if d.stopped && ctx.Err() == nil {
				d.saw("stopped by the user's no")
			}
			d.noted("the turn is over")
			d.stopped = true
			d.mu.Unlock()
			cancel()
			switch {
			case errors.Is(err, kcodex.ErrSuspended):
				goesOn = suspended
				_ = s.Close()
				look()
				reopen(a.ResumeID(t.Context(), s.ID()))
				continue
			case err != nil && !errors.Is(err, kcodex.ErrInterrupted):
				t.Fatalf("seed %d: %v\n%s", seed, err, strings.Join(d.log, "\n"))
			}
			d.mu.Lock()
			rounds = nil
			d.mu.Unlock()
		case by == 6:
			rewrite()
		case by == 7:
			if _, err := s.Compact(t.Context(), "", nil); err == nil {
				saw("made short")
			}
		case by == 8:
			_ = s.Close()
			saw("resumed")
			reopen(a.ResumeID(t.Context(), s.ID()))
		case by == 9:
			old := s
			_ = old.Close()
			saw("forked")
			reopen(a.Fork(t.Context(), s.ID(), kcodex.ForkParams{Copy: r.IntN(2) == 0}))
		case by == 10:
			_ = s.Close()
			next, err := a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1})
			if errors.Is(err, threadstore.ErrTooFewTurns) {
				next, err = a.ResumeID(t.Context(), s.ID())
			} else {
				saw("taken back")
			}
			reopen(next, err)
		default:
			time.Sleep(time.Duration(cmp.Or(r.IntN(3), 1)) * time.Minute) // scripts go on, if any do
		}
		look()
	}
}
