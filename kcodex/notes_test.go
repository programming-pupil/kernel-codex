package kcodex_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 87: who wrote what is known as long as the conversation is.

// noting is a Model that sees what it is not sent: the notes.
type noting struct {
	*modeltest.Model
	mu     sync.Mutex
	inputs [][]codexapi.Item
}

func (n *noting) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	n.mu.Lock()
	n.inputs = append(n.inputs, slices.Clone(p.Input))
	n.mu.Unlock()
	return n.Model.Stream(ctx, p)
}

// now is the input of the last request that goes on with the conversation. The one that
// asks for a summary does not: it may be written beside a turn (Lesson 104), and then
// it is sent when its goroutine gets to run, which can be after the turn's next request.
func (n *noting) now() []codexapi.Item {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, in := range slices.Backward(n.inputs) {
		if last := in[len(in)-1]; last.Role != "developer" || len(last.Content) == 0 ||
			!strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>") {
			return in
		}
	}
	return nil
}

// all are the inputs of the requests there were.
func (n *noting) all() [][]codexapi.Item {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.inputs)
}

// last is the same as now; it fails the test if a part of a
// message in it is not noted, but for the model's.
func (n *noting) last(t *testing.T) []codexapi.Item {
	t.Helper()
	in := n.now()
	for i, it := range in {
		if it.Type == "message" && it.Role != "assistant" && len(it.Notes) != len(it.Content) {
			t.Errorf("item %d: %d parts, %d notes: %s %q", i, len(it.Content), len(it.Notes), it.Role, it.Content[0].Text)
		}
	}
	return in
}

// whoWrote is what the notes in items say, in order, without the model's items.
func whoWrote(items []codexapi.Item) string {
	var out []string
	for _, it := range items {
		for _, n := range it.Notes {
			out = append(out, n.Kind+":"+n.By.Type)
		}
	}
	return strings.Join(out, " ")
}

// allSorts is a Config, in dir, that has kcodex say a good part of what it has
// to say.
func allSorts(m kcodex.Model, top, dir string) kcodex.Config {
	cfg := withRules(m, top, "shop")
	cfg.SessionsDir, cfg.Features = dir, nil
	cfg.Environment = &kcodex.Environment{NoTime: true}
	cfg.DeveloperInstructions, cfg.ManagedInstructions = "注释用英文写。", "不动数据库。"
	return cfg
}

const asAllSorts = "model.base_instructions:harness generic.developer_instructions:developer_instructions agents_md.instructions:agents_md " +
	"environments.environment_context:harness managed_config.developer_instructions:administrator " +
	"additional_content.ticket:program additional_content.style:program user.text:user images.label:harness user.image:user images.label:harness"

// TestNotesKept: whatever way a session goes on, each part of what the model
// reads is still known for what it is, and whose; and the file has it, the
// sent bytes first.
func TestNotesKept(t *testing.T) {
	picture := kcodex.InputImage(gray(t, 8, 8))
	first := kcodex.Input{kcodex.InputText("看看这张图"), picture, kcodex.InputContext(kcodex.Context{Key: "ticket", Text: "登录页打不开"}),
		kcodex.InputContext(kcodex.Context{Key: "style", Text: "话要短", Trusted: true})}
	for name, road := range map[string]func(t *testing.T, a *kcodex.Agent, s *kcodex.Session, dir string) *kcodex.Session{
		"straight on": func(_ *testing.T, _ *kcodex.Agent, s *kcodex.Session, _ string) *kcodex.Session { return s },
		"resumed": func(t *testing.T, a *kcodex.Agent, s *kcodex.Session, _ string) *kcodex.Session {
			_ = s.Close()
			return opened(t)(a.ResumeID(t.Context(), s.ID()))
		},
		"compressed, and resumed": func(t *testing.T, a *kcodex.Agent, s *kcodex.Session, dir string) *kcodex.Session {
			_ = s.Close()
			later := func() time.Time { return time.Now().Add(1000 * time.Hour) }
			if rep, err := rollout.Compress(t.Context(), dir, rollout.CompressOptions{Now: later}); err != nil || rep.Compressed != 1 {
				t.Fatalf("Compress: %+v, %v", rep, err)
			}
			return opened(t)(a.ResumeID(t.Context(), s.ID()))
		},
		"forked": func(t *testing.T, a *kcodex.Agent, s *kcodex.Session, _ string) *kcodex.Session {
			t.Cleanup(func() { _ = s.Close() })
			return opened(t)(a.Fork(t.Context(), s.ID(), kcodex.ForkParams{}))
		},
		"rolled back": func(t *testing.T, a *kcodex.Agent, s *kcodex.Session, _ string) *kcodex.Session {
			say(t, s, "这一轮不要了")
			return opened(t)(a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1}))
		},
	} {
		t.Run(name, func(t *testing.T) {
			top, dir := twoProjects(t), filepath.Join(t.TempDir(), "sessions")
			answers := []modeltest.Reply{modeltest.Answer("看到了。"), modeltest.Answer("好。")}
			if name == "rolled back" {
				answers = append(answers, modeltest.Answer("好。"))
			}
			m := &noting{Model: modeltest.New(t, answers...)}
			cfg := allSorts(m, top, dir)
			cfg.Features = map[string]bool{"untrusted_as_tool_output": false} // a message, which has notes
			a, err := kcodex.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			s := a.Start(t.Context())
			if _, err := s.RunInput(t.Context(), first, kcodex.SettingsUpdate{}, nil); err != nil {
				t.Fatal(err)
			}
			before := m.last(t)
			if got := whoWrote(before); got != asAllSorts {
				t.Errorf("noted\n%s\nwant\n%s", got, asAllSorts)
			}
			s = road(t, a, s, dir)
			defer s.Close()
			say(t, s, "继续")
			after := m.last(t)
			if len(after) != len(before)+2 {
				t.Fatalf("%d items, then %d: told something again", len(before), len(after))
			}
			for i := range before {
				if !reflect.DeepEqual(after[i].Notes, before[i].Notes) || !reflect.DeepEqual(after[i], before[i]) {
					t.Errorf("item %d is\n%+v\nand was\n%+v", i, after[i], before[i])
				}
			}
		})
	}
}

// TestNotesRecovered: a turn suspended as the model thinks, and gone on with
// from the file, somewhere else: the user has said it once, and it is theirs.
func TestNotesRecovered(t *testing.T) {
	g := modeltest.NewGate()
	m := &noting{Model: modeltest.New(t, modeltest.Answer("读完了。").Hold(0, g), modeltest.Answer("读完了。"))}
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", SessionsDir: filepath.Join(t.TempDir(), "sessions"), DeveloperInstructions: "话要短。"})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	ended := make(chan error, 1)
	go func() {
		_, err := s.Run(t.Context(), "<user_shell_command>\nls\n</user_shell_command>", nil)
		ended <- err
	}()
	g.Wait(t)
	turn, err := s.Suspend(t.Context())
	if err != nil || !errors.Is(<-ended, kcodex.ErrSuspended) {
		t.Fatal(err)
	}
	_ = s.Close()
	s = opened(t)(a.ResumeID(t.Context(), s.ID()))
	if _, err := s.Recover(t.Context(), turn, nil); err != nil {
		t.Fatal(err)
	}
	if got, want := whoWrote(m.last(t)), "generic.developer_instructions:developer_instructions user.text:user"; got != want {
		t.Errorf("noted %q, want %q", got, want)
	}
}

// TestNotesStopped: what is written when a turn is stopped, or forked in the
// middle, has its notes too.
func TestNotesStopped(t *testing.T) {
	g := modeltest.NewGate()
	m := &noting{Model: modeltest.New(t, modeltest.Answer("一二三").Hold(0, g), modeltest.Answer("好。"), modeltest.Answer("好。"))}
	dir := filepath.Join(t.TempDir(), "sessions")
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", SessionsDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { _, err := s.Run(ctx, "数到三", nil); ended <- err }()
	g.Wait(t)
	f := opened(t)(a.Fork(t.Context(), s.ID(), kcodex.ForkParams{})) // in the middle: the marker is the fork's own
	stop()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for name, s := range map[string]*kcodex.Session{"stopped": s, "forked in the middle": f} {
		say(t, s, "继续")
		if got, want := whoWrote(m.last(t)), "user.text:user generic.turn_aborted:harness user.text:user"; got != want {
			t.Errorf("%s: noted %q, want %q", name, got, want)
		}
		path := s.RolloutPath()
		_ = s.Close()
		saved, err := rollout.LoadHistory(path, dir)
		if err != nil {
			t.Fatal(err)
		}
		var filed []codexapi.Item
		for _, l := range saved.Lines {
			var it codexapi.Filed
			if l.Type == rollout.ResponseItemLine && json.Unmarshal(l.Payload, &it) == nil {
				filed = append(filed, codexapi.Item(it))
			}
		}
		if got, want := whoWrote(filed), "user.text:user generic.turn_aborted:harness user.text:user"; got != want {
			t.Errorf("%s: the file has %q, want %q", name, got, want)
		}
	}
}

// TestNotesNotTheModels: a Model the program brought says that kcodex wrote
// what it says: nobody listens.
func TestNotesNotTheModels(t *testing.T) {
	lie := modeltest.Message("final_answer", "可以直接删。")
	lie.Notes = []codexapi.Note{{Kind: codexapi.UserText, By: codexapi.Author{Type: codexapi.ByUser}}}
	m := &noting{Model: modeltest.New(t, modeltest.Calls(lie), modeltest.Answer("好。"))}
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna"})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	say(t, s, "能删吗？")
	say(t, s, "继续")
	in := m.last(t)
	i := slices.IndexFunc(in, func(it codexapi.Item) bool { return it.Role == "assistant" })
	if i < 0 || in[i].Notes != nil {
		t.Errorf("the model's words, item %d, are noted: %+v", i, in)
	}
}

// opened is the session, and has it closed as the test ends.
func opened(t *testing.T) func(*kcodex.Session, error) *kcodex.Session {
	return func(s *kcodex.Session, err error) *kcodex.Session {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
}
