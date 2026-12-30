package session

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 67: the host replaces its tools while the session runs.

const amountSchema = `{"type":"object","properties":{"amount":{"type":"number"}}}`

// atTill are the host's tools: a namespace till, each function named, its
// description after a colon, "+" before one that waits to be looked for.
func atTill(fns ...string) []dynamic.Tool {
	if len(fns) == 0 {
		return nil
	}
	ns := dynamic.Namespace("till", "The till")
	for _, f := range fns {
		name, about, _ := strings.Cut(f, ":")
		fn := dynamic.Function(strings.TrimPrefix(name, "+"), about, amountSchema)
		fn.DeferLoading = name != fn.Name
		ns.Tools = append(ns.Tools, fn)
	}
	return []dynamic.Tool{ns}
}

// hostTools are host, and besides them own: all a session has.
func hostTools(t *testing.T, host []dynamic.Tool, own ...tools.Tool) HostTools {
	t.Helper()
	ts, err := tools.Dynamic(host, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := tools.MustRegistry(append(slices.Clip(own), ts...)...)
	return HostTools{Host: host, All: engine.Toolset{Tools: r.Specs(), RunCall: r.RunCall, RunOutput: r.RunOutput,
		Parallel: r.Parallel, FinishesOnCancel: r.FinishesOnCancel, Watch: r.Watch}}
}

// tillConfig is config(m) with these tools.
func tillConfig(m *modeltest.Model, ts HostTools) Config {
	cfg := config(m)
	cfg.Engine.SetToolset(ts.All)
	cfg.HostTools = ts.Host
	return cfg
}

func replace(t *testing.T, s *Session, ts HostTools) {
	t.Helper()
	if err := s.ReplaceHostTools(t.Context(), ts); err != nil {
		t.Fatalf("ReplaceHostTools: %v", err)
	}
}

func tillCall(id, name string) codexapi.Item {
	it := modeltest.Call(id, name, `{"amount":35}`)
	it.Namespace = "till"
	return it
}

// told are the functions a list of tools describes, "till.refund:about".
func told(ts []codexapi.Tool) string {
	var s []string
	for _, t := range ts {
		if t.Type != "namespace" {
			s = append(s, t.Name)
			continue
		}
		for _, fn := range t.Tools {
			s = append(s, t.Name+"."+fn.Name+":"+fn.Description)
		}
	}
	return strings.Join(s, " ")
}

func offers(m *modeltest.Model) []string {
	var s []string
	for _, p := range m.Prompts() {
		s = append(s, told(p.Tools))
	}
	return s
}

// outputs are the results in the last request, by call.
func outputs(m *modeltest.Model) map[string]string {
	ps := m.Prompts()
	out := map[string]string{}
	for _, it := range ps[len(ps)-1].Input {
		if it.IsToolOutput() {
			out[it.CallID] = it.Output
		}
	}
	return out
}

const refundGone = "error: till.refund is no longer one of your tools, and was not run. Use the tools you have now"

// TestReplaceHostTools: between two turns. It starts none and sends no
// event; the next turn has the new tools, and none once they are taken away.
func TestReplaceHostTools(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("1"), modeltest.Answer("2"), modeltest.Answer("3"))
	s := Start(t.Context(), tillConfig(m, hostTools(t, atTill("refund:Pays"))))
	for i, host := range [][]dynamic.Tool{atTill("refund:Pays"), atTill("list:Lists", "refund:Asks"), nil} {
		if i > 0 {
			replace(t, s, hostTools(t, host))
			if evs := queued(s); len(evs) != 0 {
				t.Errorf("replacing tools sent %v", describeAll(evs))
			}
		}
		if got := s.Config().HostTools; !reflect.DeepEqual(got, host) {
			t.Errorf("in force: %+v, want %+v", got, host)
		}
		if _, done := runTurn(t, s, "在吗"); done.Err != nil {
			t.Fatal(done.Err)
		}
	}
	if got, want := offers(m), []string{"till.refund:Pays", "till.list:Lists till.refund:Asks", ""}; !slices.Equal(got, want) {
		t.Errorf("the turns had %q, want %q", got, want)
	}
}

// TestReplaceMidTurn: while the host is at a call. The call stays the
// host's to answer, and the model reads what it says; the next request of
// the same turn has the new tools, and its calls go to them. The settings
// changed at the same time wait for the next turn, as ever.
func TestReplaceMidTurn(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(tillCall("c1", "refund")), modeltest.Calls(tillCall("c2", "ask")), modeltest.Answer("好了。"))
	s := Start(t.Context(), tillConfig(m, hostTools(t, atTill("refund:Pays"))))
	begin(t, s, "退 35 元")
	turn, _ := hostCall(t, s)
	replace(t, s, hostTools(t, atTill("ask:Asks")))
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value("gpt-6-sol")}); err != nil {
		t.Fatal(err)
	}
	respond(t, s, hostSays(turn, "c1", "R-7001"))
	if _, c := hostCall(t, s); c.String() != "till.ask" {
		t.Errorf("the second call is %s", c)
	}
	respond(t, s, hostSays(turn, "c2", "asked"))
	if done := complete(t, s, turn); done.Err != nil {
		t.Fatal(done.Err)
	}
	if got, want := offers(m), []string{"till.refund:Pays", "till.ask:Asks", "till.ask:Asks"}; !slices.Equal(got, want) {
		t.Errorf("the requests had %q, want %q", got, want)
	}
	if got, want := outputs(m), map[string]string{"c1": "R-7001", "c2": "asked"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the model reads %q, want %q", got, want)
	}
	for i, p := range m.Prompts() {
		if p.Model != "gpt-6-luna" {
			t.Errorf("request %d asks %s", i+1, p.Model)
		}
	}
}

// busy is a tool of the session's own that runs alone: calls after it
// wait. It says when it runs, and ends when let.
type busy struct{ running, end chan struct{} }

func newBusy() busy { return busy{make(chan struct{}), make(chan struct{})} }

func (busy) Spec() codexapi.Tool {
	return codexapi.Tool{Type: "function", Name: "hold", Parameters: []byte(`{"type":"object"}`)}
}

func (h busy) Handle(ctx context.Context, _ tools.Call) (string, error) {
	close(h.running)
	select {
	case <-h.end:
	case <-ctx.Done():
	}
	return "held", nil
}

// TestReplaceHoldsBack: a call of the old tools that has not gone out yet
// as they are replaced. If its tool is gone, or another now, the host is
// not called, and the model reads that nothing was done; if it is the same
// still, the call goes out. A tool that comes to be looked for is the same.
func TestReplaceHoldsBack(t *testing.T) {
	for _, c := range []struct {
		name string
		now  []dynamic.Tool
		want string // what the model reads; "": the host is called
	}{
		{"gone, others there", atTill("ask:Asks"), refundGone},
		{"all gone", nil, refundGone},
		{"described otherwise", atTill("refund:Asks"), "error: till.refund was changed after you called it, and was not run. Read its description again before you call it"},
		{"the same, others added", atTill("ask:Asks", "refund:Pays"), ""},
		{"to be looked for", atTill("+refund:Pays"), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newBusy()
			m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "hold", "{}"), tillCall("c2", "refund")), modeltest.Answer("好了。"))
			s := Start(t.Context(), tillConfig(m, hostTools(t, atTill("refund:Pays"), h)))
			begin(t, s, "退 35 元")
			<-h.running
			replace(t, s, hostTools(t, c.now, h))
			close(h.end)
			want := c.want
			if want == "" {
				turn, _ := hostCall(t, s)
				want = "R-7001"
				respond(t, s, hostSays(turn, "c2", want))
			}
			if done := complete(t, s, "1"); done.Err != nil { // sees no DynamicToolCall it does not answer: the turn would hang
				t.Fatal(done.Err)
			}
			if got := outputs(m)["c2"]; got != want {
				t.Errorf("the model reads %q, want %q", got, want)
			}
		})
	}
}

// TestReplaceThenCall: a call in the same turn, made by the model that read
// the new description: it is of the tool as it is, and goes out.
func TestReplaceThenCall(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(tillCall("c1", "refund")), modeltest.Calls(tillCall("c2", "refund")), modeltest.Answer("好了。"))
	s := Start(t.Context(), tillConfig(m, hostTools(t, atTill("refund:Pays"))))
	begin(t, s, "退 35 元")
	turn, _ := hostCall(t, s)
	replace(t, s, hostTools(t, atTill("refund:Asks")))
	respond(t, s, hostSays(turn, "c1", "R-7001"))
	hostCall(t, s)
	respond(t, s, hostSays(turn, "c2", "R-7002"))
	complete(t, s, turn)
	if got, want := outputs(m), map[string]string{"c1": "R-7001", "c2": "R-7002"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the model reads %q, want %q", got, want)
	}
}

// TestReplaceSchemaCut: the description the model has is the same, and the
// part of the schema that was too much to send is not: the call was
// checked against the old one.
func TestReplaceSchemaCut(t *testing.T) {
	tool := func(full string) []codexapi.Tool {
		fn := codexapi.Tool{Type: "function", Name: "refund", Parameters: []byte(`{}`), FullParameters: []byte(full)}
		return []codexapi.Tool{codexapi.NamespaceTool("till", "The till", fn)}
	}
	for full, want := range map[string]error{`{"a":1}`: nil, `{"a":2}`: dynamic.ErrChanged} {
		var g hostGate
		release, err := g.pass(dynamic.Call{Namespace: "till", Name: "refund"}, tool(`{"a":1}`), func() *Config {
			return &Config{Engine: engine.Config{Tools: tool(full)}}
		})
		release()
		if !errors.Is(err, want) {
			t.Errorf("full parameters %s: %v, want %v", full, err, want)
		}
		if !g.mu.TryLock() {
			t.Fatal("the gate stays shut")
		}
	}
}

// TestReplaceWaitsForCall: a call on its way out goes out before the tools
// are replaced: ReplaceHostTools does not return in between, or the host
// would be called for a tool it has just taken away.
func TestReplaceWaitsForCall(t *testing.T) {
	s := Start(t.Context(), tillConfig(modeltest.New(t), hostTools(t, atTill("refund:Pays"))))
	release, err := s.host.pass(dynamic.Call{Namespace: "till", Name: "refund"}, s.Config().Engine.Tools, s.Config)
	if err != nil {
		t.Fatal(err)
	}
	replaced := make(chan error, 1)
	go func() { replaced <- s.ReplaceHostTools(context.Background(), hostTools(t, nil)) }()
	select {
	case err := <-replaced:
		t.Errorf("replaced (%v) while a call was on its way out", err)
	case <-time.After(20 * time.Millisecond): // only a wrong gate could be slower than this to show
	}
	release()
	release() // again is nothing
	if err := <-replaced; err != nil {
		t.Fatal(err)
	}
	if got := told(s.Config().Engine.Tools); got != "" {
		t.Errorf("in force: %q", got)
	}
}

// TestGoneTool: a tool the host had, in this process or, by the file,
// before the session was resumed, is told from one it never had.
func TestGoneTool(t *testing.T) {
	meta := rollout.SessionMeta{ID: "019b4a2e-0000-7000-8000-000000000067"}
	meta.SetDynamicTools(atTill("refund:Pays"))
	rec, err := rollout.New(t.TempDir(), meta, rollout.Options{})
	if err != nil {
		t.Fatal(err)
	}
	calls := modeltest.Calls(tillCall("c1", "refund"), tillCall("c2", "ask"), tillCall("c3", "robbery"))
	want := map[string]string{"c1": refundGone, "c2": strings.Replace(refundGone, "refund", "ask", 1), "c3": "error: unknown tool till.robbery"}

	m := modeltest.New(t, modeltest.Answer("在。"), calls, modeltest.Answer("好了。"))
	cfg := tillConfig(m, hostTools(t, atTill("refund:Pays")))
	cfg.ID, cfg.Rollout = meta.ID, rec
	s := Start(t.Context(), cfg)
	runTurn(t, s, "在吗")
	replace(t, s, hostTools(t, atTill("ask:Asks")))
	replace(t, s, hostTools(t, nil))
	if _, done := runTurn(t, s, "退 35 元"); done.Err != nil {
		t.Fatal(done.Err)
	}
	if got := outputs(m); !reflect.DeepEqual(got, want) {
		t.Errorf("the model reads %q,\nwant %q", got, want)
	}
	shutdownNow(t, s)

	m = modeltest.New(t, calls, modeltest.Answer("好了。"))
	s, _ = resume(t, rec.Path(), tillConfig(m, hostTools(t, nil)))
	if _, done := runTurn(t, s, "退 35 元"); done.Err != nil {
		t.Fatal(done.Err)
	}
	if got := outputs(m); !reflect.DeepEqual(got, want) {
		t.Errorf("resumed, it reads %q,\nwant %q", got, want)
	}
}

// TestGoneNotYet: the model calls a tool the host gives the session while
// the model writes the call: it is not among those of the request, and is
// not one that was taken away either. The next request has it.
func TestGoneNotYet(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Calls(tillCall("c1", "ask")).Hold(0, g), modeltest.Answer("好了。"))
	s := Start(t.Context(), tillConfig(m, hostTools(t, atTill("refund:Pays"))))
	begin(t, s, "退 35 元")
	g.Wait(t)
	replace(t, s, hostTools(t, atTill("ask:Asks")))
	g.Open()
	complete(t, s, "1")
	if got := outputs(m)["c1"]; got != "error: unknown tool till.ask" {
		t.Errorf("the model reads %q", got)
	}
	if got := offers(m)[1]; got != "till.ask:Asks" {
		t.Errorf("the next request has %q", got)
	}
}

// disk is a threadstore.Thread that keeps what it is given in memory, as a
// Recorder does: a line it could not write waits, and goes with the next.
type disk struct {
	mu      sync.Mutex
	fails   int // so many Appends to come
	waits   []rollout.Item
	written []rollout.Item
	onWrite func()
}

var errFull = errors.New("disk full")

func (d *disk) Append(items ...rollout.Item) error {
	if d.onWrite != nil {
		d.onWrite()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	items = slices.DeleteFunc(slices.Clone(items), func(it rollout.Item) bool { return it.Type == spend.RecordLine }) // these tests count the others
	if len(items) == 0 {
		return nil
	}
	d.waits = append(d.waits, items...)
	if d.fails > 0 {
		d.fails--
		return errFull
	}
	d.written, d.waits = append(d.written, d.waits...), nil
	return nil
}

func (d *disk) Persist() error { return nil }
func (d *disk) Flush() error   { return nil }
func (d *disk) Close() error   { return nil }
func (d *disk) Path() string   { return "" }

// kept are the tools a session read back from what is written has.
func (d *disk) kept(t *testing.T, id string, first []dynamic.Tool) []dynamic.Tool {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	saved := &rollout.Saved{Meta: rollout.SessionMeta{ID: id}}
	saved.Meta.SetDynamicTools(first)
	for _, it := range d.written {
		p, err := rollout.Payload(it.Payload)
		if err != nil {
			t.Fatal(err)
		}
		saved.Lines = append(saved.Lines, rollout.Line{Type: it.Type, Payload: p})
	}
	return saved.HostTools()
}

// TestReplaceWriteFails: the new tools could not be written. The session
// says so and keeps the old ones, for the turn running too; and when the
// file takes lines again, those that waited with them, it still says the
// old ones: a session resumed has what this one has.
func TestReplaceWriteFails(t *testing.T) {
	for _, fails := range []int{1, 2, 3} { // the line; and the old ones after it; and one more
		old, d := atTill("refund:Pays"), &disk{}
		m := modeltest.New(t, modeltest.Calls(tillCall("c1", "refund")), modeltest.Answer("退了。"), modeltest.Answer("在。"))
		cfg := tillConfig(m, hostTools(t, old))
		cfg.Rollout = d
		s := Start(t.Context(), cfg)
		begin(t, s, "退 35 元")
		turn, _ := hostCall(t, s)
		d.mu.Lock()
		d.fails = fails
		d.mu.Unlock()
		if err := s.ReplaceHostTools(t.Context(), hostTools(t, atTill("ask:Asks"))); !errors.Is(err, errFull) {
			t.Fatalf("ReplaceHostTools: %v, want %v", err, errFull)
		}
		if got := s.Config().HostTools; !reflect.DeepEqual(got, old) {
			t.Errorf("%d fail: in force: %+v", fails, got)
		}
		respond(t, s, hostSays(turn, "c1", "R-7001"))
		complete(t, s, turn)
		runTurn(t, s, "在吗")
		if got := offers(m); slices.ContainsFunc(got, func(o string) bool { return o != "till.refund:Pays" }) {
			t.Errorf("%d fail: the requests had %q", fails, got)
		}
		if got := d.kept(t, s.ID(), old); !reflect.DeepEqual(got, old) {
			t.Errorf("%d fail: resumed, it would have %+v, want the old ones", fails, got)
		}

		// The disk is well again, and so is the next one.
		replace(t, s, hostTools(t, atTill("ask:Asks")))
		if got := d.kept(t, s.ID(), old); !reflect.DeepEqual(got, atTill("ask:Asks")) {
			t.Errorf("%d fail, then replaced: resumed, it would have %+v", fails, got)
		}
	}
}

// TestReplaceWritesFirst: the line is in the file before the tools are in
// force.
func TestReplaceWritesFirst(t *testing.T) {
	d := &disk{}
	cfg := tillConfig(modeltest.New(t), hostTools(t, atTill("refund:Pays")))
	cfg.Rollout = d
	s := Start(t.Context(), cfg)
	seen := "nothing written"
	d.onWrite = func() { seen = told(s.Config().Engine.Tools) }
	replace(t, s, hostTools(t, nil))
	if seen != "till.refund:Pays" {
		t.Errorf("as the line is written, in force: %q, want the old ones", seen)
	}
}

// TestReplaceSame: the tools the session has already, as a host may say
// that it has whenever it connects: nothing is written, and what the model
// got ready stays. A schema written in another way is the same.
func TestReplaceSame(t *testing.T) {
	d := &disk{}
	m := &warming{Model: modeltest.New(t)}
	cfg := tillConfig(m.Model, hostTools(t, atTill("refund:Pays <now>")))
	cfg.Rollout, cfg.Engine.Model = d, m
	s := Start(t.Context(), cfg)
	submit(t, s, Prewarm{})
	same := atTill("refund:Pays <now>")
	same[0].Tools[0].InputSchema = []byte(strings.ReplaceAll(amountSchema, ":", " : "))
	before := len(d.written)
	replace(t, s, hostTools(t, same))
	if n := len(d.written) + len(d.waits); n != before {
		t.Errorf("%d lines written", n-before)
	}
	for _, other := range [][]dynamic.Tool{atTill("+refund:Pays <now>"), atTill("refund:Pays")} {
		n := len(d.written)
		replace(t, s, hostTools(t, other))
		if len(d.written) != n+1 {
			t.Errorf("%+v is not the same, and is not written", other)
		}
	}
	shutdownNow(t, s)
	if n := len(m.warmed()); n != 3 {
		t.Errorf("%d warmups, want one, and one more for each time they were other tools", n)
	}
}

// TestReplaceToolChoice: tools the session's tool_choice does not fit are
// refused, before anything is written.
func TestReplaceToolChoice(t *testing.T) {
	d := &disk{}
	h := newBusy()
	cfg := tillConfig(modeltest.New(t), hostTools(t, atTill("refund:Pays"), h))
	cfg.Rollout, cfg.Engine.ToolChoice = d, &codexapi.ToolChoice{Function: "hold"}
	s := Start(t.Context(), cfg)
	if err := s.ReplaceHostTools(t.Context(), hostTools(t, nil)); err == nil || !strings.Contains(err.Error(), "Tool choice 'hold' not found in 'tools' parameter.") {
		t.Errorf("without hold: %v", err)
	}
	says := func(it rollout.Item) bool { return it.Type == rollout.DynamicToolsLine }
	if slices.ContainsFunc(d.written, says) || told(s.Config().Engine.Tools) != "hold till.refund:Pays" {
		t.Errorf("written: %v; in force %q", d.written, told(s.Config().Engine.Tools))
	}
	replace(t, s, hostTools(t, nil, h))
}

// TestReplaceSteered: new tools, then words about them steered in, while
// the model is at what would be its last reply: the request that carries
// the words has the tools.
func TestReplaceSteered(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Answer("在。").Hold(0, g), modeltest.Answer("好。"))
	s := Start(t.Context(), tillConfig(m, hostTools(t, atTill("refund:Pays"))))
	begin(t, s, "在吗")
	g.Wait(t)
	replace(t, s, hostTools(t, atTill("ask:Asks")))
	if r, err := s.Steer(t.Context(), "现在可以申请退款了", "1"); err != nil || !r.Steered {
		t.Fatal(r, err)
	}
	g.Open()
	if done := complete(t, s, "1"); done.Err != nil {
		t.Fatal(done.Err)
	}
	if got, want := offers(m), []string{"till.refund:Pays", "till.ask:Asks"}; !slices.Equal(got, want) {
		t.Errorf("the requests had %q, want %q", got, want)
	}
}

// TestRetoolRunAgain: a task run again in the same turn (admitAndRun) starts
// from the turn's own copy of the config, taken before the tools were
// replaced.
func TestRetoolRunAgain(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("1"), modeltest.Answer("2"))
	s := Start(t.Context(), tillConfig(m, hostTools(t, atTill("refund:Pays"))))
	tc := s.turnContext("1", &permit{})
	tc.pending = newPendingInput()
	for i, host := range [][]dynamic.Tool{atTill("refund:Pays"), atTill("ask:Asks")} {
		if i > 0 {
			replace(t, s, hostTools(t, host))
		}
		tc.said = utterance{Item: codexapi.UserMessage("在吗")}
		if _, err := (regularTask{}).run(t.Context(), tc, ""); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := offers(m), []string{"till.refund:Pays", "till.ask:Asks"}; !slices.Equal(got, want) {
		t.Errorf("the requests had %q, want %q", got, want)
	}
}

// TestReplaceWhileRefreshing: Refresh, from a goroutine of its own, over
// and over, and the tools replaced as often: neither undoes the other.
func TestReplaceWhileRefreshing(t *testing.T) {
	s := Start(t.Context(), tillConfig(modeltest.New(t), hostTools(t, atTill("refund:Pays"))))
	sets := []HostTools{hostTools(t, atTill("refund:Pays")), hostTools(t, atTill("ask:Asks"))}
	done, refreshed := make(chan struct{}), make(chan time.Duration)
	go func() {
		var n time.Duration
		for {
			cur := s.Config()
			next := *cur
			next.AskTimeout++
			if s.Refresh(cur, next) == Published {
				n++
			}
			select {
			case <-done:
				refreshed <- n
				return
			default:
			}
		}
	}()
	const times = 2000
	for i := range times {
		replace(t, s, sets[(i+1)%2])
		if got, want := told(s.Config().Engine.Tools), told(sets[(i+1)%2].All.Tools); got != want {
			t.Fatalf("replaced %d times: in force %q, want %q", i+1, got, want)
		}
	}
	close(done)
	if n, c := <-refreshed, s.Config(); c.AskTimeout != n || c.toolsets != times {
		t.Errorf("refreshed %d times, and %d are left; tools replaced %d times, and %d are left", n, c.AskTimeout, times, c.toolsets)
	}
}

// TestReplacePrewarmed: the model was got ready with the old tools, for a
// turn that has not come: it is got ready again, with the new ones. One
// nobody had got ready is not, nor in a turn.
func TestReplacePrewarmed(t *testing.T) {
	for _, on := range []string{"on its way", "done"} {
		m := &warming{Model: modeltest.New(t, modeltest.Calls(tillCall("c1", "ask")), modeltest.Answer("好了。"))}
		if on == "on its way" {
			m.gate = modeltest.NewGate()
		}
		cfg := tillConfig(m.Model, hostTools(t, atTill("refund:Pays")))
		cfg.Engine.Model = m
		s := Start(t.Context(), cfg)
		replace(t, s, hostTools(t, atTill("list:Lists")))
		if n := len(m.warmed()); n != 0 {
			t.Fatalf("%d warmups nobody asked for", n)
		}
		submit(t, s, Prewarm{})
		if m.gate != nil {
			m.gate.Wait(t)
		}
		replace(t, s, hostTools(t, atTill("ask:Asks")))
		if m.gate != nil {
			if !m.stopped.Load() {
				t.Error("the old warmup goes on")
			}
			m.gate.Open()
		}
		begin(t, s, "在吗")
		turn, _ := hostCall(t, s)
		replace(t, s, hostTools(t, nil))
		respond(t, s, hostSays(turn, "c1", "asked"))
		complete(t, s, turn)
		var had []string
		for _, p := range m.warmed() {
			had = append(had, told(p.Tools))
		}
		if want := []string{"till.list:Lists", "till.ask:Asks"}; !slices.Equal(had, want) {
			t.Errorf("%s: the warmups had %q, want %q", on, had, want)
		}
	}
}

// TestReplaceDropsWarnings: what was to be said of the tools the session
// was opened with, before its first turn, is not so any more.
func TestReplaceDropsWarnings(t *testing.T) {
	for _, replaced := range []bool{false, true} {
		cfg := tillConfig(modeltest.New(t, modeltest.Answer("在。")), hostTools(t, nil))
		cfg.Warnings = []string{"nobody runs till.refund"}
		s := Start(t.Context(), cfg)
		if replaced {
			replace(t, s, hostTools(t, atTill("refund:Pays")))
		}
		begin(t, s, "在吗")
		if warned := slices.Contains(upTo(t, s, eventTurn(replaced)), eventTurn(replaced)+" engine.Warning"); warned == replaced {
			t.Errorf("replaced %v: warned %v", replaced, warned)
		}
	}
}

// eventTurn is the id of the first turn: a replacement takes an id too.
func eventTurn(replaced bool) string {
	if replaced {
		return "2"
	}
	return "1"
}

// TestReplaceClosed: the session is over.
func TestReplaceClosed(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	shutdownNow(t, s)
	if err := s.ReplaceHostTools(t.Context(), HostTools{}); !errors.Is(err, ErrClosed) {
		t.Errorf("%v, want ErrClosed", err)
	}
}

// lookingFor is tillConfig for a model that looks for its tools.
func lookingFor(m *modeltest.Model, ts HostTools) Config {
	cfg := tillConfig(m, ts)
	cfg.ToolSearchFrom = 1
	cfg.Lookup = func(slug string) models.Info {
		return models.Info{Slug: slug, SupportsSearchTool: slug == "gpt-6-luna"}
	}
	return cfg
}

func searchCall(id, query string) modeltest.Reply {
	return modeltest.Calls(modeltest.ToolSearchCall(id, fmt.Sprintf(`{"query":%q}`, query)))
}

// TestReplaceSearched: tools the model has to look for. The next request
// says where to look now, a search in it finds the new ones; and what it
// found before is in the history as it is now, not as it was: gone if it
// is gone. The user has changed to a model that cannot look for tools: the
// turn stays with its own, and the new tools are made ready for that one.
func TestReplaceSearched(t *testing.T) {
	search := tools.ToolSearch()
	m := modeltest.New(t, searchCall("s1", "refund list"), modeltest.Calls(tillCall("c1", "refund")),
		searchCall("s2", "ask refund list"), modeltest.Answer("好了。"))
	s := Start(t.Context(), lookingFor(m, hostTools(t, atTill("+refund:refund pays", "+list:list lists"), search)))
	begin(t, s, "退 35 元")
	turn, _ := hostCall(t, s)
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value("gpt-6-sol")}); err != nil {
		t.Fatal(err)
	}
	replace(t, s, hostTools(t, atTill("+ask:ask asks", "+list:list lists"), search))
	respond(t, s, hostSays(turn, "c1", "R-7001"))
	if done := complete(t, s, turn); done.Err != nil {
		t.Fatal(done.Err)
	}
	found := func(n int) (s []string) {
		for _, it := range m.Prompts()[n].Input {
			if it.Type == "tool_search_output" {
				s = append(s, told(it.LoadedTools()))
			}
		}
		return s
	}
	if got := strings.Fields(strings.ReplaceAll(found(1)[0], "refund pays", "refund")); len(got) != 3 || !strings.Contains(found(1)[0], "till.refund:") {
		t.Errorf("found first: %q", found(1))
	}
	if got := found(2); len(got) != 1 || got[0] != "till.list:list lists" {
		t.Errorf("after they were replaced, the first search found %q, want list alone", got)
	}
	if got := found(3); len(got) != 2 || strings.Contains(got[1], "till.refund") || !strings.Contains(got[1], "till.ask:ask asks") {
		t.Errorf("the second search found %q, want ask among them, and no refund", got)
	}
	heads := m.Prompts()
	if a, b := heads[0].Tools, heads[3].Tools; !reflect.DeepEqual(a, b) {
		t.Errorf("as many tools, from the same source, and the head of the request changed:\n%+v\n%+v", a, b)
	}
}

// TestReplaceSearchedWarm: getting ready for the next turn, what an earlier
// search found is as the tools are now, too: the next request goes on from
// the warmup only if it begins the same.
func TestReplaceSearchedWarm(t *testing.T) {
	for _, tells := range []bool{false, true} { // told where they come from (Lesson 84)
		t.Run(fmt.Sprint(tells), func(t *testing.T) { testReplaceSearchedWarm(t, tells) })
	}
}

func testReplaceSearchedWarm(t *testing.T, tells bool) {
	m := &warming{Model: modeltest.New(t, searchCall("s1", "refund list"), modeltest.Answer("找到了。"), modeltest.Answer("好。"))}
	cfg := lookingFor(m.Model, hostTools(t, atTill("+refund:refund pays", "+list:list lists"), tools.ToolSearch()))
	cfg.Engine.Model, cfg.TellSources = m, tells
	s := Start(t.Context(), cfg)
	if done := turn(t, s, "能退款吗"); done.Err != nil {
		t.Fatal(done.Err)
	}
	replace(t, s, hostTools(t, atTill("+ask:ask asks", "+list:list lists"), tools.ToolSearch()))
	submit(t, s, Prewarm{})
	if done := turn(t, s, "好"); done.Err != nil {
		t.Fatal(done.Err)
	}
	if len(m.warmed()) != 1 {
		t.Fatalf("%d warmups", len(m.warmed()))
	}
	warm, next := m.warmed()[0].Input, m.Prompts()[2].Input
	if len(warm) == 0 || len(warm) > len(next) || !reflect.DeepEqual(warm, next[:len(warm)]) {
		t.Errorf("the warmup had\n%+v\nand the request after it\n%+v", warm, next)
	}
	if !slices.ContainsFunc(warm, func(it codexapi.Item) bool { return told(it.LoadedTools()) == "till.list:list lists" }) {
		t.Errorf("the search is not in the warmup, or found other tools: %+v", warm)
	}
}

// TestSourcesStopped: the turn is stopped while it waits for the warmup, and
// has come to no request. What the user said is in the history, and before it
// where the tools come from; the next turn does not say that again. Lesson 84.
func TestSourcesStopped(t *testing.T) {
	m := &warming{Model: modeltest.New(t, modeltest.Answer("好。")), gate: modeltest.NewGate()}
	cfg := lookingFor(m.Model, hostTools(t, atTill("+refund:refund pays"), tools.ToolSearch()))
	cfg.Engine.Model, cfg.TellSources = m, true
	s := Start(t.Context(), cfg)
	next(t, s)
	submit(t, s, Prewarm{})
	m.gate.Wait(t)
	r, err := s.StartTurn(t.Context(), "你好")
	if err != nil {
		t.Fatal(err)
	}
	next(t, s) // TurnStarted
	submit(t, s, Interrupt{})
	aborted(t, s, r.TurnID)
	startTurn(t, s, "在吗")
	var got []string
	for _, it := range m.Prompts()[0].Input {
		_, text, _ := strings.Cut(it.Content[0].Text, "\n") // the marks stand on a line of their own
		if text == "" {
			text = it.Content[0].Text
		}
		first, _, _ := strings.Cut(text, "\n")
		got = append(got, first)
	}
	if len(got) < 3 || !slices.Equal(got[len(got)-1:], []string{"在吗"}) ||
		slices.Index(got, "你好") != slices.IndexFunc(got, func(s string) bool { return strings.HasPrefix(s, "More tools, ") })+1 ||
		strings.Count(strings.Join(got, "\n"), "More tools, ") != 1 {
		t.Errorf("the next turn sent %q", got)
	}
}

// TestAsNow: what a search found, as the tools are now.
func TestAsNow(t *testing.T) {
	fn := func(name, about string) codexapi.Tool {
		return codexapi.Tool{Type: "function", Name: name, Description: about, Parameters: []byte(`{"type":"object"}`)}
	}
	ns := func(name, about string, fns ...codexapi.Tool) codexapi.Tool {
		return codexapi.NamespaceTool(name, about, fns...)
	}
	found := codexapi.ToolResult(modeltest.ToolSearchCall("s1", "{}"), codexapi.Result{Tools: []codexapi.Tool{
		ns("till", "The till", fn("refund", "Pays <now>"), fn("list", "Lists")), fn("count", "Counts"), ns("crm", "Customers", fn("find", "Finds"))}})
	text := func(ts []codexapi.Tool) string {
		var s []string
		for _, l := range ts {
			s = append(s, l.Name+":"+l.Description+"("+told([]codexapi.Tool{l})+")")
		}
		return strings.Join(s, ", ")
	}
	for _, c := range []struct {
		name  string
		later []codexapi.Tool
		want  string // "": the item as it is
	}{
		{"the same, in another order, with more", []codexapi.Tool{fn("count", "Counts"), ns("crm", "Customers", fn("find", "Finds")),
			ns("till", "The till", fn("new", ""), fn("list", "Lists"), fn("refund", "Pays <now>"))}, ""},
		{"one described otherwise", []codexapi.Tool{fn("count", "Counts"), ns("crm", "Customers", fn("find", "Finds")),
			ns("till", "The till", fn("refund", "Asks"), fn("list", "Lists"))},
			"till:The till(till.refund:Asks till.list:Lists), count:Counts(count), crm:Customers(crm.find:Finds)"},
		{"the namespace described otherwise", []codexapi.Tool{fn("count", "Counts"), ns("crm", "Clients", fn("find", "Finds")),
			ns("till", "The till", fn("refund", "Pays <now>"), fn("list", "Lists"))},
			"till:The till(till.refund:Pays <now> till.list:Lists), count:Counts(count), crm:Clients(crm.find:Finds)"},
		{"one gone, and a namespace", []codexapi.Tool{fn("count", "Counts"), ns("till", "The till", fn("list", "Lists"))},
			"till:The till(till.list:Lists), count:Counts(count)"},
		{"a namespace with others in it now", []codexapi.Tool{ns("till", "The till", fn("new", ""))}, "none, []"},
		{"one without a namespace gone", []codexapi.Tool{ns("crm", "Customers", fn("find", "Finds"), fn("count", "Counts"))}, "crm:Customers(crm.find:Finds)"},
		{"all gone", nil, "none, []"},
	} {
		got := asNow(found, c.later)
		if c.want == "" {
			if !reflect.DeepEqual(got, found) {
				t.Errorf("%s: changed to %s", c.name, got.Tools)
			}
			continue
		}
		s := text(got.LoadedTools())
		if s == "" {
			s = "none, " + string(got.Tools)
		}
		if s != c.want {
			t.Errorf("%s: %q, want %q", c.name, s, c.want)
		}
		if got.CallID != "s1" || got.Type != "tool_search_output" {
			t.Errorf("%s: not the call's result any more: %+v", c.name, got)
		}
		for _, l := range got.LoadedTools() {
			for _, f := range append(l.Tools, l) {
				if f.Type == "function" && !f.DeferLoading {
					t.Errorf("%s: %s is not marked as found", c.name, f.Name)
				}
			}
		}
	}
	// Written by another version, in another way, it stays as it is written:
	// the server's cache goes by the bytes.
	found.Tools = []byte(`[ {"name": "count", "type": "function", "description": "Counts", "strict": false, "parameters": {"type":"object"}, "defer_loading": true} ]`)
	if got := asNow(found, []codexapi.Tool{fn("count", "Counts")}); string(got.Tools) != string(found.Tools) {
		t.Errorf("rewritten: %s", got.Tools)
	}
	if it := codexapi.UserMessage("hi"); !reflect.DeepEqual(asNow(it, nil), it) {
		t.Error("changed what is no search")
	}
}
