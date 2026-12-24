package websearch

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

func commands(t *testing.T, args string) codexapi.SearchCommands {
	t.Helper()
	var c codexapi.SearchCommands
	if err := json.Unmarshal([]byte(args), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// Lesson 64: each mode in the words of a search request, and the rest as
// the web_search tool has it.
func TestSettings(t *testing.T) {
	for mode, want := range map[Mode]string{
		Cached:  `{"allowed_callers":["direct"],"external_web_access":false}`,
		Indexed: `{"allowed_callers":["direct"],"external_web_access":"indexed"}`,
		Live:    `{"allowed_callers":["direct"],"external_web_access":true}`,
	} {
		if b, err := json.Marshal(Config{Mode: mode}.Settings()); err != nil || string(b) != want {
			t.Errorf("%s: %s, %v; want %s", mode, b, err, want)
		}
	}
	c := Config{Mode: Cached, ContextSize: "low", AllowedDomains: []string{"sqlite.org"}, Location: Location{Country: "NZ"}}
	want := `{"user_location":{"type":"approximate","country":"NZ"},"search_context_size":"low","filters":{"allowed_domains":["sqlite.org"]},` +
		`"allowed_callers":["direct"],"external_web_access":false}`
	if b, _ := json.Marshal(c.Settings()); string(b) != want {
		t.Errorf("%s, want %s", b, want)
	}
}

// With some sites allowed, a call goes to no other: not by an address,
// however it is written, not by the sites a query names, not by a link.
func TestAllows(t *testing.T) {
	c := Config{Mode: Live, AllowedDomains: []string{"SQLite.org", "go.dev"}}
	for args, bad := range map[string]string{
		`{"search_query":[{"q":"wal"}]}`:                                               "",
		`{"search_query":[{"q":"wal","domains":["www.sqlite.org","go.dev"]}]}`:         "",
		`{"open":[{"ref_id":"turn0search0"},{"ref_id":"https://sqlite.org/wal"}]}`:     "",
		`{"open":[{"ref_id":"HTTPS://WWW.SQLite.ORG./wal"}]}`:                          "",
		`{"open":[{"ref_id":"go.dev/doc"}],"time":[{"utc_offset":"+08:00"}]}`:          "",
		`{"open":[{"ref_id":"https://example.com/"}]}`:                                 "https://example.com/ may not be opened",
		`{"open":[{"ref_id":"turn0search0"},{"ref_id":"example.com"}]}`:                "example.com may not be opened",
		`{"open":[{"ref_id":"https://notsqlite.org/"}]}`:                               "https://notsqlite.org/ may not be opened",
		`{"open":[{"ref_id":"https://sqlite.org@example.com/"}]}`:                      "may not be opened",
		`{"open":[{"ref_id":"https://example.com\\@sqlite.org/"}]}`:                    "may not be opened",
		`{"open":[{"ref_id":"https://sqlite.org.example.com/"}]}`:                      "may not be opened",
		`{"open":[{"ref_id":"ftp://sqlite.org/a"}]}`:                                   "may not be opened",
		`{"open":[{"ref_id":"file:///etc/passwd"}]}`:                                   "may not be opened",
		`{"open":[{"ref_id":""}]}`:                                                     "may not be opened",
		`{"find":[{"ref_id":"https://example.com/","pattern":"x"}]}`:                   "https://example.com/ may not be opened",
		`{"screenshot":[{"ref_id":"https://example.com/a.pdf","pageno":0}]}`:           "https://example.com/a.pdf may not be opened",
		`{"search_query":[{"q":"a"},{"q":"b","domains":["sqlite.org","sqlite.com"]}]}`: "sqlite.com may not be searched",
		`{"image_query":[{"q":"b","domains":["example.com"]}]}`:                        "example.com may not be searched",
		`{"click":[{"ref_id":"turn1view0","id":17}]}`:                                  "open its address instead",
	} {
		err := c.Allows(commands(t, args))
		if bad == "" {
			if err != nil {
				t.Errorf("%s: %v", args, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), bad) || !strings.HasSuffix(err.Error(), "the user allows only these sites: SQLite.org, go.dev") {
			t.Errorf("%s: %v, want %q", args, err, bad)
		}
	}
	if err := (Config{Mode: Live}).Allows(commands(t, `{"open":[{"ref_id":"https://example.com/"}],"click":[{"ref_id":"turn1view0","id":1}]}`)); err != nil {
		t.Errorf("any site: %v", err)
	}
}

func TestDescribeCommands(t *testing.T) {
	for args, want := range map[string]string{
		`{}`:                          "",
		`{"search_query":[{"q":""}]}`: "",
		`{"response_length":"short"}`: "",
		`{"search_query":[{"q":"sqlite wal"}],"response_length":"short"}`:      "sqlite wal",
		`{"search_query":[{"q":"a"},{"q":"b"}],"open":[{"ref_id":"turn0x1"}]}`: "a (+2 more)",
		`{"open":[{"ref_id":"https://go.dev/"}]}`:                              "https://go.dev/",
		`{"click":[{"ref_id":"turn1view0","id":17}]}`:                          "link 17 in turn1view0",
		`{"find":[{"ref_id":"turn1view0","pattern":"checkpoint"}]}`:            "'checkpoint' in turn1view0",
		`{"screenshot":[{"ref_id":"turn1view0","pageno":0}]}`:                  "page 1 of turn1view0",
		`{"finance":[{"ticker":"BTC","type":"crypto","market":""}]}`:           "price of BTC",
		`{"weather":[{"location":"NZ, Otago, Dunedin"}]}`:                      "weather in NZ, Otago, Dunedin",
		`{"sports":[{"fn":"standings","league":"nba"}]}`:                       "nba standings",
		`{"time":[{"utc_offset":"+08:00"}]}`:                                   "time at UTC+08:00",
	} {
		if got := DescribeCommands(commands(t, args)); got != want {
			t.Errorf("%s: %q, want %q", args, got, want)
		}
	}
}
