package apitest_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 49: the fake refuses a tool_choice the tools cannot meet as the
// API did, word for word: "required" with no tools, a function not among
// the tools (one in a namespace included). One it takes is in Prompts.
func TestToolChoiceTerms(t *testing.T) {
	const fn = `{"type":"function","name":"get_ticket","parameters":{"type":"object","properties":{}}}`
	const ns = `{"type":"namespace","name":"tickets","description":"工单","tools":[{"type":"function","name":"get","parameters":{"type":"object","properties":{}}}]}`
	for _, tc := range []struct {
		name, tools, choice string
		message             string // "" for a 200
	}{
		{"auto", `[` + fn + `]`, `"auto"`, ""},
		{"none", `[` + fn + `]`, `"none"`, ""},
		{"function", `[` + fn + `]`, `{"type":"function","name":"get_ticket"}`, ""},
		{"required without tools", `[]`, `"required"`, "Tool choice 'required' must be specified with 'tools' parameter."},
		{"function not there", `[` + fn + `]`, `{"type":"function","name":"get_stock"}`, "Tool choice 'get_stock' not found in 'tools' parameter."},
		{"function in a namespace", `[` + ns + `]`, `{"type":"function","name":"get"}`, "Tool choice 'get' not found in 'tools' parameter."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var replies []modeltest.Reply
			if tc.message == "" {
				replies = append(replies, modeltest.Answer("ok"))
			}
			s := apitest.New(t, replies...)
			body := `{"model":"m","stream":true,"store":false,"input":[],"tools":` + tc.tools + `,"tool_choice":` + tc.choice + `}`
			res, err := http.Post(s.URL()+"/responses", "application/json", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if tc.message == "" {
				if res.StatusCode != 200 {
					t.Fatalf("status %d, want 200", res.StatusCode)
				}
				got, _ := json.Marshal(s.Prompts()[0].ToolChoice)
				if string(got) != tc.choice {
					t.Errorf("Prompts: %s, want %s", got, tc.choice)
				}
				return
			}
			var e struct {
				Error struct{ Type, Code, Param, Message string }
			}
			if err := json.NewDecoder(res.Body).Decode(&e); err != nil {
				t.Fatal(err)
			}
			want := struct{ Type, Code, Param, Message string }{"invalid_request_error", "validation_error", "tool_choice", tc.message}
			if res.StatusCode != 400 || e.Error != want {
				t.Errorf("%d %+v,\nwant 400 %+v", res.StatusCode, e.Error, want)
			}
		})
	}
}
