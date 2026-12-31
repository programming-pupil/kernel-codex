package session

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 103: the conversation as it was said, out of the session's file.

// asSaid is the original of a session that no turn is at work in.
func asSaid(s *Session) (original, error) { return s.original("", &permit{}) }

// long2 is a reply that makes a request long enough to be made short.
func long2(int, model.Prompt) modeltest.Reply { return modeltest.Answer(strings.Repeat(long, 3)) }

// sealUp has the server make the conversation short.
func sealUp(t *testing.T, s *Session) {
	t.Helper()
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Fatal(done.Err)
	}
	if !sealedIn(s.history.ForPrompt()) {
		t.Fatal("the server made nothing")
	}
}

// TestOriginal: made short by the server once, twice, the conversation is there as it was
// said, item for item, and what came after; and the session itself has not changed for it.
func TestOriginal(t *testing.T) {
	pl := town()
	pl.reply = long2
	s, path := at(t, pl, reads, byServer)
	turn(t, s, "一")
	turn(t, s, "二")
	if _, err := asSaid(s); !errors.Is(err, errNotThere) {
		t.Errorf("before the server made anything: %v", err)
	}
	was := s.history.ForPrompt()
	sealUp(t, s)
	short := s.history.Len()
	check := func(when string, came int) {
		t.Helper()
		o, err := asSaid(s)
		if err != nil || o.summed || o.dropped != 0 || o.began != -1 {
			t.Fatalf("%s: %+v, %v", when, o, err)
		}
		if got := onFile(t, o.items[:len(was)]); got != onFile(t, was) {
			t.Errorf("%s: it was\n%s\nand reads\n%s", when, onFile(t, was), got)
		}
		if n := len(o.items) - len(was); n != came || sealedIn(o.items) {
			t.Errorf("%s: %d items came after, want %d, sealed %v", when, n, came, sealedIn(o.items))
		}
		if _, saved := fromFile(t, path); saved != now(t, s) {
			t.Errorf("%s: the session is another by now", when)
		}
	}
	check("made short", 0)
	turn(t, s, "三")
	turn(t, s, "四")
	came := s.history.Len() - short
	check("and gone on with", came)
	sealUp(t, s)
	check("made short again", came)
	short = s.history.Len()
	turn(t, s, "五")
	check("and gone on with", came+s.history.Len()-short)
	o, _ := asSaid(s)
	var said []string
	for _, it := range o.items {
		if it.Role == "user" {
			said = append(said, textOf(it))
		}
	}
	if !slices.Equal(said, []string{"一", "二", "三", "四", "五"}) {
		t.Errorf("the user said %q", said)
	}
}

// TestOriginalFromASummary: what a summary took the place of, is gone for everybody who has
// read the conversation since: the original starts there, with what the summary left out
// counted.
func TestOriginalFromASummary(t *testing.T) {
	pl := town()
	pl.reply = long2
	s, _ := at(t, pl, reads, byServer)
	turn(t, s, "一。"+strings.Repeat("说明", 15_000)) // more than stays of what the user says
	turn(t, s, "二")
	if _, done := compactNow(t, s, "端口号"); done.Err != nil { // which only the model can be told
		t.Fatal(done.Err)
	}
	if s.dropped != 0 || sealedIn(s.history.ForPrompt()) {
		t.Fatalf("dropped %d", s.dropped)
	}
	was := s.history.ForPrompt()
	turn(t, s, "三。"+strings.Repeat("说明", 15_000))
	sealUp(t, s)
	if s.dropped == 0 {
		t.Fatal("nothing was dropped by the second")
	}
	o, err := asSaid(s)
	if err != nil || !o.summed || o.dropped != 0 {
		t.Fatalf("summed %v, dropped %d, %v", o.summed, o.dropped, err)
	}
	if onFile(t, o.items[:len(was)]) != onFile(t, was) || fragment.Last(o.items, fragment.ConversationSummary) < 0 {
		t.Errorf("it starts with %q", describeItems(o.items[:3]))
	}
}

// TestOriginalSinceANewWindow: before the server made anything of it, the user had started a new
// window. The original starts there, and nobody says that it starts at a summary.
func TestOriginalSinceANewWindow(t *testing.T) {
	s, _ := at(t, town(), reads, byServer)
	turn(t, s, "一")
	r, err := s.StartNewWindow(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if done := ended(toEnd(t, s, r.TurnID)); done.Err != nil {
		t.Fatal(done.Err)
	}
	was := s.history.ForPrompt()
	turn(t, s, "二")
	sealUp(t, s)
	o, err := asSaid(s)
	if err != nil || o.source() != engine.FromNewWindow {
		t.Fatalf("from %q, %v", o.source(), err)
	}
	if onFile(t, o.items[:len(was)]) != onFile(t, was) {
		t.Errorf("it starts with %q", describeItems(o.items[:3]))
	}
}

// TestOriginalInATurn: where the turn began that asks for it is known: what the user has said
// since is not to be summed up. A call that has no output, for the process died, is answered.
func TestOriginalInATurn(t *testing.T) {
	user := codexapi.UserMessage
	call := modeltest.Call("call_1", "lookup", `{}`)
	made := modeltest.Sealed("big", 100)
	event := func(kind, turn string) rollout.Item {
		return rollout.Item{Type: rollout.EventMsgLine, Payload: map[string]string{"type": kind, "turn_id": turn}}
	}
	lines := []rollout.Item{
		event("task_started", "1"), filed(user("一")), filed(call),
		event("task_started", "2"), filed(user("二")), filed(modeltest.Message("final_answer", "好。")),
		event("task_started", "3"), filed(user("三")),
		rollout.ReplacedBySealed(rollout.SealedBy{Model: "big"}, []codexapi.Item{user("一"), user("二"), made, user("三")}, 1, 0),
		filed(user("还有")),
	}
	o, err := originalIn(savedOf(t, lines...), "3")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := describeItems(o.items), describeItems([]codexapi.Item{user("一"), call, codexapi.ToolOutput(call, "aborted"), user("二"), modeltest.Message("final_answer", "好。"), user("三"), user("还有")}); !slices.Equal(got, want) {
		t.Errorf("it is\n%q\nwant\n%q", got, want)
	}
	if o.began != 5 {
		t.Errorf("turn 3 began at %d of %q", o.began, describeItems(o.items))
	}
	if o, _ := originalIn(savedOf(t, lines...), "4"); o.began != -1 {
		t.Errorf("turn 4 began at %d, and never did", o.began)
	}
}

// TestNoOriginal: the file does not have all that was said, or is not the session's any more:
// nobody goes on from half of it.
func TestNoOriginal(t *testing.T) {
	user, answer := codexapi.UserMessage, modeltest.Message("final_answer", "好。")
	sealedLine := func(window int64) rollout.Item {
		return rollout.ReplacedBySealed(rollout.SealedBy{Model: "big"}, []codexapi.Item{user("一"), modeltest.Sealed("big", 100)}, window, 0)
	}
	summary := rollout.Replaced("到此", []codexapi.Item{user("一"), fragment.New(fragment.ConversationSummary, "到此")}, 3, 0)
	middle := modeltest.Sealed("big", 100)
	for _, tt := range []struct {
		name  string
		lines []rollout.Item
		ok    bool
	}{
		{"all there", []rollout.Item{filed(user("一")), filed(answer), sealedLine(1), filed(user("二"))}, true},
		{"nothing before it", []rollout.Item{sealedLine(1), filed(user("二"))}, false},
		{"only what the user said", []rollout.Item{filed(user("一")), sealedLine(1)}, false},
		{"it was made short before, and the file does not have that", []rollout.Item{filed(user("一")), filed(answer), sealedLine(2)}, false},
		{"nor how it was between two of them", []rollout.Item{filed(user("一")), filed(answer), sealedLine(1), sealedLine(3)}, false},
		{"twice", []rollout.Item{filed(user("一")), filed(answer), sealedLine(1), filed(answer), sealedLine(2)}, true},
		{"a summary makes up for what is not there", []rollout.Item{summary, filed(answer), sealedLine(4)}, true},
		{"and nothing has come since", []rollout.Item{summary, sealedLine(4)}, true},
		{"a file of Codex's that does not count", []rollout.Item{filed(user("一")), filed(answer), sealedLine(0)}, true},
		{"made in the middle of a reply", []rollout.Item{filed(user("一")), filed(middle), filed(answer)}, true},
		{"the server made nothing", []rollout.Item{filed(user("一")), filed(answer)}, false},
		{"or not since the last summary", []rollout.Item{filed(user("一")), filed(answer), sealedLine(1), filed(answer), summary, filed(answer)}, false},
	} {
		o, err := originalIn(savedOf(t, tt.lines...), "")
		if (err == nil) != tt.ok || err != nil && !errors.Is(err, errNotThere) || sealedIn(o.items) {
			t.Errorf("%s: %q, %v", tt.name, describeItems(o.items), err)
		}
	}
}

// TestOriginalAndTheFile: no file; a file somebody has written in; one that a store keeps
// under another name.
func TestOriginalAndTheFile(t *testing.T) {
	pl := town()
	pl.reply = long2
	s, _ := at(t, pl, reads, byServer, func(c *Config) { c.Rollout = nil })
	turn(t, s, "一")
	turn(t, s, "二")
	sealUp(t, s)
	if _, err := asSaid(s); !errors.Is(err, errNoFile) {
		t.Errorf("without a file: %v", err)
	}
	var asked string
	var fails error
	s, path := at(t, pl, reads, byServer, func(c *Config) {
		p := c.Rollout.Path()
		c.Reread = func(id string) (*rollout.Saved, error) {
			if asked = id; fails != nil {
				return nil, fails
			}
			return rollout.Load(p)
		}
	})
	turn(t, s, "一")
	turn(t, s, "二")
	sealUp(t, s)
	if _, err := asSaid(s); err != nil || asked != s.ID() {
		t.Errorf("the store was asked for %q: %v", asked, err)
	}
	fails = errors.New("not here")
	if _, err := asSaid(s); err != nil {
		t.Errorf("the store does not have it, and the file is there: %v", err)
	}
	p := &permit{}
	p.revoke()
	if _, err := s.original("", p); !errors.Is(err, context.Canceled) {
		t.Errorf("a turn left behind reads it: %v", err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(map[string]any{"timestamp": "2026-12-31T00:00:00Z", "ordinal": strings.Count(string(b), "\n"), "type": "response_item", "payload": codexapi.UserMessage("别人写的")})
	if err := os.WriteFile(path, append(b, append(line, '\n')...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := asSaid(s); !errors.Is(err, errNotAsNow) {
		t.Errorf("somebody wrote in it: %v", err)
	}
}

// TestOriginalOfAShortened: an old output that was made short stays so: where all of it is,
// the short one says (Lesson 101).
func TestOriginalOfAShortened(t *testing.T) {
	call := modeltest.Call("call_1", "lookup", `{}`)
	lines := []rollout.Item{filed(codexapi.UserMessage("一")), filed(call), filed(codexapi.ToolOutput(call, long)), filed(modeltest.Message("final_answer", "好。"))}
	made := rollout.ReplacedBySealed(rollout.SealedBy{Model: "big"}, []codexapi.Item{codexapi.UserMessage("一"), modeltest.Sealed("big", 100)}, 1, 0)
	short := rollout.ShortenedTo([]codexapi.Item{codexapi.ToolOutput(call, "开头。全文在 out.txt")}, 400)
	o, err := originalIn(savedOf(t, slices.Concat(lines, []rollout.Item{short, made})...), "")
	if err != nil || o.items[2].Output != "开头。全文在 out.txt" {
		t.Errorf("%q, %v", describeItems(o.items), err)
	}
}

// late is a Thread whose writes fail, until it is flushed.
type late struct {
	threadstore.Thread
	waits []rollout.Item
}

func (l *late) Append(items ...rollout.Item) error {
	l.waits = append(l.waits, items...)
	return errFull
}

func (l *late) Flush() error {
	if err := l.Thread.Append(l.waits...); err != nil {
		return err
	}
	l.waits = nil
	return l.Thread.Flush()
}

// TestOriginalLate: the last lines did not get into the file, for the disk was full. They
// are written before it is read.
func TestOriginalLate(t *testing.T) {
	pl := town()
	pl.reply = long2
	s, _ := at(t, pl, reads, byServer)
	turn(t, s, "一")
	turn(t, s, "二")
	sealUp(t, s)
	rec := &late{Thread: s.rec}
	s.rec = rec
	three := codexapi.UserMessage("三")
	s.history.Record(three)
	s.persist(filed(three))
	o, err := asSaid(s)
	if err != nil || len(rec.waits) != 0 || !strings.Contains(onFile(t, o.items), "三") {
		t.Errorf("%d lines wait; %v", len(rec.waits), err)
	}
}
