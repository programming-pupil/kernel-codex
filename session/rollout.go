package session

import (
	"fmt"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 38: a session with a rollout.Recorder (Config.Rollout) writes
// itself down as it goes. Three things go to the file:
//
//   - every item of the history, as it is recorded: what the model reads,
//     in its order;
//   - a few of the events, as they are sent: a turn started, ended, was
//     stopped, its settings and the usage of each reply;
//   - since Lesson 89, a line for each request sent, and what it cost (book).
//
// Write first, then tell: an item is in the file before the event that
// says it was recorded, an event before a client can read it. Whatever a
// client was told, the file has, even if the process dies the next
// instant. Codex does the same: send_event_raw appends the event before it
// delivers it, and its local store waits for each append to reach the
// file (core/src/session/mod.rs, thread-store's local/live_writer.rs).

// saveFailed is the warning a turn ends with when its lines could not all
// be written: Codex's words, but for the name. The turn ends all the same;
// the lines wait in memory, and each later write tries them again (Codex:
// core/src/tasks/mod.rs).
const saveFailed = "Failed to save the conversation transcript; kcodex will continue retrying. Error: %v"

// recordItems records items in the history, and writes them to the file.
func recordItems(h *history.History, rec threadstore.Thread, items ...codexapi.Item) {
	h.Record(items...)
	if rec == nil {
		return
	}
	lines := make([]rollout.Item, len(items))
	for i, it := range items {
		lines[i] = filed(it)
	}
	// An error leaves the lines waiting in the Recorder: the turn says so
	// as it ends (finishTurn). Codex too only logs a failed append.
	_ = rec.Append(lines...)
}

// filed is the line of the session's file that has it, its notes too: what an
// item is must be as well known to who reads the file as to who wrote it.
// Lesson 87.
func filed(it codexapi.Item) rollout.Item {
	return rollout.Item{Type: rollout.ResponseItemLine, Payload: codexapi.Filed(it)}
}

// record is record for the loop: it writes the history while no turn does.
//
// What it writes may have a picture in it too: a message steered into a
// turn that ended before it took it, or the input of a turn suspended
// before it wrote it. It has to go in as it can be sent, here as in a turn
// (turnHistory.Record). The loop does not wait for that as a rule: the
// picture was opened, at the size the model takes, as it was submitted
// (submitInput), and images.Prepare has its answer still. Lesson 60.
func (s *Session) record(items ...codexapi.Item) {
	c := s.cfg.Load()
	m := c.model()
	items = s.saving(c).save(readyImages(items, c.pictureBudget(m)), m.TruncationPolicy) // Lesson 92
	items, _ = throughGate(items, m.TruncationPolicy)
	recordItems(&s.history, s.rec, items...)
}

// deliver puts ev on the event queue, written to the file first if it is
// one of the events worth keeping (persisted).
//
// A turn's last event, TurnComplete or TurnAborted, is flushed once more
// before it is delivered: Codex flushes after it too, as a writer that
// holds lines back "may not flush it without another explicit barrier"
// (core/src/tasks/mod.rs). kcodex's Recorder holds none back, so there is
// nothing left to write: but what waits on the file hears that all of the
// turn is in it (rollout.Options.Written), before anyone hears the turn
// is over. The index of Lesson 42 reads it then: a client that lists the
// sessions as the turn ends finds it there. A write that fails here was
// told of already (saved), or is tried again by the next one.
func (s *Session) deliver(ev Event) {
	if s.rec != nil {
		if it, ok := persisted(ev); ok {
			if p, ok := it.Payload.(tokenCount); ok { // Lesson 89
				total := s.Spent().Sum().Usage()
				p.Info.Total = &total
				it.Payload = p
			}
			_ = s.rec.Append(it)
			switch ev.Msg.(type) {
			case TurnComplete, TurnAborted: // Lesson 42
				_ = s.rec.Flush()
			}
		}
	}
	s.events.push(ev)
}

// persist writes lines to the file, if the session has one.
func (s *Session) persist(items ...rollout.Item) {
	if s.rec != nil {
		_ = s.rec.Append(items...)
	}
}

// materialize makes the file, as a turn starts: from then on each line is
// written as it comes. A session that never starts a turn leaves no file.
// Codex makes it as the first input of a turn is recorded
// (ensure_rollout_materialized, PersistContext::TurnStart).
func (s *Session) materialize() {
	if s.rec != nil {
		_ = s.rec.Persist() // failed: the lines wait, and finishTurn says so
	}
}

// saved writes what waits, if a write failed, as turn id ends: if that
// fails too, the turn's last events say so, in a warning before
// TurnComplete. Codex flushes before the turn's last event the same way,
// and warns with the same words.
func (s *Session) saved(id string) {
	if s.rec == nil {
		return
	}
	if err := s.rec.Flush(); err != nil {
		s.deliver(Event{ID: id, Msg: TurnEvent{engine.Warning{Message: fmt.Sprintf(saveFailed, err)}}})
	}
}

// The payloads of the events written down: Codex's names and fields, those
// kcodex has. Codex calls a turn a task in two of them, as its first
// version did.
type (
	taskStarted struct {
		Type   string `json:"type"` // "task_started"
		TurnID string `json:"turn_id"`
	}
	taskComplete struct {
		Type             string     `json:"type"` // "task_complete"
		TurnID           string     `json:"turn_id"`
		LastAgentMessage *string    `json:"last_agent_message"`
		Error            *turnError `json:"error,omitempty"`
	}
	turnError struct {
		Message string `json:"message"`
	}
	turnAborted struct {
		Type   string      `json:"type"` // "turn_aborted"
		TurnID string      `json:"turn_id"`
		Reason AbortReason `json:"reason"`
	}
	settingsApplied struct {
		Type     string         `json:"type"` // "thread_settings_applied"
		Settings threadSettings `json:"thread_settings"`
	}
	// threadSettings is Settings, with Codex's names: the same fields, in
	// the same order, so that one converts to the other.
	threadSettings struct {
		Model       string `json:"model"`
		Effort      string `json:"reasoning_effort,omitempty"`
		Summary     string `json:"reasoning_summary,omitempty"`
		ServiceTier string `json:"service_tier,omitempty"`
		Approval    string `json:"approval_policy,omitempty"`
		// Permissions is the name alone; Codex writes the profile down here, and the name beside it
		// (active_permission_profile). Lesson 119.
		Permissions string `json:"permission_profile,omitempty"`
		Cwd         string `json:"cwd,omitempty"`
	}
	tokenCount struct {
		Type string    `json:"type"` // "token_count"
		Info tokenInfo `json:"info"`
	}
	tokenInfo struct {
		// Total is what all the session's requests used, those without a
		// token_count too: more than what the ones before it add up to.
		// Lesson 89.
		Total *spend.Usage `json:"total_token_usage,omitempty"`
		Last  tokenUsage   `json:"last_token_usage"`
	}
	tokenUsage struct {
		Input     int `json:"input_tokens"`
		Cached    int `json:"cached_input_tokens"`
		Written   int `json:"cache_write_input_tokens"` // Lesson 77
		Output    int `json:"output_tokens"`
		Reasoning int `json:"reasoning_output_tokens"`
		Total     int `json:"total_tokens"`
	}
	// turnContextLine is the settings a turn runs with: a turn_context
	// line, written as the turn starts. Codex's TurnContextItem has these
	// and more: the sandbox, the permissions, the collaboration mode, ...
	turnContextLine struct {
		TurnID        string `json:"turn_id"`
		Cwd           string `json:"cwd,omitempty"`
		Approval      string `json:"approval_policy,omitempty"`
		Permissions   string `json:"permission_profile,omitempty"` // Lesson 119
		Model         string `json:"model"`
		Effort        string `json:"effort,omitempty"`
		Summary       string `json:"summary,omitempty"`
		AccessProgram string `json:"cyber_access_program,omitempty"`
		CompHash      string `json:"comp_hash,omitempty"` // Lesson 98
		// ModelProvider is whose Model is. In Codex only the session's first line has one, for
		// a session resumed stays with it. Lesson 108.
		ModelProvider string `json:"model_provider,omitempty"`
	}
)

// persisted is the line ev is written as, if it is one of the events
// worth keeping: those that say how each turn went, which the items of
// the history do not, and which files it has changed (Lesson 109). The rest
// are not: what a request carried is in the items already, the steps of a
// tool are in its call and output, a warning or an error is for the moment.
// Codex decides the same in rollout/src/policy.rs, event by event.
func persisted(ev Event) (rollout.Item, bool) {
	var p any
	switch m := ev.Msg.(type) {
	case TurnStarted:
		p = taskStarted{"task_started", ev.ID}
	case TurnComplete:
		c := taskComplete{Type: "task_complete", TurnID: ev.ID}
		if msg := m.Result.LastMessage; msg != "" {
			c.LastAgentMessage = &msg
		}
		if m.Err != nil {
			c.Error = &turnError{m.Err.Error()}
		}
		p = c
	case TurnAborted:
		p = turnAborted{"turn_aborted", ev.ID, m.Reason}
	case SettingsApplied:
		p = settingsApplied{"thread_settings_applied", threadSettings(m.Settings)}
	case TurnEvent:
		if d, ok := m.Event.(engine.TurnDiff); ok && !d.SameFiles { // Lesson 109
			p = rollout.ChangedLine(ev.ID, d.Diff)
			break
		}
		r, ok := m.Event.(engine.ReplyReceived)
		if !ok || r.Reply == nil || r.Reply.Usage == nil {
			return rollout.Item{}, false
		}
		u := r.Reply.Usage
		p = tokenCount{"token_count", tokenInfo{Last: tokenUsage{u.InputTokens, u.InputTokensDetails.CachedTokens,
			u.InputTokensDetails.CacheWriteTokens, u.OutputTokens, u.OutputTokensDetails.ReasoningTokens, u.Total()}}}
	default:
		return rollout.Item{}, false
	}
	return rollout.Item{Type: rollout.EventMsgLine, Payload: p}, true
}

// contextLine is the turn_context line of tc: its settings, and the
// access program it asks for.
func (tc *turnContext) contextLine(program string) rollout.Item {
	st := tc.cfg.Settings()
	return rollout.Item{Type: rollout.TurnContextLine, Payload: turnContextLine{
		TurnID: tc.id, Cwd: st.Cwd, Approval: st.Approval, Permissions: st.Permissions, Model: st.Model,
		Effort: st.Effort, Summary: st.Summary, AccessProgram: program, CompHash: tc.cfg.model().CompHash,
		ModelProvider: tc.cfg.provider(),
	}}
}
