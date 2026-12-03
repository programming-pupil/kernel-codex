package session

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 23: the settings change while the session runs.

// asked is the model and the effort of each prompt m received, in one
// line each: "gpt-6-luna/" for no effort.
func asked(m *modeltest.Model) []string {
	var got []string
	for _, p := range m.Prompts() {
		effort := ""
		if p.Reasoning != nil {
			effort = p.Reasoning.Effort
		}
		got = append(got, p.Model+"/"+effort)
	}
	return got
}

// startTurn starts a turn and waits for its end.
func startTurn(t *testing.T, s *Session, text string) {
	t.Helper()
	r, err := s.StartTurn(t.Context(), text)
	if err != nil || r.TurnID == "" {
		t.Fatalf("StartTurn(%q): %+v, %v", text, r, err)
	}
	complete(t, s, r.TurnID)
}

// TestUpdateSettingsNextTurn: a change while a turn runs is for the turns
// after it. The turn running asks for its model and its effort again in
// its second request, after the tool call; the next turn asks for the new
// ones. SettingsApplied, with the change's id, says what is in force: all
// the settings, the ones the change left too.
func TestUpdateSettingsNextTurn(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t,
		modeltest.Items(modeltest.Call("c1", "lookup", `{}`)).Hold(0, g), modeltest.Answer("一。"), // the first turn: two requests
		modeltest.Answer("二。"))
	cfg := config(m)
	cfg.Engine.Reasoning = &codexapi.Reasoning{Effort: "medium"}
	s := Start(t.Context(), cfg)
	next(t, s) // SessionConfigured
	r, err := s.StartTurn(t.Context(), "第一轮")
	if err != nil {
		t.Fatal(err)
	}
	g.Wait(t) // the turn's first request is out, its reply held
	st, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value("gpt-5.5"), Effort: Value("low")})
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{Model: "gpt-5.5", Effort: "low", Approval: ApprovalOnRequest}
	if st != want || s.Settings() != want {
		t.Errorf("UpdateSettings: %+v, in force %+v, want %+v", st, s.Settings(), want)
	}
	g.Open()
	var applied []Event
	for {
		ev := next(t, s)
		if _, ok := ev.Msg.(SettingsApplied); ok {
			applied = append(applied, ev)
		}
		if _, ok := ev.Msg.(TurnComplete); ok && ev.ID == r.TurnID {
			break
		}
	}
	if len(applied) != 1 || applied[0].ID != "2" || applied[0].Msg.(SettingsApplied).Settings != want {
		t.Errorf("SettingsApplied: %+v, want one, id 2, %+v", applied, want)
	}
	startTurn(t, s, "第二轮")
	if got, want := asked(m), []string{"gpt-6-luna/medium", "gpt-6-luna/medium", "gpt-5.5/low"}; !slices.Equal(got, want) {
		t.Errorf("asked for %q, want %q", got, want)
	}
}

// TestUpdateSettingsSparse: a change leaves what it does not name. The
// effort set by one client stays when another picks a model; then it is
// cleared, and the request carries no reasoning at all.
func TestUpdateSettingsSparse(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	s := Start(t.Context(), config(m))
	for _, u := range []SettingsUpdate{{Effort: Value("high")}, {Model: Value("gpt-5.5")}} {
		if _, err := s.UpdateSettings(t.Context(), u); err != nil {
			t.Fatal(err)
		}
	}
	startTurn(t, s, "第一轮")
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Effort: Value("")}); err != nil {
		t.Fatal(err)
	}
	startTurn(t, s, "第二轮")
	if got, want := asked(m), []string{"gpt-5.5/high", "gpt-5.5/"}; !slices.Equal(got, want) {
		t.Errorf("asked for %q, want %q", got, want)
	}
	if p := m.Prompts()[1]; p.Reasoning != nil {
		t.Errorf("no effort: reasoning %+v, want none", p.Reasoning)
	}
}

// TestUpdateSettingsRefused: a change kcodex's rules or the session's
// Check refuse changes nothing, not even the fields that were good; the
// error says why, and only the one who asked hears of it: no event. A
// change that is good after them is SettingsApplied, the first event since
// SessionConfigured.
func TestUpdateSettingsRefused(t *testing.T) {
	cfg := config(modeltest.New(t))
	cfg.Check = func(st Settings) error {
		if st.Model == "gpt-x" {
			return errors.New(`model "gpt-x" is not allowed here`)
		}
		return nil
	}
	s := Start(t.Context(), cfg)
	next(t, s) // SessionConfigured
	before := s.Settings()
	for _, c := range []struct {
		update SettingsUpdate
		says   string
	}{
		{SettingsUpdate{Model: Value("gpt-x"), Effort: Value("high")}, `invalid settings: model "gpt-x" is not allowed here`},
		{SettingsUpdate{Effort: Value("high"), Cwd: Value("work")}, `invalid settings: cwd "work" is not an absolute path`},
	} {
		st, err := s.UpdateSettings(t.Context(), c.update)
		if !errors.Is(err, ErrSettings) || err.Error() != c.says {
			t.Errorf("UpdateSettings(%v): %v, want %q", c.update, err, c.says)
		}
		if st != (Settings{}) || s.Settings() != before {
			t.Errorf("UpdateSettings(%v): %+v, in force %+v, want %+v", c.update, st, s.Settings(), before)
		}
	}
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value("gpt-5.5")}); err != nil {
		t.Fatal(err)
	}
	if ev := next(t, s); ev.ID != "3" || ev.Msg != (SettingsApplied{Settings: Settings{Model: "gpt-5.5", Approval: ApprovalOnRequest}}) {
		t.Errorf("next event: %s %+v, want 3 SettingsApplied", ev.ID, ev.Msg)
	}
}

// TestUpdateSettingsAfterInput: input submitted before a change starts its
// turn with the settings as they were, even when the loop gets to the
// input late. Here the loop holds the input while it waits for turn 1,
// which has had its last look and is letting go of its room; the change
// comes meanwhile, and waits in the queue, behind the input. A change made
// at once, outside the loop, would land first: the second turn would ask
// for the model of a change submitted after it.
func TestUpdateSettingsAfterInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"))
		releasing, letGo := make(chan struct{}), make(chan struct{})
		cfg := config(m)
		cfg.Admit = lastLookWindow(releasing, letGo)
		s := Start(t.Context(), cfg)
		if _, err := s.StartTurn(t.Context(), "第一轮"); err != nil {
			t.Fatal(err)
		}
		<-releasing
		second := make(chan TurnStart, 1)
		go func() {
			r, _ := s.StartTurn(t.Context(), "第二轮")
			second <- r
		}()
		synctest.Wait() // the loop holds input 2, waiting for turn 1 to report
		updated := make(chan error, 1)
		go func() {
			_, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value("gpt-5.5")})
			updated <- err
		}()
		synctest.Wait() // change 3 is in the queue, behind input 2
		close(letGo)
		r := <-second
		if err := <-updated; err != nil {
			t.Fatal(err)
		}
		complete(t, s, r.TurnID)
		startTurn(t, s, "第三轮")
		if got, want := asked(m), []string{"gpt-6-luna/", "gpt-6-luna/", "gpt-5.5/"}; !slices.Equal(got, want) {
			t.Errorf("asked for %q, want %q", got, want)
		}
	})
}

// TestUpdateSettingsCwd: a user shell command runs in the cwd in force as
// its turn starts.
func TestUpdateSettingsCwd(t *testing.T) {
	dir := t.TempDir()
	s := Start(t.Context(), config(modeltest.New(t)))
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Cwd: Value(dir)}); err != nil {
		t.Fatal(err)
	}
	id, err := s.Submit(t.Context(), RunUserShellCommand{Command: "pwd -P"})
	if err != nil {
		t.Fatal(err)
	}
	var done ShellDone
	for {
		ev := next(t, s)
		if d, ok := ev.Msg.(ShellDone); ok && ev.ID == id {
			done = d
			break
		}
	}
	real, err := filepath.EvalSymlinks(dir) // macOS: /var is /private/var
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(done.Output); done.ExitCode != 0 || got != real {
		t.Errorf("pwd: %d %q, want 0 %q", done.ExitCode, got, real)
	}
}

// TestStartTurnWith: settings that come with the input are in force as
// the turn starts: SettingsApplied, with the turn's id, right before
// TurnStarted; the turn asks for the new model, and so does the next.
func TestStartTurnWith(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	s := Start(t.Context(), config(m))
	next(t, s) // SessionConfigured
	r, err := s.StartTurnWith(t.Context(), "第一轮", SettingsUpdate{Model: Value("gpt-5.5"), Effort: Value("low")})
	if err != nil || r.TurnID != "1" {
		t.Fatalf("StartTurnWith: %+v, %v", r, err)
	}
	got := upTo(t, s, r.TurnID)
	if want := []string{"1 session.SettingsApplied", "1 session.TurnStarted"}; !slices.Equal(got[:2], want) {
		t.Errorf("events: %q, want %q first", got, want)
	}
	startTurn(t, s, "第二轮")
	if got, want := asked(m), []string{"gpt-5.5/low", "gpt-5.5/low"}; !slices.Equal(got, want) {
		t.Errorf("asked for %q, want %q", got, want)
	}
}

// TestStartTurnWithBusy: a turn runs. Changing the settings, then starting
// a turn, changes the settings and starts no turn: the user picked a
// model for a message that never went. StartTurnWith starts no turn and
// changes nothing: the input and its settings go together, or not at all.
func TestStartTurnWithBusy(t *testing.T) {
	g := modeltest.NewGate()
	s := Start(t.Context(), config(modeltest.New(t, modeltest.Answer("一。").Hold(0, g))))
	next(t, s) // SessionConfigured
	if _, err := s.StartTurn(t.Context(), "第一轮"); err != nil {
		t.Fatal(err)
	}
	g.Wait(t)
	before := s.Settings()

	r, err := s.StartTurnWith(t.Context(), "用 gpt-5.5 回答", SettingsUpdate{Model: Value("gpt-5.5")})
	if err != nil || r.NotStarted != NotIdle || r.Running != "1" {
		t.Errorf("StartTurnWith: %+v, %v, want not idle, 1 running", r, err)
	}
	if s.Settings() != before {
		t.Errorf("StartTurnWith, no turn: settings %+v, want %+v", s.Settings(), before)
	}

	// The same, in two steps.
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value("gpt-5.5")}); err != nil {
		t.Fatal(err)
	}
	if r, err := s.StartTurn(t.Context(), "用 gpt-5.5 回答"); err != nil || r.NotStarted != NotIdle {
		t.Errorf("StartTurn: %+v, %v, want not idle", r, err)
	}
	if got := s.Settings().Model; got != "gpt-5.5" {
		t.Errorf("two steps: model %q, want gpt-5.5, with no turn to show for it", got)
	}
	got := describeAll(queued(s))
	if slices.Contains(got, "2 session.SettingsApplied") || !slices.Contains(got, "3 session.SettingsApplied") {
		t.Errorf("events: %q, want SettingsApplied for 3, the change alone, and none for 2", got)
	}
	g.Open()
}

// TestStartTurnWithRefused: a change that is refused takes the input down
// with it: no turn, the error says why, and the input never reaches the
// history: the next turn's model does not read it.
func TestStartTurnWithRefused(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好。"))
	s := Start(t.Context(), config(m))
	next(t, s) // SessionConfigured
	r, err := s.StartTurnWith(t.Context(), "删掉所有文件", SettingsUpdate{Approval: Value("sometimes")})
	if !errors.Is(err, ErrSettings) || r != (TurnStart{}) {
		t.Fatalf("StartTurnWith: %+v, %v, want ErrSettings", r, err)
	}
	if got := describeAll(queued(s)); len(got) != 0 {
		t.Errorf("events: %q, want none", got)
	}
	startTurn(t, s, "在吗")
	if got := items(m.Prompts()[0].Input); slices.ContainsFunc(got, func(it string) bool { return strings.Contains(it, "删掉") }) {
		t.Errorf("the refused input reached the model: %q", got)
	}
}

// TestStartOrSteerWith: input steered into a running turn reaches that
// turn's model; the settings that came with it are for the turns after.
// SettingsApplied carries the submission's id; the answer, the turn's.
func TestStartOrSteerWith(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t,
		modeltest.Items(modeltest.Call("c1", "lookup", `{}`)).Hold(0, g), modeltest.Answer("一。"), // the first turn: two requests
		modeltest.Answer("二。"))
	cfg := config(m)
	cfg.Engine.Reasoning = &codexapi.Reasoning{Effort: "medium"}
	s := Start(t.Context(), cfg)
	next(t, s) // SessionConfigured
	if _, err := s.StartTurn(t.Context(), "第一轮"); err != nil {
		t.Fatal(err)
	}
	g.Wait(t)
	r, err := s.StartOrSteerWith(t.Context(), "顺便换成 gpt-5.5", SettingsUpdate{Model: Value("gpt-5.5"), Effort: Value("high")})
	if err != nil || r != (TurnStart{TurnID: "1", Steered: true}) {
		t.Fatalf("StartOrSteerWith: %+v, %v, want steered into 1", r, err)
	}
	g.Open()
	got := upTo(t, s, "1")
	if !slices.Contains(got, "2 session.SettingsApplied") {
		t.Errorf("events: %q, want SettingsApplied for 2", got)
	}
	startTurn(t, s, "第二轮")
	if got, want := asked(m), []string{"gpt-6-luna/medium", "gpt-6-luna/medium", "gpt-5.5/high"}; !slices.Equal(got, want) {
		t.Errorf("asked for %q, want %q", got, want)
	}
	if got := items(m.Prompts()[1].Input); !slices.ContainsFunc(got, func(it string) bool { return strings.Contains(it, "顺便换成") }) {
		t.Errorf("the second request of turn 1: %q, want the steered input in it", got)
	}
}
