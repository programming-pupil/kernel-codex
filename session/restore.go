package session

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/declared"
	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/promptcache"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 39: a session goes on from its file. Its history is the items
// of the file, in their order: the model reads on from where it was. The
// rest it goes on from is in the events written beside them: the model
// that answered last and the usage of its reply (Lesson 35), the last
// settings written, the ids its turns were given. Codex reads the same
// back as it resumes a thread (record_initial_history and
// apply_rollout_reconstruction, core/src/session/).
//
// A file may end in the middle of a turn: the process was killed, the
// machine went down. Then the history may hold a function call whose
// output was never written, and the API refuses every request with such
// a call ("No tool output found for function call …"): the session could
// never ask the model again. So each such call is answered "aborted", as
// a stopped turn's are (Lesson 11), right after the call. The answer goes
// into the history, for the model, not into the file: the file says what
// happened, and no tool said "aborted". Codex does the same, on the copy
// of its history each request is built from (ensure_call_outputs_present,
// core/src/context_manager/normalize.rs): "Forks and recovered sessions
// can inherit a call before its output was written."
//
// Of a call that waited for the user to agree to it, the file knows more:
// it did not run (notRun, Lesson 110).

// Restored is a session read back from its file, for a session to go on
// from (Config.Restored).
type Restored struct {
	id    string
	items []codexapi.Item // the history, the calls left unanswered answered
	last  lastTurn
	// kept is what the server has of it in its cache, by when the replies came. Lessons 101
	// and 105.
	kept  promptcache.Kept
	turns int64     // the highest turn id given
	set   *Settings // the settings the last thread_settings_applied wrote
	// permissions is the name of those the last turn went by, or that were set since: Lesson 119.
	permissions string
	// aborted are the calls left without their output, in order: each is
	// answered "aborted" in items.
	aborted []string
	// skipped counts the lines whose payload is not what their type says.
	skipped int
	// open is the turn the file leaves open: the last one started, with no
	// task_complete or turn_aborted after; program is the access program
	// its turn_context line says it asked for. Lesson 40.
	open, program string
	// hosted are the tools the file says its host had, those it took away
	// since among them. Lesson 67.
	hosted []dynamic.Tool
	// given are the names of the tools that the model was told of in what a summary took
	// the place of; items has the others. Lesson 100.
	given []string
	// spent is what the session has used. Lesson 89.
	spent spend.Account
	// window counts how often the conversation gave way to a summary, and
	// dropped the user's messages that it has no more since. Lesson 95.
	window  int64
	dropped int
	// sealedBy is Session.sealedBy. Lesson 103.
	sealedBy *rollout.SealedBy
	// scripted is what was said of scripts, in all of it: the number of one that is
	// in a summary only is not to be another's (Lesson 99).
	scripted tools.Scripted

	// The rest is for the original (Lesson 103). began is where in items the turn began that
	// asked for it; -1: nowhere. back: it goes back to before the server made something of the
	// conversation, and gap that not all of that is in the file.
	began     int
	back, gap bool
}

// Restore reads a session's file, read back already (rollout.Load), into
// what a session goes on from. A line whose payload is not what its type
// says is skipped, and counted (Skipped), as Load skips a line that is
// not one: Codex skips both alike.
func Restore(saved *rollout.Saved) *Restored { return restore(saved, "", false) }

// restore is Restore; or, with original, what the session would go on from if the server had
// never made the conversation short, for turn (Lesson 103).
func restore(saved *rollout.Saved, turn string, original bool) *Restored {
	r := &Restored{id: saved.Meta.ID, began: -1}
	began, seen := -1, int64(0) // seen: how often it was made short, by the lines so far
	r.spent = spend.Sum(spend.In(r.id, saved.Lines))
	var items []codexapi.Item
	answered := map[string]bool{}
	tokensAt := -1 // the item count when the last usage was written; -1: none
	// asked is who the lines say is asked, and short that a summary took the place of
	// what was said: then the next of those lines says whose the conversation is now
	// (Session.replace). Lesson 98.
	var asked answerer
	var from string // whose asked is, "" if no line says so; asked has it as answerer does
	short := false
	answers := func() {
		if asked.model != "" {
			r.last.by = asked
		}
	}
	for _, l := range saved.Lines {
		r.hosted = append(r.hosted, rollout.ToolsIn(l)...) // Lesson 67
		switch l.Type {
		case rollout.ResponseItemLine:
			var line codexapi.Filed // Lesson 87
			if json.Unmarshal(l.Payload, &line) != nil || line.Type == "" {
				r.skipped++
				continue
			}
			it := codexapi.Item(line)
			if original && it.IsSealed() {
				r.back = true
				continue // made in the middle of a reply: what it was made of is there
			}
			if it.IsToolOutput() {
				answered[it.CallID] = true
			}
			if it.FromModel() {
				answers()
				r.kept.Read = l.At() // Lesson 101
			}
			if it.IsSealed() && asked.model != "" { // Lesson 103: by whom, but not at whose server
				r.sealedBy = &rollout.SealedBy{Model: asked.model, CompHash: asked.compHash, Provider: from}
			}
			items = append(items, it)
		case rollout.CompactedLine: // Lesson 95
			c, ok := rollout.CompactedIn(l)
			if !ok {
				r.skipped++
				continue
			}
			if original && sealedIn(c.Items()) { // Lesson 103
				r.skip(items, c, seen)
				seen = c.Window
				continue
			}
			seen, began = c.Window, -1
			r.gap, r.back = false, false
			r.scripted.See(items)
			r.given = append(r.given, declared.Given(items)...)
			items, r.window, r.dropped = c.Items(), c.Window, c.Dropped
			if r.sealedBy = c.SealedBy; r.sealedBy != nil && r.sealedBy.Provider == "" { // Lesson 103
				r.sealedBy.Provider = saved.Meta.ModelProvider // the one the session started with
			}
			for _, it := range items { // a question that waits is there with its output (Lesson 99)
				if it.IsToolOutput() {
					answered[it.CallID] = true
				}
			}
			// What was counted before was the conversation that is gone.
			r.last.tokens, r.last.first, tokensAt = 0, 0, -1
			short = true
		case rollout.ShortenedLine: // Lesson 101
			short, ok := rollout.ShortenedIn(l)
			if !ok {
				r.skipped++
				continue
			}
			r.shorten(items, short)
		case rollout.TurnContextLine:
			var tc turnContextLine
			if json.Unmarshal(l.Payload, &tc) != nil {
				r.skipped++
				continue
			}
			r.turn(tc.TurnID)
			r.permissions = cmp.Or(tc.Permissions, r.permissions) // Lesson 119
			from = cmp.Or(tc.ModelProvider, saved.Meta.ModelProvider)
			asked = answerer{model: tc.Model, effort: tc.Effort, summary: tc.Summary, program: tc.AccessProgram, compHash: tc.CompHash,
				provider: elsewhere(from)}
			if short {
				short = false
				answers()
			}
			if tc.TurnID == r.open {
				r.program = tc.AccessProgram
			}
		case rollout.EventMsgLine:
			var ev struct {
				Type     string          `json:"type"`
				TurnID   string          `json:"turn_id"`
				Info     *tokenInfo      `json:"info"`
				Settings *threadSettings `json:"thread_settings"`
			}
			if json.Unmarshal(l.Payload, &ev) != nil {
				r.skipped++
				continue
			}
			r.turn(ev.TurnID)
			switch {
			case ev.Type == "task_started":
				r.open, r.program = ev.TurnID, ""
				if ev.TurnID == turn {
					began = len(items)
				}
			case (ev.Type == "task_complete" || ev.Type == "turn_aborted") && ev.TurnID == r.open:
				r.open = ""
			case ev.Type == "token_count" && ev.Info != nil && ev.Info.Last.Total > 0: // Lesson 88
				answers()
				r.kept = r.kept.Asked(l.At(), ev.Info.Last.Cached) // Lesson 105
				r.last.tokens, tokensAt = int64(ev.Info.Last.Total), len(items)
				if r.last.first == 0 { // Lesson 96
					r.last.first = int64(ev.Info.Last.Input)
				}
			case ev.Type == "thread_settings_applied" && ev.Settings != nil:
				st := Settings(*ev.Settings)
				r.set, r.permissions = &st, cmp.Or(st.Permissions, r.permissions)
			}
		}
	}
	r.scripted.See(items)
	agreed := rollout.Approvals(saved.Lines)
	// The calls left unanswered, each answered right after it: what a
	// reply counted ends further on by as many answers before it.
	for i, it := range items {
		if it.IsToolCall() && !answered[it.CallID] {
			r.aborted = append(r.aborted, it.CallID)
			if i < tokensAt {
				r.last.items++
			}
		}
		r.items = append(r.items, it)
		if it.IsToolCall() && !answered[it.CallID] {
			r.items = append(r.items, codexapi.ToolOutput(it, cmp.Or(notRun(agreed, it.CallID), "aborted"))) // Lesson 110
		}
	}
	if tokensAt >= 0 {
		r.last.items += tokensAt
	}
	if began >= 0 {
		r.began = r.index(items, answered, began)
	}
	return r
}

// turn notes a turn's id: kcodex numbers its turns, as it numbers every
// submission, "1", "2", ...; one that is no number (a Codex turn's) gives
// none.
func (r *Restored) turn(id string) {
	if n, err := strconv.ParseInt(id, 10, 64); err == nil && n > r.turns {
		r.turns = n
	}
}

// ID is the session's id, its file's.
func (r *Restored) ID() string { return r.id }

// Model is the model that answered last in the session: "" if none has. One that was
// asked, and did not answer, has read nothing of it (answerer).
func (r *Restored) Model() string { return r.last.by.model }

// Settings are the settings the file last wrote (thread_settings_applied),
// if it wrote any: the ones the session last ran with, or was set to.
func (r *Restored) Settings() (Settings, bool) {
	if r.set == nil {
		return Settings{}, false
	}
	return *r.set, true
}

// Permissions is the name of the permissions that the session went by last, or was set to go by: a session that
// nothing was changed in has written it down with its turns alone. "": it had none. Lesson 119.
func (r *Restored) Permissions() string { return r.permissions }

// Aborted are the calls the file left without an output, in order: the
// history answers each "aborted".
func (r *Restored) Aborted() []string { return append([]string(nil), r.aborted...) }

// Skipped counts the lines Restore skipped: their payload is not what
// their type says.
func (r *Restored) Skipped() int { return r.skipped }

// Open is the turn the file leaves open, "" if none: the last turn
// started, which neither ended nor was stopped. The process died in it,
// or it was suspended (Lesson 40); only a turn suspended is to go on
// (RecoverTurn), and the file cannot tell which.
func (r *Restored) Open() string { return r.open }

// resumedWithOtherModel is the warning the first turn after a resume
// starts with, when its model is not the one that answered last:
// Codex's words, but for the name. Another model reads the history the
// last one built less well: its reasoning, say, it cannot read (Lesson
// 35).
//
// The second sentence is only for a model there is, as far as kcodex knows: one the catalog
// has not, or the administrator does not allow, nobody can switch back to. Codex says it
// whatever became of the model. Lesson 98.
const (
	resumedWithOtherModel = "This session was recorded with model `%s` but is resuming with `%s`."
	considerSwitchingBack = " Consider switching back to `%s` as it may affect kcodex performance."
)

// restore makes the session, which has r's id already, go on from r, as it
// starts: the history, the last turn, the turn ids. Nothing of it is written again: the file has
// it. The settings in force are, if they are not the last ones written:
// the file then says what the session goes on with, even if no turn
// follows; Codex writes them the same way, as it resumes ("Persist changed
// effective settings even when no turn follows the resume").
func (s *Session) restore(r *Restored) {
	s.history.Record(r.items...)
	s.last, s.window, s.dropped = r.last, r.window, r.dropped
	s.kept = r.kept         // Lesson 101
	s.sealedBy = r.sealedBy // Lesson 103
	s.account.a = r.spent.Clone()
	s.lastTools = s.toolsCounted() // Lesson 88
	s.ids.Store(r.turns)           // the next turn is the one after the last one written
	s.resumed = r.last.by.model
	s.open = &openTurn{id: r.open, program: r.program} // Lesson 40
	s.host.add(r.hosted)                               // Lesson 67
	if st := s.cfg.Load().Settings(); r.set == nil || *r.set != st {
		it, _ := persisted(Event{Msg: SettingsApplied{Settings: st}})
		s.persist(it)
	}
}

// resumeWarning warns, as the first regular turn after a resume starts,
// if it asks another model than the one that answered last. Codex warns as
// it resumes; kcodex warns with the turn, which is where a client reads
// (Run), and with the model the turn asks for, a change it starts with
// counted.
func (s *Session) resumeWarning(id string) {
	prev := s.resumed
	s.resumed = ""
	cfg := s.cfg.Load()
	if cur := cfg.Settings().Model; prev != "" && cur != prev {
		w := fmt.Sprintf(resumedWithOtherModel, prev, cur)
		if cfg.mayAsk(prev) {
			w += fmt.Sprintf(considerSwitchingBack, prev)
		}
		s.deliver(Event{ID: id, Msg: TurnEvent{engine.Warning{Message: w}}})
	}
}
