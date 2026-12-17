package kcodex_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// installation is a made-up installation id: the tests never send a real one.
const installation = "00000000-0000-4000-8000-000000000030"

// TestRequestMetadata: every request says who asks. Two turns, the first
// with a tool call: the three requests carry the installation's id and
// the session's; the turn's id is the same for both requests of the
// first turn, another in the second. At the HTTP layer the headers say
// the same as client_metadata, and each request has a name of its own.
// Lesson 30.
func TestRequestMetadata(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			h := kcodextest.NewWith(t, kcodextest.Options{
				Layer:  l,
				Files:  map[string]string{"a.txt": "甲"},
				Config: kcodex.Config{InstallationID: installation},
			},
				modeltest.Calls(modeltest.Call("call_1", "read_file", `{"path":"a.txt"}`)),
				modeltest.Answer("读到了：甲。"),
				modeltest.Answer("好。"))
			if _, err := h.Run("读 a.txt"); err != nil {
				t.Fatal(err)
			}
			if _, err := h.Run("再说一句"); err != nil {
				t.Fatal(err)
			}

			session := h.Session.ID()
			if !ids.Valid(session) {
				t.Fatalf("session id %q", session)
			}
			metas := h.Metas()
			if len(metas) != 3 {
				t.Fatalf("%d requests, want 3", len(metas))
			}
			for i, m := range metas {
				if m == nil || m.InstallationID != installation || m.SessionID != session || m.ThreadID != session {
					t.Errorf("request %d: %+v", i+1, m)
				}
			}
			if metas[0].TurnID == "" || metas[1].TurnID != metas[0].TurnID || metas[2].TurnID == metas[0].TurnID {
				t.Errorf("turn ids %q %q %q: want the first two the same, the third another",
					metas[0].TurnID, metas[1].TurnID, metas[2].TurnID)
			}
			if h.API == nil {
				return
			}

			names := map[string]bool{}
			for i, r := range h.API.Requests() {
				cm := r.ClientMetadata
				if r.Header.Get(codexapi.SessionIDHeader) != cm["session_id"] ||
					r.Header.Get(codexapi.ThreadIDHeader) != cm["thread_id"] ||
					r.Header.Get(codexapi.TurnMetadataHeader) != cm[codexapi.TurnMetadataHeader] {
					t.Errorf("request %d: headers %v\nclient_metadata %v", i+1, r.Header, cm)
				}
				name := r.Header.Get(codexapi.ClientRequestIDHeader)
				if !ids.Valid(name) || names[name] {
					t.Errorf("request %d is named %q", i+1, name)
				}
				names[name] = true
			}
		})
	}
}

// TestProgramMetadata: the program's own metadata goes with every
// request, in the turn's metadata, never to the model; New refuses what
// it may not hold. Lesson 30.
func TestProgramMetadata(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			own := map[string]string{"team": "kernel", "env": "dev"}
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{Metadata: own}},
				modeltest.Answer("好。"))
			own["env"] = "changed after New" // New took a copy
			if _, err := h.Run("说好"); err != nil {
				t.Fatal(err)
			}
			if m := h.Metas()[0]; m.Extra["team"] != "kernel" || m.Extra["env"] != "dev" || len(m.Extra) != 2 {
				t.Errorf("sent %v", m.Extra)
			}
			if p := h.Prompts()[0]; strings.Contains(fmt.Sprint(p.Input), "kernel") {
				t.Error("the model was told the metadata")
			}
		})
	}
	_, err := kcodex.New(kcodex.Config{Model: modeltest.New(t), ModelName: "gpt-6-luna",
		Metadata: map[string]string{"turn_id": "7"}})
	if want := `kcodex: Config.Metadata: "turn_id": kcodex sends this key itself`; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %s", err, want)
	}
}
