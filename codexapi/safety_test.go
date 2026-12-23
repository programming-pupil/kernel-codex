package codexapi

import (
	"fmt"
	"strings"
	"testing"
)

// TestSafetyNotes: what the safety checks say beside the reply comes out
// before the event that carries it, and what does not decode is left out
// without breaking the event. The cases follow Codex's own (codex-api/src/
// sse/responses.rs). Lesson 36.
func TestSafetyNotes(t *testing.T) {
	tests := []struct {
		name, data, want string
	}{
		{"not an object", `{"type":"response.created","response":{"id":"resp_1"},"safety_buffering":false}`,
			"codexapi.Created"},
		{"on a delta", `{"type":"response.output_text.delta","item_id":"m","delta":"hello",` +
			`"safety_buffering":{"use_cases":["cyber"],"reasons":["user_risk"],"retry_model":"gpt-fast"}}`,
			"buffering [cyber] [user_risk] gpt-fast | codexapi.OutputTextDelta"},
		{"no faster model", `{"type":"response.output_text.delta","item_id":"m","delta":" world",` +
			`"safety_buffering":{"use_cases":["cyber"],"reasons":["user_risk"],"retry_model":null}}`,
			"buffering [cyber] [user_risk]  | codexapi.OutputTextDelta"},
		{"no reasons", `{"type":"response.output_text.delta","item_id":"m","delta":"x",` +
			`"safety_buffering":{"use_cases":["cyber"]}}`,
			"codexapi.OutputTextDelta"},
		{"as metadata", `{"type":"response.metadata",` +
			`"metadata":{"type":"safety_buffering","use_cases":["cyber"],"reasons":["user_risk"]}}`,
			"buffering [cyber] [user_risk] "},
		{"metadata of another type", `{"type":"response.metadata",` +
			`"metadata":{"type":"other","use_cases":["cyber"],"reasons":["user_risk"]}}`,
			""},
		{"verification", `{"type":"response.metadata","metadata":{"openai_verification_recommendation":` +
			`["something_else","trusted_access_for_cyber","trusted_access_for_cyber"]}}`,
			"verification [trusted_access_for_cyber]"},
		{"verification not a list", `{"type":"response.metadata",` +
			`"metadata":{"openai_verification_recommendation":"trusted_access_for_cyber"}}`,
			""},
		{"verification on another event", `{"type":"response.created","response":{"id":"resp_1"},` +
			`"metadata":{"openai_verification_recommendation":["trusted_access_for_cyber"]}}`,
			"codexapi.Created"},
		{"metadata not an object", `{"type":"response.metadata","metadata":"x"}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evs, err := responsesDecoder{}.next(tt.data)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, ev := range evs {
				switch ev := ev.(type) {
				case SafetyBuffering:
					got = append(got, fmt.Sprintf("buffering %v %v %s", ev.UseCases, ev.Reasons, ev.FasterModel))
				case VerificationRecommended:
					got = append(got, fmt.Sprintf("verification %v", ev.Programs))
				default:
					got = append(got, fmt.Sprintf("%T", ev))
				}
			}
			if s := strings.Join(got, " | "); s != tt.want {
				t.Errorf("got %q, want %q", s, tt.want)
			}
		})
	}
}
