package codexapi_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 37: access_programs is left out when no program is picked, never
// sent as null; picked, it is {"cyber": program}.
func TestAccessProgramsInBody(t *testing.T) {
	for _, tc := range []struct {
		name string
		a    *codexapi.AccessPrograms
		want string // "" for none
	}{
		{"none", nil, ""},
		{"standard", &codexapi.AccessPrograms{Cyber: codexapi.ProgramStandard}, `"access_programs":{"cyber":"standard"}`},
		{"blue", &codexapi.AccessPrograms{Cyber: codexapi.ProgramDaybreakBlue}, `"access_programs":{"cyber":"daybreak_blue"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := json.Marshal(codexapi.ResponsesRequest{Model: "m", AccessPrograms: tc.a})
			if err != nil {
				t.Fatal(err)
			}
			s := string(b)
			if tc.want == "" {
				if strings.Contains(s, "access_programs") {
					t.Fatalf("body has access_programs: %s", s)
				}
				return
			}
			if !strings.Contains(s, tc.want) {
				t.Fatalf("body %s, want %s in it", s, tc.want)
			}
		})
	}
}
