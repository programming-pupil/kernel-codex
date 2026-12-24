package codexapi

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestWebSearchStream: a real reply that searched first, then answered
// (testdata, from lesson 63). The search is one item, started with
// nothing said of it, whole once it is done; the events in between are
// let go. The answer has its sources with it. No call for the program to
// run, and the search goes back into the next request as it came.
func TestWebSearchStream(t *testing.T) {
	events, err := recorded(t, "web_search.sse")
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	var search, answer Item
	for _, ev := range events {
		switch ev := ev.(type) {
		case OutputItemAdded:
			kinds = append(kinds, "+"+ev.Item.Type)
			if ev.Item.Type == "web_search_call" && !reflect.DeepEqual(ev.Item.WebSearchAction(), WebSearchAction{}) {
				t.Errorf("started with an action: %s", ev.Item.Action)
			}
		case OutputItemDone:
			kinds = append(kinds, ev.Item.Type)
			switch ev.Item.Type {
			case "web_search_call":
				search = ev.Item
			case "message":
				answer = ev.Item
			}
			if ev.Item.IsToolCall() || ev.Item.IsToolOutput() {
				t.Errorf("%s is taken for a call to answer", ev.Item.Type)
			}
		}
	}
	if got, want := strings.Join(kinds, " "), "+reasoning reasoning +web_search_call web_search_call +reasoning reasoning +message message"; got != want {
		t.Errorf("items %s, want %s", got, want)
	}
	first, second := "site:sqlite.org/releaselog latest SQLite release version date", "SQLite latest stable release 2026"
	if got, want := search.WebSearchAction(), (WebSearchAction{Type: ActionSearch, Query: first, Queries: []string{first, second}}); !reflect.DeepEqual(got, want) {
		t.Errorf("action %+v, want %+v", got, want)
	}
	if len(answer.Content) != 1 || !strings.Contains(string(answer.Content[0].Annotations), `"url_citation"`) {
		t.Errorf("answer %+v", answer)
	}

	b, err := json.Marshal(search)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"web_search_call","id":"` + search.ID + `","status":"completed","action":{"type":"search","queries":["` +
		first + `","` + second + `"],"query":"` + first + `"}}`
	if string(b) != want {
		t.Errorf("goes back as\n%s\nwant\n%s", b, want)
	}
	var back Item
	if err := json.Unmarshal(b, &back); err != nil || !reflect.DeepEqual(back, search) {
		t.Errorf("read back as %+v (%v), want %+v", back, err, search)
	}
}

// TestWebSearchActions: the other things the server does, as it was seen
// to say them, and one kcodex does not know.
func TestWebSearchActions(t *testing.T) {
	for action, want := range map[string]WebSearchAction{
		`{"type":"open_page","url":"https://go.dev/VERSION?m=text"}`:               {Type: ActionOpenPage, URL: "https://go.dev/VERSION?m=text"},
		`{"type":"find_in_page","url":"https://go.dev/doc/","pattern":"iterator"}`: {Type: ActionFindInPage, URL: "https://go.dev/doc/", Pattern: "iterator"},
		`{"type":"open_page","url":null}`:                                          {Type: ActionOpenPage},
		`{"type":"telephone","number":7}`:                                          {Type: "telephone"},
		``:                                                                         {},
		`{"type":7}`:                                                               {},
	} {
		if got := (Item{Type: "web_search_call", Action: json.RawMessage(action)}).WebSearchAction(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", action, got, want)
		}
	}
}

// TestWebSearchToolJSON: the tool goes with its type and what was set,
// nothing of a function's; and is read back the same.
func TestWebSearchToolJSON(t *testing.T) {
	yes, no := true, false
	for want, ws := range map[string]WebSearch{
		`{"type":"web_search"}`:                                                      {},
		`{"type":"web_search","external_web_access":false}`:                          {ExternalWebAccess: &no},
		`{"type":"web_search","external_web_access":true,"indexed_web_access":true}`: {ExternalWebAccess: &yes, IndexedWebAccess: &yes},
		`{"type":"web_search","external_web_access":true,"filters":{"allowed_domains":["sqlite.org"]},` +
			`"user_location":{"type":"approximate","country":"NZ","timezone":"Pacific/Auckland"},"search_context_size":"low"}`: {
			ExternalWebAccess: &yes, SearchContextSize: "low", Filters: &WebSearchFilters{AllowedDomains: []string{"sqlite.org"}},
			UserLocation: &UserLocation{Type: "approximate", Country: "NZ", Timezone: "Pacific/Auckland"}},
	} {
		tool := HostedWebSearch(ws)
		b, err := json.Marshal(tool)
		if err != nil || string(b) != want {
			t.Errorf("%s (%v), want %s", b, err, want)
		}
		var back Tool
		if err := json.Unmarshal(b, &back); err != nil || !reflect.DeepEqual(back, tool) || !back.Hosted() {
			t.Errorf("read back as %+v (%v), want %+v", back, err, tool)
		}
	}
	var fn Tool
	if err := json.Unmarshal([]byte(`{"type":"function","name":"web_search","parameters":{"type":"object"}}`), &fn); err != nil || fn.Hosted() || fn.WebSearch != nil {
		t.Errorf("a function called web_search: %+v (%v)", fn, err)
	}
}
