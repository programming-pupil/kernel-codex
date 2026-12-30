package kcodex_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/session"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 84: the session goes on to a model that has instructions of its own.

// shifts is a catalog where the day's model and the night's have each its own
// instructions, two others the same, and one none.
func shifts() *models.Catalog {
	c := models.BundledCatalog()
	own := map[string]string{"gpt-6-luna": "你是白班。", "gpt-6-sol": "你是夜班。", "gpt-6.1-sol": "你是夜班。", "gpt-6-astra": ""}
	for i := range c.Models {
		if text, ok := own[c.Models[i].Slug]; ok {
			c.Models[i].ModelMessages.InstructionsTemplate = &text
		}
	}
	return &c
}

const (
	day, night = "gpt-6-luna", "gpt-6-sol"
	alsoNight  = "gpt-6.1-sol" // told what night is
	mute       = "gpt-6-astra" // told nothing
	instead    = "The following instructions replace the previous base instructions: "
	noMore     = "The previous base instructions no longer apply. No replacement base instructions are active."
)

// newInstructions are what items say in the place of the first, on one line
// each.
func newInstructions(items []codexapi.Item) []string {
	return saidAs(items, fragment.ModelInstructions)
}

// goTo has the next turn of s ask the named model.
func goTo(t *testing.T, s *kcodex.Session, name string) {
	t.Helper()
	if _, err := s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: kcodex.Value(name)}); err != nil {
		t.Fatal(err)
	}
}

// always is a model that answers one thing, whatever it is asked.
func always(t *testing.T) *modeltest.Model {
	return modeltest.NewFunc(t, func(int, model.Prompt) modeltest.Reply { return modeltest.Answer("好。") })
}

// last is the input of the last request m got.
func last(m *modeltest.Model) []codexapi.Item { return m.Prompts()[len(m.Prompts())-1].Input }

// TestSwitchInstructions: a model that reads instructions written for another
// is told its own, once, before what the user says next, and that they take
// the place of the others. on are the models the user goes to; "" is a turn.
func TestSwitchInstructions(t *testing.T) {
	for _, tt := range []struct {
		name string
		cfg  kcodex.Config
		on   []string
		want []string
	}{
		{"another model", kcodex.Config{}, []string{"", night, "", ""}, []string{instead + "你是夜班。"}},
		{"and back", kcodex.Config{}, []string{"", night, "", day, "", ""}, []string{instead + "你是夜班。", instead + "你是白班。"}},
		{"and back, with nothing said there", kcodex.Config{}, []string{"", night, day, ""}, nil},
		{"before the first turn", kcodex.Config{}, []string{night, ""}, []string{instead + "你是夜班。"}},
		{"one that is told the same", kcodex.Config{}, []string{"", night, "", alsoNight, ""}, []string{instead + "你是夜班。"}},
		{"one that is told nothing, and back", kcodex.Config{}, []string{"", mute, "", "", day, ""}, []string{noMore, "你是白班。"}},
		{"from one that is told nothing", kcodex.Config{ModelName: mute}, []string{"", day, ""}, []string{"你是白班。"}},
		{"instructions somebody wrote", kcodex.Config{Instructions: "你是门卫。"}, []string{"", night, ""}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := always(t)
			cfg := tt.cfg
			cfg.Model, cfg.Catalog, cfg.ModelInstructions = m, shifts(), true
			if cfg.ModelName == "" {
				cfg.ModelName = day
			}
			a, err := kcodex.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			s := a.Start(t.Context())
			t.Cleanup(func() { _ = s.Close() })
			for _, name := range tt.on {
				if name == "" {
					say(t, s, "在吗")
				} else {
					goTo(t, s, name)
				}
			}
			if got := newInstructions(last(m)); !slices.Equal(got, tt.want) {
				t.Errorf("the model was told %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSwitchWhileATurnRuns: a turn stays on its model to its end, and so on
// what that is told; the next is on the other.
func TestSwitchWhileATurnRuns(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "nothing", `{}`)).Hold(0, g), modeltest.Answer("好。"), modeltest.Answer("好。"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: day, Catalog: shifts(), ModelInstructions: true})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	ended := make(chan error, 1)
	go func() { _, err := s.Run(t.Context(), "一", nil); ended <- err }()
	g.Wait(t)
	goTo(t, s, night)
	g.Open()
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	say(t, s, "二")
	for i, want := range []struct {
		model string
		told  []string
	}{{day, nil}, {day, nil}, {night, []string{instead + "你是夜班。"}}} {
		p := m.Prompts()[i]
		if got := newInstructions(p.Input); p.Model != want.model || !slices.Equal(got, want.told) {
			t.Errorf("request %d asks %s, told %q; want %s, %q", i, p.Model, got, want.model, want.told)
		}
	}
	in := last(m)
	if n := len(in); in[n-1].Content[0].Text != "二" || len(newInstructions(in[n-2:n-1])) != 1 {
		t.Errorf("the new instructions are not right before the user's words: %+v", in)
	}
}

// TestSwitchAfterwards: what the model was told is in its history, and goes
// where that goes. Of a session resumed, forked, taken back or suspended,
// nobody has to remember which model it was on.
func TestSwitchAfterwards(t *testing.T) {
	store := threadstore.NewMemory(nil)
	m := always(t)
	agent := func(on string) *kcodex.Agent {
		t.Helper()
		a, err := kcodex.New(kcodex.Config{Model: m, ModelName: on, Catalog: shifts(), ModelInstructions: true, Store: store})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	check := func(what string, s *kcodex.Session, err error, want ...string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		say(t, s, "接着来")
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if got := newInstructions(last(m)); !slices.Equal(got, want) {
			t.Errorf("%s: told %q, want %q", what, got, want)
		}
	}
	s := agent(day).Start(t.Context())
	id := s.ID()
	say(t, s, "一")
	goTo(t, s, night)
	there, err := s.Run(t.Context(), "二", nil)
	if err := errors.Join(err, s.Close()); err != nil {
		t.Fatal(err)
	}
	toNight := instead + "你是夜班。"

	f, err := agent(night).Fork(t.Context(), id, kcodex.ForkParams{})
	check("forked, on the same model", f, err, toNight)
	f, err = agent(day).Fork(t.Context(), id, kcodex.ForkParams{})
	check("forked, on the first model", f, err, toNight, instead+"你是白班。")
	// The fork's file has a line that says it was on the night's model last;
	// its history has nothing of that any more.
	f, err = agent(night).Fork(t.Context(), id, kcodex.ForkParams{Before: there.TurnID})
	check("forked from before the change", f, err, toNight)
	f, err = agent(day).Fork(t.Context(), id, kcodex.ForkParams{Before: there.TurnID})
	check("forked from before the change, on the first model", f, err)

	r, err := agent(night).ResumeID(t.Context(), id)
	check("resumed", r, err, toNight)
	r, err = agent(day).ResumeID(t.Context(), id)
	check("resumed, on the first model", r, err, toNight, instead+"你是白班。")
	back, err := agent(night).Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 3})
	check("taken back to before all of that", back, err, toNight)
}

// TestSwitchSuspended: a turn suspended goes on in a process that is on
// another model.
func TestSwitchSuspended(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Answer("读完了。").Hold(0, g), modeltest.Answer("读完了。"))
	cfg := kcodex.Config{Model: m, ModelName: day, Catalog: shifts(), ModelInstructions: true, Store: threadstore.NewMemory(nil)}
	suspended(t, cfg, g, func(c *kcodex.Config) { c.ModelName = night }, kcodex.Input{kcodex.InputText("把图纸读一遍")})
	if got := newInstructions(last(m)); !slices.Equal(got, []string{instead + "你是夜班。"}) {
		t.Errorf("gone on with on another model: told %q", got)
	}
}

// TestSwitchStopped: the turn on the new model is stopped before that has said
// a word. The file says the session was on it; what counts is what the next
// request has.
func TestSwitchStopped(t *testing.T) {
	broken := errors.New("no network")
	m := modeltest.New(t, modeltest.Answer("好。"), modeltest.Fail(broken), modeltest.Answer("好。"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: day, Catalog: shifts(), ModelInstructions: true, MaxRetries: -1})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, "一")
	goTo(t, s, night)
	if _, err := s.Run(t.Context(), "二", nil); err == nil {
		t.Fatal("the turn did not fail")
	}
	say(t, s, "三")
	if got := newInstructions(last(m)); !slices.Equal(got, []string{instead + "你是夜班。"}) {
		t.Errorf("told %q", got)
	}
}

// TestSwitchNobodyKnowsWhose: the file of a session before Lesson 78 does not
// say who wrote its instructions. They may be the user's own: no model's take
// their place.
func TestSwitchNobodyKnowsWhose(t *testing.T) {
	const whose = `,"base_instructions":{"text":"你是白班。","provenance":{"type":"model","model":"gpt-6-luna"}}`
	for name, left := range map[string]string{
		"nothing of them": "",
		"only the text":   `,"base_instructions":{"text":"你是白班。"}`,
	} {
		t.Run(name, func(t *testing.T) {
			m := always(t)
			cfg := kcodex.Config{Model: m, ModelName: day, Catalog: shifts(), ModelInstructions: true, SessionsDir: filepath.Join(t.TempDir(), "sessions")}
			a, err := kcodex.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			s := a.Start(t.Context())
			say(t, s, "一")
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(s.RolloutPath())
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(b, []byte(whose)) {
				t.Fatalf("the file does not say whose its instructions are: %.600s", b)
			}
			if err := os.WriteFile(s.RolloutPath(), bytes.Replace(b, []byte(whose), []byte(left), 1), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg.ModelName = night
			if a, err = kcodex.New(cfg); err != nil {
				t.Fatal(err)
			}
			r, err := a.ResumeID(t.Context(), s.ID())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = r.Close() })
			say(t, r, "二")
			if got := newInstructions(last(m)); len(got) > 0 || firstWords(m.Prompts())[1] != "你是白班。" {
				t.Errorf("told %q in the place of instructions nobody knows the writer of", got)
			}
		})
	}
}

// TestInstructionsChanged: the program has other instructions by now. A session
// resumed on them is told, in the place of a model's as well as of its own of
// before; one resumed on none goes by those it started with.
func TestInstructionsChanged(t *testing.T) {
	for _, tt := range []struct {
		name, began string // Config.Instructions as the session starts, "": the model's
		later       []string
		want        []string
	}{
		{"others", "你是门卫。", []string{"你是保安。", "你是保安。"}, []string{instead + "你是保安。"}},
		{"others, in the place of a model's", "", []string{"你是保安。"}, []string{instead + "你是保安。"}},
		{"others for a while", "你是门卫。", []string{"你是保安。", ""}, []string{instead + "你是保安。", instead + "你是门卫。"}},
		{"others for a while, then the model's again", "", []string{"你是保安。", ""}, []string{instead + "你是保安。", instead + "你是夜班。"}},
		{"the same, with space around", "你是门卫。", []string{"\n你是门卫。\n"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := always(t)
			cfg := kcodex.Config{Model: m, ModelName: night, Catalog: shifts(), ModelInstructions: true, Store: threadstore.NewMemory(nil)}
			id := ""
			for i, text := range append([]string{tt.began}, tt.later...) {
				cfg.Instructions = text
				a, err := kcodex.New(cfg)
				if err != nil {
					t.Fatal(err)
				}
				var s *kcodex.Session
				if i == 0 {
					s = a.Start(t.Context())
					id = s.ID()
				} else if s, err = a.ResumeID(t.Context(), id); err != nil {
					t.Fatal(err)
				}
				say(t, s, "在吗")
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if got := newInstructions(last(m)); !slices.Equal(got, tt.want) {
				t.Errorf("the model was told %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSwitchSaysAddedAgain: what the user and the administrator add to the
// instructions is to win over them, and of two developer messages the later one
// does: it is said again after new ones, once, by its changed text if that
// changed too. The rules of the project are the user's voice, and are not.
func TestSwitchSaysAddedAgain(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"AGENTS.md": "测试跑 make check。"})
	m := always(t)
	cfg := kcodex.Config{Model: m, ModelName: day, Catalog: shifts(), ModelInstructions: true, Store: threadstore.NewMemory(nil),
		Cwd: dir, AgentsMD: &kcodex.AgentsMD{RootMarkers: []string{}}, DeveloperInstructions: "注释用英文写。", ManagedInstructions: "不动数据库。"}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	say(t, s, "一")
	messages := func() []codexapi.Item { // without a change of effort, say
		return slices.DeleteFunc(slices.Clone(last(m)), func(it codexapi.Item) bool { return it.Type != "message" })
	}
	before := len(messages())
	check := func(what string, s *kcodex.Session, want ...string) {
		t.Helper()
		say(t, s, "接着来")
		var got []string
		in := messages()
		for _, it := range in[before+1 : len(in)-1] { // after the last answer, before the user's words
			_, text, _ := strings.Cut(strings.TrimSpace(it.Content[0].Text), ">")
			text, _, _ = strings.Cut(text, "\n</")
			got = append(got, text[strings.LastIndex(text, "\n")+1:])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: told %q, want %q", what, got, want)
		}
		before = len(in)
	}
	goTo(t, s, night)
	check("on the other model", s, "你是夜班。", "注释用英文写。", "不动数据库。")
	check("the turn after", s)
	goTo(t, s, alsoNight)
	check("on one that is told the same", s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.DeveloperInstructions, cfg.ManagedInstructions = "注释用中文写。", ""
	if a, err = kcodex.New(cfg); err != nil {
		t.Fatal(err)
	}
	if s, err = a.ResumeID(t.Context(), s.ID()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	check("resumed on the first, with others added", s, "你是白班。", "注释用中文写。",
		"The previously provided managed developer instructions no longer apply.")
	goTo(t, s, night)
	check("and on the other, with nothing from the administrator", s, "你是夜班。", "注释用中文写。")
}

// TestSwitchTooLarge: the conversation does not fit the model the user goes
// to, which is asked nothing, and is not to be made short unasked. Back on the first, the history has what the user
// said, and nothing that was for the other.
func TestSwitchTooLarge(t *testing.T) {
	full := modeltest.Answer("好。").Completing(func(c *codexapi.Completed) { c.Usage = &codexapi.Usage{TotalTokens: 300_000} })
	m := modeltest.New(t, full, modeltest.Answer("好。"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: alsoNight, Catalog: shifts(), ModelInstructions: true,
		DeveloperInstructions: "注释用英文写。", AutoCompact: kcodex.AutoCompact{Off: true}})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, "一")
	goTo(t, s, day)
	var tooLarge *session.TooLargeError
	if _, err := s.Run(t.Context(), "二", nil); !errors.As(err, &tooLarge) {
		t.Fatalf("Run: %v, want a TooLargeError", err)
	}
	goTo(t, s, alsoNight)
	say(t, s, "三")
	var got []string
	for _, it := range last(m)[1:] {
		if it.Type == "message" {
			got = append(got, strings.TrimSpace(it.Content[0].Text))
		}
	}
	if want := []string{"<developer_instructions>\n注释用英文写。\n</developer_instructions>", "一", "好。", "二", "三"}; !slices.Equal(got, want) {
		t.Errorf("the next request has %q, want %q", got, want)
	}
}
