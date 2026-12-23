package apitest_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 37: the fake takes access_programs as the API's guide says: left
// out, or with cyber left out, is fine; null, for either, is a 400; so is
// a program it does not know. One taken is in Prompts and Requests.
func TestAccessProgramsTerms(t *testing.T) {
	for _, tc := range []struct {
		name, field string
		status      int
		program     string
	}{
		{"left out", ``, 200, ""},
		{"cyber left out", `,"access_programs":{}`, 200, ""},
		{"standard", `,"access_programs":{"cyber":"standard"}`, 200, "standard"},
		{"red", `,"access_programs":{"cyber":"daybreak_red"}`, 200, "daybreak_red"},
		{"null", `,"access_programs":null`, 400, ""},
		{"cyber null", `,"access_programs":{"cyber":null}`, 400, ""},
		{"unknown", `,"access_programs":{"cyber":"daybreak_green"}`, 400, "daybreak_green"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var replies []modeltest.Reply
			if tc.status == 200 {
				replies = append(replies, modeltest.Answer("ok"))
			}
			s := apitest.New(t, replies...)
			body := `{"model":"m","stream":true,"store":false,"input":[]` + tc.field + `}`
			res, err := http.Post(s.URL()+"/responses", "application/json", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != tc.status {
				t.Fatalf("status %d, want %d", res.StatusCode, tc.status)
			}
			if tc.status == 400 {
				var e struct {
					Error struct{ Param, Message string }
				}
				if err := json.NewDecoder(res.Body).Decode(&e); err != nil {
					t.Fatal(err)
				}
				if e.Error.Param != "access_programs" || !strings.HasPrefix(e.Error.Message, "apitest: ") {
					t.Fatalf("error %+v", e.Error)
				}
			}
			if got := s.Requests()[0].AccessProgram; got != tc.program {
				t.Errorf("Requests: %q, want %q", got, tc.program)
			}
			if got := s.Prompts()[0].AccessProgram; got != tc.program {
				t.Errorf("Prompts: %q, want %q", got, tc.program)
			}
		})
	}
}
