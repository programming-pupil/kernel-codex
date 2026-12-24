package websearch_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// TestTool: each mode as the request has it, and what else is set.
func TestTool(t *testing.T) {
	for _, tt := range []struct {
		c    websearch.Config
		want string // "": no tool
	}{
		{websearch.Config{}, ""},
		{websearch.Config{Mode: websearch.Disabled, ContextSize: "low"}, ""},
		{websearch.Config{Mode: websearch.Cached}, `{"type":"web_search","external_web_access":false}`},
		{websearch.Config{Mode: websearch.Indexed}, `{"type":"web_search","external_web_access":true,"indexed_web_access":true}`},
		{websearch.Config{Mode: websearch.Live}, `{"type":"web_search","external_web_access":true}`},
		{websearch.Config{Mode: websearch.Live, ContextSize: "high", AllowedDomains: []string{"sqlite.org", "go.dev"},
			Location: websearch.Location{Country: "NZ", Region: "Auckland", City: "Auckland", Timezone: "Pacific/Auckland"}},
			`{"type":"web_search","external_web_access":true,"filters":{"allowed_domains":["sqlite.org","go.dev"]},` +
				`"user_location":{"type":"approximate","country":"NZ","region":"Auckland","city":"Auckland","timezone":"Pacific/Auckland"},"search_context_size":"high"}`},
	} {
		tool, ok := tt.c.Tool()
		if ok != (tt.want != "") || ok != tt.c.On() {
			t.Errorf("%+v: a tool %v, On %v", tt.c, ok, tt.c.On())
			continue
		}
		if b, _ := json.Marshal(tool); ok && string(b) != tt.want {
			t.Errorf("%+v:\n%s\nwant\n%s", tt.c, b, tt.want)
		}
	}
}

// TestCheck: what would make every search fail, or find nothing, is said
// before one goes out.
func TestCheck(t *testing.T) {
	many := make([]string, 101)
	for i := range many {
		many[i] = fmt.Sprintf("site%d.example", i)
	}
	for _, tt := range []struct {
		c    websearch.Config
		want string // in the error; "": none
	}{
		{websearch.Config{}, ""},
		{websearch.Config{Mode: websearch.Live, ContextSize: "low", AllowedDomains: many[:100]}, ""},
		{websearch.Config{Mode: "always"}, `mode "always": want one of disabled, cached, indexed, live`},
		{websearch.Config{ContextSize: "huge"}, `context size "huge": want one of low, medium, high`},
		{websearch.Config{AllowedDomains: many}, "101 allowed domains: the API takes 100"},
		{websearch.Config{AllowedDomains: []string{"go.dev", "https://sqlite.org"}}, `allowed domain "https://sqlite.org": want a domain alone`},
		{websearch.Config{AllowedDomains: []string{"go.dev/doc"}}, `allowed domain "go.dev/doc"`},
		{websearch.Config{AllowedDomains: []string{""}}, `allowed domain ""`},
	} {
		err := tt.c.Check()
		if (err == nil) != (tt.want == "") || err != nil && !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%+v: %v, want %q", tt.c, err, tt.want)
		}
	}
}

// TestWithin: a mode that may not be had gives way to one that may, never
// to a search the user did not ask for.
func TestWithin(t *testing.T) {
	const c, i, l, d = websearch.Cached, websearch.Indexed, websearch.Live, websearch.Disabled
	for _, tt := range []struct {
		want, get websearch.Mode
		allowed   []websearch.Mode
	}{
		{l, l, []websearch.Mode{l, c}},
		{l, c, []websearch.Mode{i, c}}, // cached before indexed, whatever the list's order
		{c, i, []websearch.Mode{l, i}},
		{i, l, []websearch.Mode{l}},
		{l, d, []websearch.Mode{d}},
		{c, d, nil},
		{d, d, []websearch.Mode{l}},
		{"", "", []websearch.Mode{l}},
	} {
		if got := tt.want.Within(tt.allowed); got != tt.get {
			t.Errorf("%q within %q: %q, want %q", tt.want, tt.allowed, got, tt.get)
		}
	}
}

// TestDescribe: what the server did, in a line.
func TestDescribe(t *testing.T) {
	for action, want := range map[string]string{
		`{"type":"search","query":"go 1.27","queries":["go 1.27"]}`:               "go 1.27",
		`{"type":"search","query":"go 1.27","queries":["go 1.27","golang 1.27"]}`: "go 1.27 (+1 more)",
		`{"type":"search","queries":["a","b","c"]}`:                               "a (+2 more)",
		`{"type":"open_page","url":"https://go.dev/dl/"}`:                         "https://go.dev/dl/",
		`{"type":"find_in_page","url":"https://go.dev/dl/","pattern":"arm64"}`:    "'arm64' in https://go.dev/dl/",
		`{"type":"find_in_page","pattern":"arm64"}`:                               "'arm64'",
		`{"type":"find_in_page","url":"https://go.dev/dl/"}`:                      "https://go.dev/dl/",
		`{"type":"telephone"}`:                                                    "",
		``:                                                                        "",
	} {
		if got := websearch.Describe(codexapi.Item{Type: "web_search_call", Action: json.RawMessage(action)}); got != want {
			t.Errorf("%s: %q, want %q", action, got, want)
		}
	}
}
