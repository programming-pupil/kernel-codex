package model_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// installation is a made-up installation id: the tests never send a real one.
const installation = "00000000-0000-4000-8000-000000000030"

// TestTurnMetadata: the turn's metadata is JSON in Codex's key order, with
// the empty ids left out; client_metadata and the headers carry it, and
// each id under its own key. Lesson 30.
func TestTurnMetadata(t *testing.T) {
	m := &model.Metadata{
		InstallationID: installation,
		SessionID:      "019b2c3d-0000-7000-8000-000000000001",
		ThreadID:       "019b2c3d-0000-7000-8000-000000000001",
		TurnID:         "2",
	}
	want := `{"installation_id":"00000000-0000-4000-8000-000000000030",` +
		`"session_id":"019b2c3d-0000-7000-8000-000000000001",` +
		`"thread_id":"019b2c3d-0000-7000-8000-000000000001",` +
		`"turn_id":"2","request_kind":"turn"}`
	if got := m.TurnMetadata(); got != want {
		t.Errorf("turn metadata\n got %s\nwant %s", got, want)
	}

	wantCM := map[string]string{
		"session_id":                m.SessionID,
		"thread_id":                 m.ThreadID,
		"turn_id":                   "2",
		codexapi.TurnMetadataHeader: want,
		codexapi.InstallationIDKey:  installation,
	}
	if got := m.ClientMetadata(); !reflect.DeepEqual(got, wantCM) {
		t.Errorf("client_metadata\n got %v\nwant %v", got, wantCM)
	}
	wantH := http.Header{}
	wantH.Set("session-id", m.SessionID)
	wantH.Set("thread-id", m.ThreadID)
	wantH.Set("x-codex-turn-metadata", want)
	if got := m.Header(); !reflect.DeepEqual(got, wantH) {
		t.Errorf("headers\n got %v\nwant %v", got, wantH)
	}

	// No installation id: no key for it, anywhere.
	m.InstallationID = ""
	if got := m.TurnMetadata(); got != `{"session_id":"019b2c3d-0000-7000-8000-000000000001","thread_id":"019b2c3d-0000-7000-8000-000000000001","turn_id":"2","request_kind":"turn"}` {
		t.Errorf("without an installation id: %s", got)
	}
	if _, ok := m.ClientMetadata()[codexapi.InstallationIDKey]; ok {
		t.Error("client_metadata has an installation id that is not there")
	}
}

// TestTurnMetadataASCII: a header value must be ASCII, so what is not is
// sent as \u escapes, as in Codex; the JSON still reads back the same.
func TestTurnMetadataASCII(t *testing.T) {
	m := &model.Metadata{SessionID: "s", ThreadID: "t", TurnID: "第1轮 <&> 🙂"}
	got := m.TurnMetadata()
	want := `{"session_id":"s","thread_id":"t","turn_id":"\u7b2c1\u8f6e <&> \ud83d\ude42","request_kind":"turn"}`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	var back map[string]string
	if err := json.Unmarshal([]byte(got), &back); err != nil || back["turn_id"] != m.TurnID {
		t.Errorf("reads back as %q (%v)", back["turn_id"], err)
	}
}

// TestTurnMetadataExtra: the user's own keys come after kcodex's, sorted.
func TestTurnMetadataExtra(t *testing.T) {
	m := &model.Metadata{SessionID: "s", ThreadID: "s", TurnID: "1",
		Extra: map[string]string{"team": "kernel", "env": "dev"}}
	want := `{"session_id":"s","thread_id":"s","turn_id":"1","request_kind":"turn","env":"dev","team":"kernel"}`
	if got := m.TurnMetadata(); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// TestCheckExtra: what the user's own metadata may hold. A value is
// counted as it is sent: 22 Chinese characters are 66 bytes, Codex takes
// them; sent, they are 132, kcodex does not.
func TestCheckExtra(t *testing.T) {
	sixteen := map[string]string{}
	for i := range model.MaxExtraEntries {
		sixteen[fmt.Sprintf("k%d", i)] = "v"
	}
	seventeen := maps.Clone(sixteen)
	seventeen["k16"] = "v"
	for _, tt := range []struct {
		name  string
		extra map[string]string
		err   string
	}{
		{"none", nil, ""},
		{"sixteen", sixteen, ""},
		{"key chars", map[string]string{"a.b-c_1": "v"}, ""},
		{"key 64 bytes", map[string]string{"k" + strings.Repeat("x", 63): "v"}, ""},
		{"value 128 bytes", map[string]string{"k": strings.Repeat("x", 128)}, ""},
		{"21 Chinese", map[string]string{"k": strings.Repeat("中", 21)}, ""},
		{"seventeen", seventeen, "at most 16 entries, not 17"},
		{"key digit first", map[string]string{"1k": "v"}, `"1k": a key is a letter`},
		{"key space", map[string]string{"my key": "v"}, `"my key": a key is a letter`},
		{"key 65 bytes", map[string]string{"k" + strings.Repeat("x", 64): "v"}, "at most 64 bytes"},
		{"reserved", map[string]string{"session_id": "mine"}, `"session_id": kcodex sends this key itself`},
		{"reserved header", map[string]string{"x-codex-turn-metadata": "{}"}, "kcodex sends this key itself"},
		{"value 129 bytes", map[string]string{"k": strings.Repeat("x", 129)}, "at most 128 bytes as sent, not 129"},
		{"22 Chinese", map[string]string{"k": strings.Repeat("中", 22)}, "at most 128 bytes as sent, not 132"},
		{"quotes", map[string]string{"k": strings.Repeat(`"`, 65)}, "not 130"},
	} {
		err := model.CheckExtra(tt.extra)
		if tt.err == "" && err != nil || tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)) {
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.err)
		}
	}
}

// TestTurnMetadataFits: the most the user may add, with kcodex's ids, is
// still within what the API takes in a client_metadata value. The worst
// value is the longest of control characters CheckExtra lets through:
// each is sent as six bytes, \u0001.
func TestTurnMetadataFits(t *testing.T) {
	n := model.MaxExtraValueBytes
	for n > 0 && model.CheckExtra(map[string]string{"k": strings.Repeat("\x01", n)}) != nil {
		n--
	}
	extra := map[string]string{}
	for i := range model.MaxExtraEntries {
		key := fmt.Sprintf("k%02d", i) + strings.Repeat("x", model.MaxExtraKeyBytes-3)
		extra[key] = strings.Repeat("\x01", n)
	}
	if err := model.CheckExtra(extra); err != nil {
		t.Fatal(err)
	}
	id := "019b2c3d-0000-7000-8000-000000000001"
	m := &model.Metadata{InstallationID: installation, SessionID: id, ThreadID: id,
		TurnID: "18446744073709551615", Extra: extra}
	if size := len(m.TurnMetadata()); size > model.MaxTurnMetadataBytes {
		t.Errorf("%d control characters a value: %d bytes, more than %d", n, size, model.MaxTurnMetadataBytes)
	} else {
		t.Logf("%d control characters a value: %d bytes of %d", n, size, model.MaxTurnMetadataBytes)
	}
}
