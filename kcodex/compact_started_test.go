//go:build unix

package kcodex_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 99: what runs on when the calls that started it are gone.

// startedIn is each time that in says what was started, without the first line,
// which it checks; and a script's notice, whole.
func startedIn(t *testing.T, in []codexapi.Item) (got []string) {
	t.Helper()
	for _, it := range in {
		if key, _ := fragment.HostKey(it); key != fragment.StartedEarlier {
			continue
		}
		head, list, _ := strings.Cut(it.Output, "\n")
		if head != "What was started before the summary, and is still there:" {
			t.Errorf("it starts %q", head)
		}
		got = append(got, list)
	}
	return got
}

// forever is a script that stores something, hands back, and runs till it is stopped.
const forever = "// @exec: {\"yield_time_ms\": 1000}\nstore(\"bad\", [1, 2, 3]);\nyield_control();\nawait new Promise(f => setTimeout(f, 600000));"

func compacts(t *testing.T, s *kcodex.Session) kcodex.Compacted {
	t.Helper()
	c, err := s.Compact(t.Context(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestStartedOutlivesSummary: a server, another below, a script, and what it stored.
// The model is told which is which once the calls are gone, and each time they are,
// and not while they are there. What is over and was read is not among it any more.
func TestStartedOutlivesSummary(t *testing.T) {
	dir, web := t.TempDir(), t.TempDir()
	stop := func(id string, session int) modeltest.Reply {
		return modeltest.Calls(modeltest.Call(id, "write_stdin", fmt.Sprintf(`{"session_id":%d,"chars":"\u0003"}`, session)))
	}
	m := &noting{Model: modeltest.New(t, startsOne("c1", dir), startsOne("c2", web), modeltest.Calls(script("c3", forever)), modeltest.Answer(wordy),
		modeltest.Answer(summary), modeltest.Answer(wordy),
		stop("c4", 1000), modeltest.Answer(wordy),
		modeltest.Answer(summary), modeltest.Answer("好。"),
		stop("c5", 1001), modeltest.Calls(waitCall("c6", `{"cell_id":"1","terminate":true}`)),
		modeltest.Calls(script("c7", `store("bad", null)`)), modeltest.Answer(wordy),
		modeltest.Answer(summary), modeltest.Answer("好。"))}
	cfg := shellConfig(m)
	cfg.Cwd, cfg.ToolMode, cfg.Tools = dir, kcodex.ToolModeCodeMode, append(cfg.Tools, kcodex.CodeMode(), kcodex.CodeModeWait())
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	server := func(id int, in string) string { return fmt.Sprintf("session %d%s: %s\n", id, in, untilFile) }
	const rest = "script cell 1: store(\"bad\", [1, 2, 3]); yield_control(); await new Promise(f => setTimeout(f, 600000));\nstored by scripts, for load: \"bad\" (7 B)"
	check := func(when string, want ...string) {
		t.Helper()
		if got := startedIn(t, m.now()); !slices.Equal(got, want) {
			t.Errorf("%s: told %q\nwant %q", when, got, want)
		}
	}

	goes := func(when string, want *kcodex.Going) {
		t.Helper()
		if got := compacts(t, s).Going; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the user is told of %+v, want %+v", when, got, want)
		}
	}

	say(t, s, "一")
	check("nothing was made short")
	goes("made short", &kcodex.Going{Commands: []int{1000, 1001}, Scripts: []int{1}, Stored: 1})
	say(t, s, "二")
	first := server(1000, "") + server(1001, " (in "+web+")") + rest
	check("made short", first)
	in := m.now()
	if i := fragment.Last(in, fragment.ConversationSummary); i < 0 || !in[i+1].IsContextOutput() {
		t.Error("it does not come right after the summary")
	}
	say(t, s, "三")
	check("a session is stopped: that is for command_sessions to say", first)
	goes("made short again", &kcodex.Going{Commands: []int{1001}, Scripts: []int{1}, Stored: 1})
	say(t, s, "四")
	check("made short again", server(1001, " (in "+web+")")+rest)
	say(t, s, "五")
	goes("all of it is over", &kcodex.Going{Stored: 1})
	say(t, s, "六")
	check("all of it is over", "stored by scripts, for load: \"bad\" (4 B)")
}

// TestStartedExited: a command came to its end while the model did other things. It
// has not been told how, and is to know that there is something to collect.
func TestStartedExited(t *testing.T) {
	dir := t.TempDir()
	m := &noting{Model: modeltest.New(t, startsOne("c1", dir), modeltest.Answer(wordy), modeltest.Answer(summary), modeltest.Answer("好。"))}
	cfg := shellConfig(m)
	cfg.Cwd = dir
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, "一")
	ends(t, s, dir)
	if got, want := compacts(t, s).Going, (&kcodex.Going{Commands: []int{1000}}); !reflect.DeepEqual(got, want) {
		t.Errorf("the user is told of %+v, want %+v", got, want)
	}
	say(t, s, "二")
	if got, want := startedIn(t, m.now()), []string{"session 1000, exited, poll to collect: " + untilFile}; !slices.Equal(got, want) {
		t.Errorf("told %q\nwant %q", got, want)
	}
}

// TestStartedAsMessage: for a server that takes no output without a call it is a
// message of the user's, between marks; one who does not want the model told of
// commands has them left out.
func TestStartedAsMessage(t *testing.T) {
	dir := t.TempDir()
	m := &noting{Model: modeltest.New(t, startsOne("c1", dir), modeltest.Calls(script("c2", forever)), modeltest.Answer(wordy), modeltest.Answer(summary), modeltest.Answer("好。"), modeltest.Answer("好。"))}
	cfg := shellConfig(m)
	cfg.Cwd, cfg.ToolMode, cfg.Tools = dir, kcodex.ToolModeCodeMode, append(cfg.Tools, kcodex.CodeMode(), kcodex.CodeModeWait())
	cfg.Features = map[string]bool{"untrusted_as_tool_output": false, "command_sessions_world_state": false}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, "一")
	compacts(t, s)
	say(t, s, "二")
	want := "<external_started_earlier>What was started before the summary, and is still there:\nscript cell 1: store("
	if !slices.ContainsFunc(m.now(), func(it codexapi.Item) bool {
		return it.Type == "message" && it.Role == "user" && strings.HasPrefix(it.Content[0].Text, want)
	}) {
		t.Errorf("no message starts %q", want)
	}
	if slices.ContainsFunc(m.now(), codexapi.Item.IsContextOutput) {
		t.Error("it is a tool's output as well")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	say(t, opened(t)(a.ResumeID(t.Context(), s.ID())), "三")
	if in := m.now(); slices.ContainsFunc(in, codexapi.Item.IsContextOutput) || !slices.ContainsFunc(in, func(it codexapi.Item) bool {
		return it.Type == "message" && it.Role == "user" && strings.HasPrefix(it.Content[0].Text, "<external_started_earlier>Nothing that was started before the summary")
	}) {
		t.Error("resumed, it is not told in a message that nothing of it is there")
	}
}

// TestStartedNoWait: the next model gets no scripts, and no wait. It is told that it
// has none: the script goes on all the same, and another model may ask.
func TestStartedNoWait(t *testing.T) {
	all := models.BundledCatalog()
	for i := range all.Models {
		if all.Models[i].Slug == "gpt-6.1-sol" {
			all.Models[i].ToolMode = kcodex.ToolModeDirect
		}
	}
	m := &noting{Model: modeltest.New(t, modeltest.Calls(script("c1", forever)), modeltest.Answer(wordy), modeltest.Answer(summary), modeltest.Answer("好。"))}
	cfg := shellConfig(m)
	cfg.Catalog, cfg.Tools = &all, append(cfg.Tools, kcodex.CodeMode(), kcodex.CodeModeWait())
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, "一")
	if _, err := s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: kcodex.Value("gpt-6.1-sol")}); err != nil {
		t.Fatal(err)
	}
	compacts(t, s)
	say(t, s, "二")
	if got := startedIn(t, m.now()); len(got) != 1 || !strings.HasPrefix(got[0], "wait is unavailable with the current tool set.\nscript cell 1: ") {
		t.Errorf("told %q", got)
	}
}

// TestStartedNothingNew: with nothing said since the summary there is nothing to
// make short, though something runs.
func TestStartedNothingNew(t *testing.T) {
	dir := t.TempDir()
	m := modeltest.New(t, startsOne("c1", dir), modeltest.Answer(wordy), modeltest.Answer(summary))
	a, err := kcodex.New(shellConfig(m))
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, "一")
	compacts(t, s)
	if _, err := s.Compact(t.Context(), "", nil); err == nil || !strings.Contains(err.Error(), "nothing was said yet") {
		t.Errorf("made short twice in a row: %v", err)
	}
}

// goneIn is how often in says that nothing of what was started is there any more, and
// whether that is the last it says of it.
func goneIn(in []codexapi.Item) (n int, last bool) {
	for _, it := range in {
		if key, _ := fragment.HostKey(it); key != fragment.StartedEarlier {
			continue
		}
		if last = strings.HasPrefix(it.Output, "Nothing that was started before the summary is there any more"); last {
			n++
		}
	}
	return n, last
}

// TestStartedGone: the session is closed after the summary, and what it had going stops
// with that. Resumed, the model is told, once, before the user's words; so it is in a
// fork, which has none of it while the first goes on. What is started from there on is
// what a later summary speaks of, and a script has a number no other had, though the one
// that had the last is in no call any more.
func TestStartedGone(t *testing.T) {
	dir := t.TempDir()
	m := &noting{Model: modeltest.New(t, startsOne("c1", dir), modeltest.Calls(script("c2", `text(1)`)), modeltest.Calls(script("c3", forever)), modeltest.Answer(wordy),
		modeltest.Answer(summary), modeltest.Answer("好。"), modeltest.Answer("好。"), modeltest.Answer("好。"),
		modeltest.Calls(script("c4", forever)), modeltest.Answer(wordy),
		modeltest.Answer(summary), modeltest.Answer("好。"))}
	cfg := shellConfig(m)
	cfg.Cwd, cfg.ToolMode, cfg.Tools = dir, kcodex.ToolModeCodeMode, append(cfg.Tools, kcodex.CodeMode(), kcodex.CodeModeWait())
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	check := func(when string, wantGone int, wantLast bool) {
		t.Helper()
		if n, last := goneIn(m.now()); n != wantGone || last != wantLast {
			t.Errorf("%s: told %d times that it is gone, and last %v; want %d, %v", when, n, last, wantGone, wantLast)
		}
		in := m.now()
		if words := in[len(in)-1]; words.Role != "user" && !words.IsToolOutput() {
			t.Errorf("%s: the request ends in %+v", when, words)
		}
	}
	say(t, s, "一")
	compacts(t, s)

	f := opened(t)(a.Fork(t.Context(), s.ID(), kcodex.ForkParams{}))
	say(t, f, "分出来的")
	check("forked, while the first goes on", 1, true)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	say(t, s, "二")
	check("the first", 0, false)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = opened(t)(a.ResumeID(t.Context(), s.ID()))
	say(t, s, "三")
	check("resumed", 1, true)
	say(t, s, "四")
	check("the turn after", 1, true)
	if got := s.RunningScripts(); !slices.Equal(got, []int{3}) {
		t.Errorf("the scripts that run: %v; 1 and 2 were in the long conversation", got)
	}
	compacts(t, s)
	say(t, s, "五")
	check("made short again", 0, false)
	if got := startedIn(t, m.now()); len(got) != 1 || !strings.HasPrefix(got[0], "script cell 3: ") || strings.Contains(got[0], "session") {
		t.Errorf("made short again, told %q", got)
	}
}
