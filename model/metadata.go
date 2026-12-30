package model

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Metadata says who asks: which installation of kcodex, which session,
// which turn. It goes with each request, for the server: in headers, and
// in the body's client_metadata. The model never sees it. Codex builds the
// same from its CodexResponsesMetadata (core/src/responses_metadata.rs).
// Lesson 30.
type Metadata struct {
	// InstallationID is this installation's (config.InstallationID): the
	// same for all its sessions, run after run. "": none is sent.
	InstallationID string
	// SessionID is the session's; ThreadID is the conversation's. A
	// session of kcodex has one conversation, so the two are the same.
	SessionID, ThreadID string
	// TurnID is the turn's: the same for every request of the turn, a
	// request sent again included.
	TurnID string
	// WindowID says which of the conversation's windows the request is of
	// (Window): "": none is sent. Lesson 95.
	WindowID string
	// Kind is what kind of request it is: "" for a turn's ("turn"),
	// KindPrewarm for a warmup (Lesson 33), KindCompaction for a summary
	// (Lesson 95). Codex's request_kind.
	Kind string
	// Extra is the user's own, responses_api_metadata in config.toml: it
	// goes in the turn's metadata, after kcodex's keys, sorted. CheckExtra
	// says what it may hold.
	Extra map[string]string
}

// Window is the id of the window of the conversation id that has been made short
// n times: "019b2c3d-…:0" for one that was not. Codex's current_window
// (core/src/session/mod.rs).
func Window(id string, n int64) string { return fmt.Sprintf("%s:%d", id, n) }

// MaxTurnMetadataBytes is as long as the turn's metadata may be. Codex's
// MAX_TURN_METADATA_BYTES: its comment says the Responses API refuses a
// client_metadata value any longer. The public API took one of 100000
// characters when lesson 30 tried (2026-12): the limit is that of the
// server Codex talks to, and kcodex keeps within it for any server that
// has it. Lesson 30.
const MaxTurnMetadataBytes = 8096

// requestKind is what kind of request a turn's are, in the metadata.
// Codex's others are prewarm, compaction and memory.
const requestKind = "turn"

// KindPrewarm is the kind of a warmup (Metadata.Kind): a request sent
// before the user says anything, that asks for no reply. Lesson 33.
const KindPrewarm = "prewarm"

// KindCompaction is the kind of a request for a summary of the conversation.
// Lesson 95.
const KindCompaction = "compaction"

// TurnMetadata is the turn's metadata: a JSON object, in ASCII (a header
// carries it too), its keys in Codex's order: installation_id, session_id,
// thread_id, turn_id, window_id, request_kind; then Extra's, sorted, as Codex
// puts its extra last (serde flatten, a BTreeMap). CheckExtra keeps it within
// MaxTurnMetadataBytes. Codex has window_number beside window_id, the number in
// it once more.
func (m *Metadata) TurnMetadata() string {
	var fields [][2]string
	add := func(k, v string) {
		if v != "" {
			fields = append(fields, [2]string{k, v})
		}
	}
	add("installation_id", m.InstallationID)
	add("session_id", m.SessionID)
	add("thread_id", m.ThreadID)
	add("turn_id", m.TurnID)
	add("window_id", m.WindowID)
	add("request_kind", cmp.Or(m.Kind, requestKind))
	for _, k := range slices.Sorted(maps.Keys(m.Extra)) {
		fields = append(fields, [2]string{k, m.Extra[k]})
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(jsonString(f[0]))
		b.WriteByte(':')
		b.WriteString(jsonString(f[1]))
	}
	b.WriteByte('}')
	return b.String()
}

// ClientMetadata is the body's client_metadata: the ids, each under its
// key, and the turn's metadata whole, under codexapi.TurnMetadataHeader.
// Codex's client_metadata() has the same keys.
func (m *Metadata) ClientMetadata() map[string]string {
	cm := map[string]string{
		"session_id":                m.SessionID,
		"thread_id":                 m.ThreadID,
		"turn_id":                   m.TurnID,
		codexapi.WindowIDHeader:     m.WindowID,
		codexapi.TurnMetadataHeader: m.TurnMetadata(),
		codexapi.InstallationIDKey:  m.InstallationID,
	}
	maps.DeleteFunc(cm, func(_, v string) bool { return v == "" })
	return cm
}

// Header is the request's own headers: the session's, the conversation's and
// its window's ids, and a copy of the turn's metadata, for whoever
// reads headers only. Codex sends these, and more (build_session_headers,
// compatibility_headers).
func (m *Metadata) Header() http.Header {
	h := http.Header{}
	for k, v := range map[string]string{
		codexapi.SessionIDHeader:    m.SessionID,
		codexapi.ThreadIDHeader:     m.ThreadID,
		codexapi.WindowIDHeader:     m.WindowID,
		codexapi.TurnMetadataHeader: m.TurnMetadata(),
	} {
		if v != "" {
			h.Set(k, v)
		}
	}
	return h
}

// jsonString is s as a JSON string in ASCII: what is not ASCII is written
// as \u escapes, UTF-16, as Codex's to_ascii_json_string does; <, > and &
// stay as they are.
func jsonString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	var b strings.Builder
	for _, r := range strings.TrimSuffix(buf.String(), "\n") {
		if r < 0x80 {
			b.WriteRune(r)
			continue
		}
		for _, u := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&b, `\u%04x`, u)
		}
	}
	return b.String()
}

// The limits of Extra, Codex's (validate_extra_metadata in
// core/src/responses_metadata.rs). Lesson 30.
const (
	MaxExtraEntries    = 16
	MaxExtraKeyBytes   = 64
	MaxExtraValueBytes = 128
)

// reservedKeys are the keys Extra may not have: Codex's own, those it
// sends and those it has sent (RESERVED_METADATA_KEYS). A key of the
// user's must not pass for one of them. Codex still takes four of them
// from an old config, and drops them before it sends; kcodex has no old
// config to take.
var reservedKeys = []string{
	"guardian_credits_requested", "guardian_recorded_items", "mcp_attribution",
	"installation_id", codexapi.InstallationIDKey, "session_id", "thread_id",
	"agent_name", "turn_id", "window_id", "window_number", "context_window_id",
	"x-codex-window-id", codexapi.TurnMetadataHeader, "x-codex-parent-thread-id",
	"x-openai-subagent", "request_kind", "compaction", "code_mode_tool_names",
	"tool_namespaces_info", "turn_started_at_unix_ms", "history_ingest_requested",
	"analytics_enabled", "history_initialization", "forked_from_thread_id",
	"forked_from_ordinal_exclusive", "parent_thread_id", "parent_turn_id",
	"root_turn_id", "subagent_kind", "thread_source", "turn_trigger", "sandbox",
	"sandbox_mode", "auto_review_enabled", "node_repl_auto_review_required",
	"node_repl_disabled", "workspaces",
}

// CheckExtra says what is wrong with extra, as the user's own metadata,
// if anything: at most MaxExtraEntries; each key a letter, then letters,
// digits, '_', '.' or '-', at most MaxExtraKeyBytes, and not one of
// kcodex's own; each value at most MaxExtraValueBytes as it is sent.
// Codex counts a value's bytes before it is turned into ASCII, where one
// may grow to six: sixteen such would pass the limit of the whole,
// MaxTurnMetadataBytes. kcodex counts what is sent, and the whole always
// fits. Lesson 30.
// The error is an *ExtraError.
func CheckExtra(extra map[string]string) error {
	if len(extra) > MaxExtraEntries {
		return &ExtraError{Problem: fmt.Sprintf("at most %d entries, not %d", MaxExtraEntries, len(extra))}
	}
	for _, k := range slices.Sorted(maps.Keys(extra)) {
		if !validKey(k) {
			return &ExtraError{k, fmt.Sprintf("a key is a letter, then letters, digits, '_', '.' or '-', at most %d bytes", MaxExtraKeyBytes)}
		}
		if slices.Contains(reservedKeys, k) {
			return &ExtraError{k, "kcodex sends this key itself"}
		}
		if n := len(jsonString(extra[k])) - 2; n > MaxExtraValueBytes {
			return &ExtraError{k, fmt.Sprintf("a value is at most %d bytes as sent, not %d", MaxExtraValueBytes, n)}
		}
	}
	return nil
}

// ExtraError is what CheckExtra finds wrong with the user's metadata.
type ExtraError struct {
	Key     string // the entry's; "" if there are too many
	Problem string
}

func (e *ExtraError) Error() string {
	if e.Key == "" {
		return e.Problem
	}
	return fmt.Sprintf("%q: %s", e.Key, e.Problem)
}

// validKey is Codex's valid_extra_metadata_key, and the length.
func validKey(k string) bool {
	if k == "" || len(k) > MaxExtraKeyBytes || !isLetter(k[0]) {
		return false
	}
	for i := 1; i < len(k); i++ {
		c := k[i]
		ok := isLetter(c) || '0' <= c && c <= '9' || strings.IndexByte("_.-", c) >= 0
		if !ok {
			return false
		}
	}
	return true
}

func isLetter(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }
