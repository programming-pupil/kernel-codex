package model_test

import (
	"encoding/json"
	"net/http"
	"reflect"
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
