//go:build unix

package kcodex_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 100: what the model was given, once its conversation was made short.

// TestFoundToolOutlivesSummary: the model looked for a tool and called it. After the
// summary it calls it again, and need not look; after a second one, in the session resumed
// from its file, and in a fork. What it found besides, and did not call, it has not.
func TestFoundToolOutlivesSummary(t *testing.T) {
	for _, name := range []string{"gpt-5.5", "gpt-6-luna"} { // the second has its tools in the conversation
		t.Run(name, func(t *testing.T) {
			s := &shop{}
			sum := modeltest.Answer(summary)
			m := modeltest.New(t, modeltest.Calls(lookForRefund("call_1")), modeltest.Calls(refundCall("call_2")), modeltest.Answer(wordy), sum,
				modeltest.Calls(refundCall("call_3")), modeltest.Answer(wordy), sum,
				modeltest.Calls(refundCall("call_4")), modeltest.Answer("退了。"),
				modeltest.Calls(refundCall("call_5")), modeltest.Answer("退了。"),
				modeltest.Calls(refundCall("call_6")), modeltest.Answer("退了。"))
			a, err := kcodex.New(kcodex.Config{Model: m, ModelName: name, Tools: s.tools(), ToolSearchFrom: 1, SessionsDir: filepath.Join(t.TempDir(), "sessions")})
			if err != nil {
				t.Fatal(err)
			}
			first := opened(t)(a.Start(t.Context()), nil)
			say(t, first, "给 O-1 退款")
			compacts(t, first)
			say(t, first, "O-2 也退")
			compacts(t, first)
			say(t, first, "O-3 也退")
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}
			again := opened(t)(a.ResumeID(t.Context(), first.ID()))
			say(t, again, "O-4 也退")
			say(t, opened(t)(a.Fork(t.Context(), again.ID(), kcodex.ForkParams{})), "O-5 也退")
			ps := m.Prompts()
			for _, n := range []int{4, 7, 9, 11} { // the first of a turn after a summary
				if got := found(ps[n]); !slices.Equal(got, []string{"billing.create_refund"}) {
					t.Errorf("request %d: it has found %q", n+1, got)
				}
				if got := given(t, ps[n]); !slices.Equal(got, fewOfShop) {
					t.Errorf("request %d has the tools %q", n+1, got)
				}
				in := ps[n].Input
				if i := slices.IndexFunc(in, func(it kcodex.Item) bool { return len(it.LoadedTools()) > 0 }); i > fragment.Last(in, fragment.ConversationSummary) {
					t.Errorf("request %d: it is after the summary", n+1)
				}
			}
			if len(s.ran) != 5 {
				t.Errorf("ran %q, want five refunds", s.ran)
			}
		})
	}
}

// TestFoundToolNow: the tool the model found and called is another by the time the
// conversation is made short, or gone. It has it as it is now, and nothing is said of how
// it was: it reads the conversation for the first time.
func TestFoundToolNow(t *testing.T) {
	wait := func(ns kcodex.DynamicTool, says string) kcodex.DynamicTool {
		for i := range ns.Tools {
			ns.Tools[i].DeferLoading, ns.Tools[i].Description = true, ns.Tools[i].Description+says
		}
		return ns
	}
	for name, tt := range map[string]struct {
		next kcodex.DynamicTool
		want string // its description; "": gone
	}{
		"another": {wait(till(), " Ask first."), "Ask first."},
		"gone":    {wait(closed(), ""), ""},
	} {
		t.Run(name, func(t *testing.T) {
			m := &noting{Model: modeltest.New(t, modeltest.Calls(lookForRefund("c1")), tillCall("c2", "refund"), modeltest.Answer(wordy), modeltest.Answer(summary), modeltest.Answer("好。"))}
			a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", ToolSearchFrom: 1, RunDynamicTool: ranIt})
			if err != nil {
				t.Fatal(err)
			}
			s := opened(t)(a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{wait(till(), "")}}))
			say(t, s, "O-1 退款")
			replaceTools(t, s, tt.next)
			compacts(t, s)
			say(t, s, "二")
			var got string
			for _, it := range m.now() {
				for _, ns := range it.LoadedTools() {
					got += ns.Tools[0].Description
				}
			}
			if tt.want == "" && got != "" || !strings.HasSuffix(got, tt.want) {
				t.Errorf("it has found %q", got)
			}
			if kinds, _ := besides(t, m.now()); !slices.Equal(kinds, []string{"additional_tools", "tools"}) { // as a new session is
				t.Errorf("it is told %q", kinds)
			}
		})
	}
}

// TestFoundToolNowWithin: the tool is another while it runs, and the conversation is made
// short before its turn is over. The turn goes on with the tool as it is now.
func TestFoundToolNowWithin(t *testing.T) {
	mine := func(says string) []kcodex.DynamicTool {
		ns := till()
		for i := range ns.Tools {
			ns.Tools[i].DeferLoading, ns.Tools[i].Description = true, ns.Tools[i].Description+says
		}
		return []kcodex.DynamicTool{ns}
	}
	var s *kcodex.Session
	m := &noting{Model: modeltest.New(t, modeltest.Calls(lookForRefund("c1")), tillCall("c2", "refund"), modeltest.Calls(modeltest.Call("c3", "big", "{}")), modeltest.Answer(summary), modeltest.Answer("好。"))}
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", ToolSearchFrom: 1, Tools: []kcodex.Tool{big()},
		RunDynamicTool: func(ctx context.Context, _ kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
			return kcodex.ToolResult{Text: "ok"}, s.ReplaceDynamicTools(ctx, mine(" Ask first."))
		}}
	cfg.ModelOverrides.ContextWindow = 12_000
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s = opened(t)(a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: mine("")}))
	say(t, s, "O-1 退款")
	in := m.now()
	if len(m.all()) != 5 || fragment.Last(in, fragment.ConversationSummary) < 0 {
		t.Fatalf("%d requests, want 5: it was not made short within the turn", len(m.all()))
	}
	var got []string
	for _, it := range in {
		for _, ns := range it.LoadedTools() {
			for _, f := range ns.Tools {
				got = append(got, f.Description)
			}
		}
	}
	if !slices.Equal(got, []string{"Pays money back. Ask first."}) {
		t.Errorf("it has found %q", got)
	}
}

// TestFoundToolKept: the model that goes on has no tool_search, and does not see what the
// one before had found. It is there still when the user goes back to that.
func TestFoundToolKept(t *testing.T) {
	all := models.BundledCatalog()
	for i := range all.Models {
		if all.Models[i].Slug == "gpt-5.5" {
			all.Models[i].SupportsSearchTool = false
		}
	}
	shop := &shop{}
	m := &noting{Model: modeltest.New(t, modeltest.Calls(lookForRefund("c1")), modeltest.Calls(refundCall("c2")), modeltest.Answer(wordy), modeltest.Answer(summary), modeltest.Answer("好。"), modeltest.Answer("好。"))}
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Catalog: &all, Tools: shop.tools(), ToolSearchFrom: 1})
	if err != nil {
		t.Fatal(err)
	}
	s := opened(t)(a.Start(t.Context()), nil)
	say(t, s, "O-1 退款")
	for _, tt := range []struct {
		model string
		want  int
	}{{"gpt-5.5", 0}, {"gpt-6-luna", 1}} {
		if _, err := s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: kcodex.Value(tt.model)}); err != nil {
			t.Fatal(err)
		}
		if tt.want == 0 {
			compacts(t, s)
		}
		say(t, s, "好")
		n := 0
		for _, it := range m.now() {
			n += len(it.LoadedTools())
		}
		if n != tt.want {
			t.Errorf("%s sees %d of what was found, want %d", tt.model, n, tt.want)
		}
	}
}

// TestBroughtOutlivesSummary: the program says once which file is open. After the summary
// the model knows it still, where it was said, and once; the program saying it again adds
// nothing, another file does; and once it is closed, the next summary is without it.
func TestBroughtOutlivesSummary(t *testing.T) {
	m := &noting{Model: modeltest.NewFunc(t, puppet)}
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", SessionsDir: filepath.Join(t.TempDir(), "sessions")})
	if err != nil {
		t.Fatal(err)
	}
	s := opened(t)(a.Start(t.Context()), nil)
	brings := func(words string, cs ...kcodex.Context) {
		t.Helper()
		in := kcodex.Input{kcodex.InputText(words)}
		for _, c := range cs {
			in = append(in, kcodex.InputContext(c))
		}
		if _, err := s.RunInput(t.Context(), in, kcodex.SettingsUpdate{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string, want ...string) {
		t.Helper()
		var got []string
		for _, it := range m.now() {
			if key, ok := fragment.HostKey(it); ok {
				got = append(got, key+": "+it.Output)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: it was told %q, want %q", when, got, want)
		}
	}
	cart, tax := kcodex.Context{Key: "open_file", Text: "cart.py"}, kcodex.Context{Key: "open_file", Text: "tax.py"}
	brings("一", cart, kcodex.Context{Key: "ticket", Text: "打不开"})
	if still := compacts(t, s).Still; still == nil || still.Brought != 2 {
		t.Errorf("the user is told of %+v", still)
	}
	brings("二")
	check("after a summary", "open_file: cart.py", "ticket: 打不开")
	if in := m.now(); slices.ContainsFunc(in[fragment.Last(in, fragment.ConversationSummary):], func(it kcodex.Item) bool { return it.IsContextOutput() }) {
		t.Error("it is told after the summary")
	}
	brings("三", cart)
	check("said again", "open_file: cart.py", "ticket: 打不开")
	brings("四", tax, kcodex.Context{Key: "ticket"})
	compacts(t, s)
	brings("五")
	check("another file, and no ticket", "open_file: tax.py")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = opened(t)(a.ResumeID(t.Context(), s.ID()))
	brings("六", tax)
	check("resumed", "open_file: tax.py")
}

// lostIn is what the client is told there was no room for.
func lostIn(c kcodex.Compacted) []string {
	if c.Still == nil {
		return nil
	}
	return c.Still.Lost
}

// TestBroughtNoRoom: a small window, and three things the program brought, two of them
// long. The latest stays, and what still fits; the client is told which does not, for nobody
// else can say it again. Brought again, the same words are told again. One that the turn
// itself brings, or takes back, was not lost, though the summary comes before the turn.
func TestBroughtNoRoom(t *testing.T) {
	m := &noting{Model: modeltest.NewFunc(t, puppet)}
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna"}
	cfg.ModelOverrides.ContextWindow = 14_000 // room for one of about 1,000 tokens, and a little
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	long := func(key string) kcodex.Context {
		return kcodex.Context{Key: key, Text: key + strings.Repeat(" and it goes on, much the same as before", 95)}
	}
	in := func(cs ...kcodex.Context) (in kcodex.Input) {
		for _, c := range cs {
			in = append(in, kcodex.InputContext(c))
		}
		return append(in, kcodex.InputText("说一句"))
	}
	has := func() (keys []string) {
		for _, it := range m.now() {
			if key, ok := fragment.HostKey(it); ok {
				keys = append(keys, key)
			}
		}
		return keys
	}
	small := kcodex.Context{Key: "open_file", Text: "cart.py"}
	s := opened(t)(a.Start(t.Context()), nil)
	run := func(in kcodex.Input) (lost []string, times int) {
		t.Helper()
		if _, err := s.RunInput(t.Context(), in, kcodex.SettingsUpdate{}, func(ev kcodex.Event) {
			if c, ok := ev.(kcodex.Compacted); ok {
				lost, times = append(lost, lostIn(c)...), times+1
			}
		}); err != nil {
			t.Fatal(err)
		}
		return lost, times
	}
	run(in(small, long("page"), long("ticket")))
	if got := lostIn(compacts(t, s)); !slices.Equal(got, []string{"page"}) {
		t.Errorf("lost %q, want the page", got)
	}
	run(in())
	if got := has(); !slices.Equal(got, []string{"open_file", "ticket"}) {
		t.Errorf("it has %q", got)
	}
	if got := lostIn(compacts(t, s)); got != nil { // that was said
		t.Errorf("the next time lost %q", got)
	}
	run(in(long("page")))
	if got := has(); !slices.Equal(got, []string{"open_file", "ticket", "page"}) {
		t.Errorf("the page brought again: it has %q", got)
	}

	// Before a turn: its words are too many for the window, with those of the turn before.
	many := kcodex.InputText(strings.Repeat("这一句很长，端口一个也别改。", 500))
	for name, tt := range map[string]struct {
		next kcodex.Input
		lost []string
	}{
		"nothing of it":   {in(), []string{"page"}},
		"the same again":  {in(long("page")), nil},
		"it is gone":      {in(kcodex.Context{Key: "page"}), nil},
		"the other again": {in(long("ticket")), []string{"page"}},
	} {
		s = opened(t)(a.Start(t.Context()), nil)
		run(append(in(long("page"), long("ticket")), many))
		if lost, n := run(append(tt.next, many)); n != 1 || !slices.Equal(lost, tt.lost) {
			t.Errorf("%s: made short %d times, lost %q, want %q", name, n, lost, tt.lost)
		}
	}

	// And if the model has nothing else that is told of.
	cfg.ModelOverrides.ContextWindow = 7_000
	if a, err = kcodex.New(cfg); err != nil {
		t.Fatal(err)
	}
	s = opened(t)(a.Start(t.Context()), nil)
	run(in(long("page")))
	run(in())
	if got := compacts(t, s).Still; !reflect.DeepEqual(got, &kcodex.Still{Lost: []string{"page"}}) {
		t.Errorf("the client is told of %+v", got)
	}
}

// looksIn are the pictures in items, by the path the call that brought it asked for.
func looksIn(items []kcodex.Item) (paths []string) {
	calls := map[string]string{}
	for _, it := range items {
		if it.IsToolCall() {
			calls[it.CallID] = it.Arguments
		}
		if it.Result().HasImage() {
			paths = append(paths, calls[it.CallID])
		}
	}
	return paths
}

// TestUnseenPictureOutlivesSummary: the turn has its conversation made short just as a
// picture has come. The model sees it with its next request, and has said something then:
// the next summary is without it. A model that takes no pictures does not wait for one.
func TestUnseenPictureOutlivesSummary(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.png"), gray(t, 64, 48), 0o600); err != nil {
		t.Fatal(err)
	}
	look := modeltest.Calls(modeltest.Call("c1", "big", "{}"), modeltest.Call("c2", "view_image", `{"path":"a.png"}`))
	m := &noting{Model: modeltest.New(t, look, modeltest.Answer(summary), modeltest.Answer(wordy), modeltest.Answer(summary), modeltest.Answer("好。"))}
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Cwd: dir, Tools: []kcodex.Tool{big(), kcodex.ViewImage(nil)}}
	cfg.ModelOverrides.ContextWindow = 12_000
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := opened(t)(a.Start(t.Context()), nil)
	say(t, s, "a.png 里是什么？")
	all := m.all()
	if len(all) != 3 {
		t.Fatalf("%d requests, want 3: it was not made short within the turn", len(all))
	}
	if got := looksIn(all[2]); !slices.Equal(got, []string{`{"path":"a.png"}`}) {
		t.Errorf("made short, the model sees %q", got)
	}
	compacts(t, s)
	say(t, s, "二")
	if got := looksIn(m.now()); got != nil {
		t.Errorf("it has answered, and sees %q still", got)
	}
}

// TestUnseenPictureRefused: a server for which any picture is too long, whatever kcodex
// makes of its size. The turn goes on without it, and the model is told where it is.
func TestUnseenPictureRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.png"), gray(t, 64, 48), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &noting{Model: modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		if len(looksIn(p.Input)) > 0 {
			return modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: "too long"})
		}
		return puppet(n, p)
	})}
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Cwd: dir, Tools: []kcodex.Tool{kcodex.ViewImage(nil)}})
	if err != nil {
		t.Fatal(err)
	}
	s := opened(t)(a.Start(t.Context()), nil)
	say(t, s, strings.Repeat("先记着。", 300))
	say(t, s, `view_image {"path":"a.png"}`)
	if in := m.now(); fragment.Last(in, fragment.ConversationSummary) < 0 || !slices.Equal(hadIn(t, in, dir), []string{`picture: "a.png"`}) {
		t.Errorf("the turn went on with %q", hadIn(t, in, dir))
	}
}

// TestUnseenPictureBlindModel: the turn was stopped as the picture had come, and the next
// model takes none. It has none, and no word of why it takes none: the user may go back.
func TestUnseenPictureBlindModel(t *testing.T) {
	all := models.BundledCatalog()
	for i := range all.Models {
		if all.Models[i].Slug == "gpt-6.1-sol" {
			all.Models[i].InputModalities = []string{"text"}
		}
	}
	for _, next := range []string{"gpt-6-luna", "gpt-6.1-sol"} {
		t.Run(next, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "a.png"), gray(t, 64, 48), 0o600); err != nil {
				t.Fatal(err)
			}
			g := modeltest.NewGate()
			m := &noting{Model: modeltest.New(t, modeltest.Answer(wordy), modeltest.Calls(modeltest.Call("c1", "view_image", `{"path":"a.png"}`)), modeltest.Answer("好。").Hold(0, g),
				modeltest.Answer(summary), modeltest.Answer("好。"))}
			a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Catalog: &all, Cwd: dir, Tools: []kcodex.Tool{kcodex.ViewImage(nil)}})
			if err != nil {
				t.Fatal(err)
			}
			s := opened(t)(a.Start(t.Context()), nil)
			if _, err := s.RunInput(t.Context(), kcodex.Input{kcodex.InputText("贴一张"), kcodex.InputImage(gray(t, 8, 8))}, kcodex.SettingsUpdate{}, nil); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			go func() { g.Wait(t); cancel() }()
			if _, err := s.Run(ctx, "a.png 里是什么？", nil); !errors.Is(err, kcodex.ErrInterrupted) {
				t.Fatal(err)
			}
			if _, err := s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: kcodex.Value(next)}); err != nil {
				t.Fatal(err)
			}
			compacts(t, s)
			say(t, s, "二")
			in := m.now()
			if got := len(looksIn(in)); got != map[bool]int{true: 1}[next == "gpt-6-luna"] {
				t.Errorf("it sees %d pictures", got)
			}
			var said string
			for _, it := range in {
				for _, p := range slices.Concat(it.Content, it.OutputParts) {
					said += p.Text + "\n"
				}
			}
			if strings.Contains(said, "you do not support") || strings.Count(said, "ask the user to attach it again") != 1 {
				t.Errorf("of the pictures it is told\n%s", said)
			}
		})
	}
}

// TestTakenBackIsNotUnknown: the model was told of a tool before the summary, and the
// program that resumes the session has it no more. Called all the same, for the summary may
// have its name, it is not one there never was: the model is not to look for a typo.
func TestTakenBackIsNotUnknown(t *testing.T) {
	m := &noting{Model: modeltest.NewFunc(t, puppet)}
	shop, dir := &shop{}, filepath.Join(t.TempDir(), "sessions")
	agent := func(ts ...kcodex.Tool) *kcodex.Agent {
		a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Tools: ts, SessionsDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	s := opened(t)(agent(shop.tool("note", "Write something down."), shop.tool("track", "Follow a parcel.")).Start(t.Context()), nil)
	say(t, s, "note {}")
	compacts(t, s)
	say(t, s, "好")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = opened(t)(agent(shop.tool("track", "Follow a parcel.")).ResumeID(t.Context(), s.ID()))
	compacts(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = opened(t)(agent(shop.tool("track", "Follow a parcel.")).ResumeID(t.Context(), s.ID()))
	for name, want := range map[string]string{"note": "error: note is no longer one of your tools", "nota": "error: "} {
		say(t, s, name+" {}")
		in := m.now()
		if out := in[len(in)-1].Output; !strings.HasPrefix(out, want) || (name == "nota") == strings.Contains(out, "no longer") {
			t.Errorf("%s: it reads %q", name, out)
		}
	}
	if len(shop.ran) != 1 {
		t.Errorf("ran %q", shop.ran)
	}
}
