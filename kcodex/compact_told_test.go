//go:build unix

package kcodex_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 95: what kcodex tells the model besides the user's words goes by what
// the conversation says it was told (Lessons 80 to 87). The conversation made
// short, it was told none of it.

// besides is what a request says that the user did not, nor the model: for each
// item what it is, and all of it, without the instructions, the summary, and
// what is before that.
func besides(t *testing.T, in []codexapi.Item) (kinds, whole []string) {
	t.Helper()
	in = in[1+fragment.Last(in, fragment.ConversationSummary):]
	for _, it := range in {
		k, _ := fragment.KindOf(it)
		if k == fragment.Instructions || userinput.ByUser(it) || it.Role == "assistant" || it.IsToolCall() || it.IsToolOutput() || it.Type == "configuration_update" {
			continue
		}
		b, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		name := string(k)
		if key, ok := fragment.HostKey(it); ok {
			name = key
		} else if name == "" {
			name = it.Type
		}
		kinds, whole = append(kinds, name), append(whole, string(b))
	}
	return kinds, whole
}

// TestCompactTellsAgain: a session is told all there is to tell; the user goes to
// another directory, with other rules; a command is left running. After the
// summary the model is told everything once, as it is now: what a new session
// there is told, item for item, but for what the program brought, which is there from
// before (Lesson 100); that the command runs, and which it is. The turn after that is told
// nothing.
func TestCompactTellsAgain(t *testing.T) {
	top, work := twoProjects(t), t.TempDir()
	m := &noting{Model: modeltest.New(t, startsOne("c1", work), modeltest.Answer(wordy), modeltest.Answer(wordy), modeltest.Answer(summary),
		modeltest.Answer("好。"), modeltest.Answer("好。"), modeltest.Answer("好。"))}
	cfg := allSorts(m, top, filepath.Join(t.TempDir(), "sessions"))
	cfg.Environment = &kcodex.Environment{}
	cfg.TimeReminder, cfg.Clock = time.Hour, &wall{at: evening}
	cfg.Tools, cfg.BypassApprovals = []kcodex.Tool{kcodex.ExecCommand(), kcodex.WriteStdin()}, true
	cfg.Features = map[string]bool{"command_sessions_world_state": true, "untrusted_as_tool_output": false}
	cfg.ToolSearchFrom = 1
	cfg.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
		return kcodex.ToolResult{}, nil
	}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	stock := kcodex.DynamicFunction("stock", "How much is left.", `{"type":"object","properties":{},"additionalProperties":false}`)
	stock.DeferLoading = true
	looked := kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{kcodex.DynamicNamespace("depot", "The depot.", stock)}}
	ask := func(s *kcodex.Session, words string) {
		t.Helper()
		in := kcodex.Input{kcodex.InputText(words), kcodex.InputContext(kcodex.Context{Key: "ticket", Text: "打不开"})}
		if _, err := s.RunInput(t.Context(), in, kcodex.SettingsUpdate{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	there := kcodex.SettingsUpdate{Cwd: kcodex.Value(filepath.Join(top, "blog"))}

	s := opened(t)(a.StartWith(t.Context(), looked))
	ask(s, "一")
	if _, err := s.UpdateSettings(t.Context(), there); err != nil {
		t.Fatal(err)
	}
	ask(s, "二")
	if _, err := s.Compact(t.Context(), "", nil); err != nil {
		t.Fatal(err)
	}
	ask(s, "三")
	kinds, got := besides(t, m.last(t))
	if want := []string{"started_earlier", "additional_tools", "developer_instructions", "tools", "agents_md", "environment_context", "command_sessions",
		"managed_developer_instructions", "current_time_reminder"}; !slices.Equal(kinds, want) {
		t.Errorf("told again: %q, want %q", kinds, want)
	}
	ask(s, "四")
	if kinds, whole := besides(t, m.last(t)); len(whole) != len(got) {
		t.Errorf("the turn after is told %q", kinds)
	}

	fresh := opened(t)(a.StartWith(t.Context(), looked))
	if _, err := fresh.UpdateSettings(t.Context(), there); err != nil {
		t.Fatal(err)
	}
	ask(fresh, "三")
	_, first := besides(t, m.last(t))
	runs := slices.DeleteFunc(slices.Clone(got), func(s string) bool { return slices.Contains(first, s) })
	if len(runs) != 2 || !strings.Contains(runs[0], "session 1000 ") || !strings.Contains(runs[1], itRuns) || len(got) != len(first)-1+2 { // which one it is: Lesson 99
		t.Errorf("after the summary the model is told\n%s\na new session is told\n%s", strings.Join(got, "\n"), strings.Join(first, "\n"))
	}
	ends(t, s, work)
}

// TestCompactTellsTools: the program's tools are others by the time the
// conversation is made short. They are declared after the summary, all of them and
// each once, as to a new session with those tools; to a model that has them by
// itself, one that finds them in exec, and one with tools at the head of the
// request, which are there whatever the conversation is.
func TestCompactTellsTools(t *testing.T) {
	for name, tt := range map[string]struct {
		model    string
		tools    []kcodex.Tool
		features map[string]bool
		n        int // items that tell of tools
	}{
		"in the input": {"gpt-6-luna", []kcodex.Tool{kcodex.UpdatePlan()}, nil, 1},
		"in exec":      {"gpt-6-luna", []kcodex.Tool{kcodex.CodeMode(), kcodex.Sleep()}, inPieces, 1},
		"at the head":  {"gpt-5.5", []kcodex.Tool{kcodex.UpdatePlan()}, nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			m := &noting{Model: modeltest.New(t, modeltest.Answer(wordy), modeltest.Answer(wordy), modeltest.Answer(summary), modeltest.Answer("好。"), modeltest.Answer("好。"))}
			a, err := kcodex.New(kcodex.Config{Model: m, ModelName: tt.model, Tools: tt.tools, Features: tt.features, RunDynamicTool: ranIt})
			if err != nil {
				t.Fatal(err)
			}
			s := opened(t)(a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{till()}}))
			say(t, s, "一")
			replaceTools(t, s, closed())
			say(t, s, "二")
			if _, err := s.Compact(t.Context(), "", nil); err != nil {
				t.Fatal(err)
			}
			say(t, s, "三")
			_, got := besides(t, m.last(t))
			fresh := opened(t)(a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{closed()}}))
			say(t, fresh, "三")
			if _, want := besides(t, m.last(t)); len(want) != tt.n || !slices.Equal(got, want) {
				t.Errorf("after the summary the model is told\n%s\na new session is told\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			ps := m.Prompts()
			if a, b := given(t, ps[3]), given(t, ps[4]); !slices.Equal(a, b) {
				t.Errorf("after the summary the model has %q, in a new session %q", a, b)
			}
		})
	}
}
