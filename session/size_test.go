package session

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 88: how big a request is, before it goes.

// unseen is what a server has in every request that nobody can see: whatever
// the client guesses, it is this much too low, until the first count says so.
const unseen = 100

// has is what a server counts of p: what is in it, by the client's own rules,
// so that a test can tell a wrong sum from a bad guess, and unseen.
func has(p model.Prompt) int64 {
	beside := p.Tools
	if p.Declared {
		beside = slices.DeleteFunc(slices.Clone(beside), func(t codexapi.Tool) bool { return !t.Hosted() })
	}
	return tokencount.Items(p.Input) + tokencount.Tools(beside) + unseen
}

// uncounted is r from a server that does not say what it counted.
func uncounted(r modeltest.Reply) modeltest.Reply {
	return r.Completing(func(c *codexapi.Completed) { c.Usage = &codexapi.Usage{} })
}

// metered is a model that answers with replies, and counts each request as has
// does, and what the reply wrote; but for the uncounted ones, and those cut off.
func metered(t *testing.T, replies ...modeltest.Reply) *modeltest.Model {
	return modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		if n > len(replies) {
			t.Errorf("request %d has no reply", n)
			return modeltest.Fail(errors.New("no reply"))
		}
		return counting(replies[n-1], p)
	})
}

// counting is r, the reply to p, with its usage.
func counting(r modeltest.Reply, p model.Prompt) modeltest.Reply {
	var wrote int64
	for _, ev := range r.Events {
		switch ev := ev.(type) {
		case codexapi.OutputItemDone:
			wrote += tokencount.Item(ev.Item)
		case codexapi.Completed:
			if ev.Usage == nil {
				return r.Completing(func(c *codexapi.Completed) {
					c.Usage = &codexapi.Usage{InputTokens: int(has(p)), OutputTokens: int(wrote), TotalTokens: int(has(p) + wrote)}
				})
			}
		}
	}
	return r
}

// sizes runs a turn, to its end, and is how big each of its requests was said
// to be as it went.
func sizes(t *testing.T, s *Session, text string) []tokencount.Size {
	t.Helper()
	r, err := s.StartTurn(t.Context(), text)
	if err != nil {
		t.Fatal(err)
	}
	var out []tokencount.Size
	for {
		switch m := next(t, s).Msg.(type) {
		case TurnEvent:
			if sent, ok := m.Event.(engine.RequestSent); ok {
				out = append(out, sent.Context)
			}
		case TurnComplete:
			return out
		case TurnAborted:
			t.Fatalf("turn %s was stopped", r.TurnID)
		}
	}
}

func sizeNow(t *testing.T, s *Session) tokencount.Size {
	t.Helper()
	n, err := s.ContextSize(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// aLog is what a tool put out, some 20,000 tokens of it.
var aLog = strings.Repeat("2031-05-05 17:02:00 id=50231 store=S02 fen=4747 status=paid\n", 800)

// logged is cfg whose tool puts out aLog.
func logged(cfg Config) Config {
	cfg.Engine.RunTool = nil
	return showing(cfg, codexapi.TextPart(aLog))
}

// TestSizeFollowsTheCount: the first request is all guessed at, and off by what
// nobody can see. From then on it is the last count and what came since, and
// that is right to the token, as long as the guess at what came since is.
func TestSizeFollowsTheCount(t *testing.T) {
	m := metered(t, modeltest.Items(modeltest.Reasoning("gpt-6-luna"), modeltest.Call("call_1", "lookup", "{}")), modeltest.Answer("三单。"), modeltest.Answer("没有了。"))
	s := Start(t.Context(), logged(catalogConfig(m)))
	next(t, s)
	got := sizes(t, s, "S17 少了几单？")
	got = append(got, sizes(t, s, "还有吗？")...)
	ps := m.Prompts()
	if len(got) != 3 || len(ps) != 3 {
		t.Fatalf("%d sizes, %d requests, want 3", len(got), len(ps))
	}
	if first := got[0]; first.Counted != 0 || first.Estimated != has(ps[0])-unseen {
		t.Errorf("the first request is said to be %+v, and is %d", first, has(ps[0]))
	}
	for i, n := range got[1:] {
		if n.Counted == 0 || n.Total() != has(ps[i+1]) || n.Window != 258_400 {
			t.Errorf("request %d is said to be %+v, and is %d of 258,400", i+2, n, has(ps[i+1]))
		}
	}
	if n := got[1].Estimated; n < 10_000 || n > 10_200 { // of aLog, what the model keeps (Lesson 91)
		t.Errorf("the log is said to be %d tokens", n)
	}
	if n := got[2].Estimated; n != tokencount.Item(codexapi.UserMessage("还有吗？")) {
		t.Errorf("what came after the last count is said to be %d tokens: only the user's words did", n)
	}
	last := counting(modeltest.Answer("没有了。"), ps[2]).Events[2].(codexapi.Completed).Usage
	if n := sizeNow(t, s); n.Counted != int64(last.TotalTokens) || n.Estimated != 0 || n.Left() != 258_400-n.Counted {
		t.Errorf("now it is said to be %+v; the last reply counted %d", n, last.TotalTokens)
	}
}

// TestCountStays: a reply that says nothing of what it counted leaves the last
// count where it was, whatever it wrote: that is estimated, until the next count.
func TestCountStays(t *testing.T) {
	call := modeltest.Call("call_2", "lookup", "{}")
	cut := modeltest.Items(call)
	cut.Events = cut.Events[:2] // the call came whole, and then nothing
	for _, tt := range []struct {
		name string
		bad  []modeltest.Reply // the second turn
		runs int               // how many of its requests have no count to go by but the first turn's
	}{
		{"no usage", []modeltest.Reply{uncounted(modeltest.Answer("好。" + aLog))}, 1},
		{"no usage, and a call", []modeltest.Reply{uncounted(modeltest.Items(call)), uncounted(modeltest.Answer("好。"))}, 2},
		{"cut off after a call, and sent again", []modeltest.Reply{cut, uncounted(modeltest.Answer("好。"))}, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := metered(t, slices.Concat([]modeltest.Reply{modeltest.Answer("一。")}, tt.bad, []modeltest.Reply{modeltest.Answer("三。"), modeltest.Answer("四。")})...)
			cfg := logged(catalogConfig(m))
			cfg.Engine.Process = engine.Streaming
			cfg.Engine.Retry = engine.Retry{Max: 1, Wait: func(int) time.Duration { return 0 }}
			s := Start(t.Context(), cfg)
			next(t, s)
			got := slices.Concat(sizes(t, s, "第一轮"), sizes(t, s, "第二轮"), sizes(t, s, "第三轮"), sizes(t, s, "第四轮"))
			ps := m.Prompts()
			if len(got) != len(ps) || len(ps) != tt.runs+3 {
				t.Fatalf("%d sizes, %d requests, want %d", len(got), len(ps), tt.runs+3)
			}
			first := has(ps[0]) + tokencount.Item(modeltest.Message("final_answer", "一。"))
			for i := 1; i < len(got); i++ {
				if got[i].Total() != has(ps[i]) {
					t.Errorf("request %d is said to be %+v, and is %d", i+1, got[i], has(ps[i]))
				}
				if after := i == len(got)-1; (got[i].Counted == first) == after {
					t.Errorf("request %d goes by a count of %d; the first turn's was %d", i+1, got[i].Counted, first)
				}
			}
		})
	}
}

// TestCountStaysStopped: so does a reply the user stopped, and what he said
// while no count came.
func TestCountStaysStopped(t *testing.T) {
	g := modeltest.NewGate()
	stopped := modeltest.Items(modeltest.Message("commentary", "先看看。"), modeltest.Call("call_2", "lookup", "{}"), modeltest.Message("final_answer", "好。")).Hold(3, g)
	m := metered(t, modeltest.Answer("一。"), stopped, modeltest.Answer("三。"))
	cfg := logged(catalogConfig(m))
	cfg.Engine.Process = engine.Streaming
	s := Start(t.Context(), cfg)
	next(t, s)
	sizes(t, s, "第一轮")
	before := sizeNow(t, s)
	held(t, s, g, "第二轮")
	if n := sizeNow(t, s); n.Counted != before.Counted || n.Estimated == 0 {
		t.Errorf("while the turn runs: %+v, before it %+v", n, before)
	}
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	for stopped := false; !stopped; {
		_, stopped = next(t, s).Msg.(TurnAborted)
	}
	got := sizes(t, s, "第三轮")
	if p := m.Prompts()[2]; len(got) != 1 || got[0].Counted != before.Counted || got[0].Total() != has(p) {
		t.Errorf("after the stop: %+v, want %d counted of %d", got, before.Counted, has(p))
	}
}

// TestSizeTools: tools beside the history are part of a request, and new ones
// make it bigger. Fewer do not make it smaller: that is no more than a guess.
func TestSizeTools(t *testing.T) {
	long := strings.Repeat("It says what became of a refund. ", 30)
	few := hostTools(t, nil, ownTool("read", "Reads."))
	many := hostTools(t, atTill("refund:"+long), ownTool("read", "Reads."))
	m := metered(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"))
	s := Start(t.Context(), tillConfig(m, few))
	next(t, s)
	got := sizes(t, s, "第一轮")
	replace(t, s, many)
	got = append(got, sizes(t, s, "第二轮")...)
	replace(t, s, few)
	got = append(got, sizes(t, s, "第三轮")...)
	ps := m.Prompts()
	gone := tokencount.Tools(ps[1].Tools) - tokencount.Tools(ps[2].Tools)
	if gone < 200 {
		t.Fatalf("the tool that comes and goes is %d tokens", gone)
	}
	for i, want := range []int64{has(ps[0]) - unseen, has(ps[1]), has(ps[2]) + gone} {
		if got[i].Total() != want {
			t.Errorf("request %d is said to be %+v, want %d: it is %d", i+1, got[i], want, has(ps[i]))
		}
	}
}

// TestSizeToolsMove: tools told of in the history (Lesson 85) count there, and
// once: beside it, on a model that does not take them so, they are the same
// tools the last count had.
func TestSizeToolsMove(t *testing.T) {
	long := strings.Repeat("It says what became of a refund. ", 30)
	few := hostTools(t, nil, ownTool("read", "Reads."))
	many := hostTools(t, atTill("refund:"+long), ownTool("read", "Reads."))
	for _, counted := range []bool{true, false} {
		replies := []modeltest.Reply{modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。")}
		if !counted {
			for i := range replies {
				replies[i] = uncounted(replies[i])
			}
		}
		m := metered(t, replies...)
		s := Start(t.Context(), declaring(m, few))
		next(t, s)
		got := sizes(t, s, "第一轮")
		replace(t, s, many)
		got = append(got, sizes(t, s, "第二轮")...)
		switchTo(t, s, "gpt-5.5")
		got = append(got, sizes(t, s, "第三轮")...)
		ps := m.Prompts()
		if !ps[1].Declared || ps[2].Declared || !strings.Contains(strings.Join(story(ps[1]), "\n"), "give till.refund") {
			t.Fatal("the tools are not where this test wants them")
		}
		low := int64(0)
		if !counted {
			low = unseen
		}
		if n := got[1].Total(); n != has(ps[1])-low {
			t.Errorf("counted %v, in the history: %d, want %d", counted, n, has(ps[1])-low)
		}
		// The count has the table the first request had, and the one that
		// came after it: a few words each, which the new model gets once.
		if n, is := got[2].Total(), has(ps[2])-low; n < is || n > is+2*tokencount.Tools(ps[0].Tools)+2*8 {
			t.Errorf("counted %v, beside it: %d, and it is %d", counted, n, is)
		}
	}
}

// TestSizeToolsMoveBack: and the other way: the last count had the tools beside
// the history, and the next request has what the history says of them.
func TestSizeToolsMoveBack(t *testing.T) {
	m := metered(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"))
	cfg := declaring(m, hostTools(t, nil, ownTool("read", "Reads.")))
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	path := cfg.Rollout.Path()
	s := Start(t.Context(), cfg)
	next(t, s)
	sizes(t, s, "第一轮")
	switchTo(t, s, "gpt-5.5")
	sizes(t, s, "第二轮")
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, _ = resume(t, path, declaring(m, hostTools(t, nil, ownTool("read", "Reads.")))) // on gpt-6-luna again
	got := sizes(t, s, "第三轮")
	// What was beside the history when it was counted, the file does not say:
	// the tools may be in it twice, and are not left out.
	p := m.Prompts()[2]
	more := got[0].Total() - has(p)
	if !p.Declared || got[0].Counted == 0 || more < 0 || more > tokencount.Tools(m.Prompts()[1].Tools) {
		t.Errorf("said to be %+v, and is %d", got[0], has(p))
	}
}

// TestSizeResumed: a session read back from its file goes by the same count,
// a file whose last replies had none by the one before them. Tools the history
// does not tell of may not have been there, and are counted once more; also
// when there are more of them now, which the count cannot have.
func TestSizeResumed(t *testing.T) {
	read, refund := ownTool("read", "Reads."), atTill("refund:"+strings.Repeat("It says what became of a refund. ", 30))
	for _, tt := range []struct {
		name       string
		model      string
		told, more bool // the history tells of the tools; there are more after it is read back
	}{
		{"in the history", "gpt-6-luna", true, false},
		{"beside it", "gpt-5.5", false, false},
		{"beside it, and more", "gpt-5.5", false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := metered(t, modeltest.Items(modeltest.Reasoning(tt.model), modeltest.Message("final_answer", "三单。")), uncounted(modeltest.Answer("好。")), modeltest.Answer("嗯。"), modeltest.Answer("好。"))
			tools := hostTools(t, nil, read)
			cfg := declaring(m, tools)
			cfg.Engine.ModelName = tt.model
			cfg.Rollout = newRollout(t, t.TempDir(), nil)
			path := cfg.Rollout.Path()
			s := Start(t.Context(), cfg)
			next(t, s)
			sizes(t, s, "第一轮")
			sizes(t, s, "第二轮")
			was := sizeNow(t, s)
			if was.Counted == 0 || was.Estimated == 0 {
				t.Fatalf("%+v: want a count and an estimate", was)
			}
			if err := s.ShutdownAndWait(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ContextSize(t.Context()); !errors.Is(err, ErrClosed) {
				t.Errorf("a closed session: %v, want ErrClosed", err)
			}
			if tt.more {
				tools = hostTools(t, refund, read)
			}
			cfg = declaring(m, tools)
			cfg.Engine.ModelName = tt.model
			s, _ = resume(t, path, cfg)
			var again int64
			if !tt.told {
				again = tokencount.Tools(tools.All.Tools)
			}
			if n := sizeNow(t, s); n.Counted != was.Counted || n.Estimated != was.Estimated+again || n.Window != was.Window {
				t.Errorf("read back: %+v, was %+v, tools %d", n, was, again)
			}
			got := append(sizes(t, s, "第三轮"), sizes(t, s, "第四轮")...)
			ps := m.Prompts()[2:]
			if over := got[0].Total() - has(ps[0]); over < 0 || over > again {
				t.Errorf("the first request is said to be %+v, and is %d", got[0], has(ps[0]))
			}
			if got[1].Total() != has(ps[1]) {
				t.Errorf("after a reply it is said to be %+v, and is %d", got[1], has(ps[1]))
			}
		})
	}
}

// TestSizeNoTotal: a count without the sum of its two is a count, in the
// session and in its file.
func TestSizeNoTotal(t *testing.T) {
	m := metered(t, modeltest.Answer("一。").Completing(func(c *codexapi.Completed) { c.Usage = &codexapi.Usage{InputTokens: 900, OutputTokens: 20} }))
	cfg := declaring(m, hostTools(t, nil))
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	path := cfg.Rollout.Path()
	s := Start(t.Context(), cfg)
	next(t, s)
	sizes(t, s, "第一轮")
	was := sizeNow(t, s)
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, _ = resume(t, path, declaring(modeltest.New(t), hostTools(t, nil)))
	if n := sizeNow(t, s); was.Counted != 920 || n != was {
		t.Errorf("%+v, read back %+v, want 920 counted", was, n)
	}
}

// TestSizeWhileATurnRuns: anyone may ask at any time. With a server that counts
// as kcodex guesses, the answer never goes back: a turn only adds to the history.
func TestSizeWhileATurnRuns(t *testing.T) {
	var replies []modeltest.Reply
	for i := range 40 {
		replies = append(replies, modeltest.Items(modeltest.Call(fmt.Sprintf("call_%d", i), "lookup", "{}")))
	}
	s := Start(t.Context(), logged(catalogConfig(metered(t, append(replies, modeltest.Answer("好。"))...))))
	next(t, s)
	asked := make(chan error, 1)
	stop := make(chan struct{})
	go func() {
		var last int64
		for {
			select {
			case <-stop:
				asked <- nil
				return
			default:
			}
			n, err := s.ContextSize(t.Context())
			if err != nil {
				asked <- err
				return
			}
			if n.Total() < last {
				asked <- fmt.Errorf("%+v after %d", n, last)
				return
			}
			last = n.Total()
		}
	}()
	sizes(t, s, "查一查")
	close(stop)
	if err := <-asked; err != nil {
		t.Error(err)
	}
}

// TestUsageTotal: a server that leaves the total out has said it all the same;
// one that sends an empty usage has said nothing.
func TestUsageTotal(t *testing.T) {
	for _, tt := range []struct {
		u    *codexapi.Usage
		want int
	}{{nil, 0}, {&codexapi.Usage{}, 0}, {&codexapi.Usage{InputTokens: 900, OutputTokens: 20}, 920}, {&codexapi.Usage{InputTokens: 900, OutputTokens: 20, TotalTokens: 925}, 925}} {
		if got := tt.u.Total(); got != tt.want {
			t.Errorf("%+v: %d, want %d", tt.u, got, tt.want)
		}
	}
}

// TestSizeOnAnotherModel: the window is the one of the model in force.
func TestSizeOnAnotherModel(t *testing.T) {
	m := metered(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	cfg := config(m)
	cfg.Lookup = func(slug string) models.Info {
		return models.Info{Slug: slug, ContextWindow: map[string]int64{"gpt-6-luna": 200_000, "small": 10_000}[slug], EffectiveContextWindowPercent: 95}
	}
	s := Start(t.Context(), cfg)
	next(t, s)
	sizes(t, s, "第一轮")
	was := sizeNow(t, s)
	switchTo(t, s, "small")
	if n := sizeNow(t, s); was.Window != 190_000 || n.Window != 9_500 || n.Total() != was.Total() || n.PercentLeft() >= was.PercentLeft() {
		t.Errorf("%+v on gpt-6-luna, %+v on small", was, n)
	}
}
