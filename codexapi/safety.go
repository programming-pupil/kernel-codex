package codexapi

import (
	"encoding/json"
	"slices"
)

// Lesson 36: besides the model that wrote a reply (ServerModel), the
// server's safety checks may say two things along the way. Neither changes
// the reply; each is for the user to know.

// SafetyBuffering: the safety checks are taking a longer look at the
// reply, so it is slow to come. UseCases and Reasons say what about
// (Codex's own tests use "cyber" and "user_risk"); FasterModel, if the
// server names one, would answer sooner. Any event may carry it, as
// "safety_buffering", again and again while the look goes on; a
// response.metadata event may carry it as its metadata, of type
// "safety_buffering". Codex's SafetyBuffering; when the event names no
// faster model, Codex takes the one in the reply's
// X-Codex-Safety-Buffering-Faster-Model header, which kcodex does not
// read.
type SafetyBuffering struct {
	UseCases    []string
	Reasons     []string
	FasterModel string
}

func (SafetyBuffering) isEvent() {}

// VerificationRecommended: the server recommends the user be verified for
// a program: the conversation has been flagged more than once, and a
// verified user gets fewer checks. A response.metadata event carries it,
// in metadata.openai_verification_recommendation, a list. Codex knows one
// program, trusted_access_for_cyber, and drops the others; so does kcodex.
type VerificationRecommended struct {
	Programs []string
}

func (VerificationRecommended) isEvent() {}

// TrustedAccessForCyber is the one program a verification is recommended
// for that Codex knows.
const TrustedAccessForCyber = "trusted_access_for_cyber"

// safetyBufferingBody is safety_buffering as the server sends it. Codex
// takes it only if both lists are there.
type safetyBufferingBody struct {
	UseCases   *[]string `json:"use_cases"`
	Reasons    *[]string `json:"reasons"`
	RetryModel *string   `json:"retry_model"`
}

// eventMetadata is the metadata of a response.metadata event, as far as
// the safety checks go.
type eventMetadata struct {
	Type         string          `json:"type"`
	Verification json.RawMessage `json:"openai_verification_recommendation"`
}

// safetyNotes are what the safety checks say in e, in Codex's order: a
// verification recommended, then the buffering. What does not decode is
// left out, not an error: the reply goes on without it.
func (e *streamEvent) safetyNotes() []Event {
	var md eventMetadata
	if e.Type == "response.metadata" && len(e.Metadata) > 0 {
		_ = json.Unmarshal(e.Metadata, &md)
	}
	var out []Event
	if v := programs(md.Verification); len(v) > 0 {
		out = append(out, VerificationRecommended{Programs: v})
	}
	raw := e.SafetyBuffering
	if len(raw) == 0 && md.Type == "safety_buffering" {
		raw = e.Metadata
	}
	if b, ok := safetyBufferingIn(raw); ok {
		out = append(out, b)
	}
	return out
}

func programs(raw json.RawMessage) []string {
	var list []any
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	var out []string
	for _, v := range list {
		if s, _ := v.(string); s == TrustedAccessForCyber && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func safetyBufferingIn(raw json.RawMessage) (SafetyBuffering, bool) {
	var b safetyBufferingBody
	if len(raw) == 0 || json.Unmarshal(raw, &b) != nil || b.UseCases == nil || b.Reasons == nil {
		return SafetyBuffering{}, false
	}
	s := SafetyBuffering{UseCases: *b.UseCases, Reasons: *b.Reasons}
	if b.RetryModel != nil {
		s.FasterModel = *b.RetryModel
	}
	return s, true
}
