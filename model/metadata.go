package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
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
}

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

// TurnMetadata is the turn's metadata: a JSON object, in ASCII (a header
// carries it too), its keys in Codex's order: installation_id, session_id,
// thread_id, turn_id, request_kind.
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
	add("request_kind", requestKind)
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
// Codex's client_metadata() has the same keys, and the window's id.
func (m *Metadata) ClientMetadata() map[string]string {
	cm := map[string]string{
		"session_id":                m.SessionID,
		"thread_id":                 m.ThreadID,
		"turn_id":                   m.TurnID,
		codexapi.TurnMetadataHeader: m.TurnMetadata(),
		codexapi.InstallationIDKey:  m.InstallationID,
	}
	maps.DeleteFunc(cm, func(_, v string) bool { return v == "" })
	return cm
}

// Header is the request's own headers: the session's and the
// conversation's ids, and a copy of the turn's metadata, for whoever
// reads headers only. Codex sends these, and more (build_session_headers,
// compatibility_headers).
func (m *Metadata) Header() http.Header {
	h := http.Header{}
	for k, v := range map[string]string{
		codexapi.SessionIDHeader:    m.SessionID,
		codexapi.ThreadIDHeader:     m.ThreadID,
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
