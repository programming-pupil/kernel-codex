package apitest_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
)

var library = []apitest.Page{
	{URL: "https://sqlite.test/wal", Title: "Write-Ahead Logging", Text: "The original content is preserved.\n2.1. Checkpointing\nPRAGMA wal_checkpoint runs one."},
	{URL: "https://sqlite.test/news", Title: "News", Text: "3.99.0 is out."},
}

// Lesson 64: a Web finds pages by a word, and names them; a name opens
// its page for the id it was given to, and for no other: that is an error
// in words, with no error in the status. A page's address opens for
// anybody.
func TestWeb(t *testing.T) {
	w := &apitest.Web{Pages: library}
	do := func(id string, c codexapi.SearchCommands) string {
		return w.Reply(0, codexapi.SearchRequest{ID: id, Commands: c}).Output
	}
	open := func(ref string) codexapi.SearchCommands {
		return codexapi.SearchCommands{Open: []codexapi.OpenPage{{RefID: ref}}}
	}
	if got := do("a", codexapi.SearchCommands{SearchQuery: []codexapi.SearchQuery{{Q: "wal"}, {Q: "news"}}}); !strings.HasPrefix(got,
		"Write-Ahead Logging (https://sqlite.test/wal)\n\ue200cite\ue202turn0search0\ue201 [wordlim: 200] ") ||
		!strings.Contains(got, "\n"+strings.Repeat("-", 80)+"\nNews (https://sqlite.test/news)\n\ue200cite\ue202turn0search1\ue201 ") {
		t.Errorf("search:\n%s", got)
	}
	if got := do("a", open("turn0search1")); !strings.Contains(got, "turn1view0") || !strings.Contains(got, "Total lines: 1\nL0: 3.99.0 is out.\n") {
		t.Errorf("open:\n%s", got)
	}
	if got := do("a", codexapi.SearchCommands{Find: []codexapi.FindInPage{{RefID: "turn0search0", Pattern: "Checkpointing"}}}); !strings.Contains(got, "Total lines: 3\nL1: 2.1. Checkpointing\nL2: ") {
		t.Errorf("find:\n%s", got)
	}
	if got := do("b", open("turn0search1")); !strings.Contains(got, "Internal Error ()\n") || !strings.Contains(got, "invalid ref_id") || strings.Contains(got, "3.99.0") {
		t.Errorf("another id:\n%s", got)
	}
	if got := do("b", open("https://sqlite.test/news")); !strings.Contains(got, "L0: 3.99.0 is out.") {
		t.Errorf("an address:\n%s", got)
	}
}

// ServeSearch is at /alpha/search next to the API, checks the token, wants
// an id and a model, and cuts the text to what was asked for; without it
// there is nothing there.
func TestServeSearch(t *testing.T) {
	s := apitest.New(t)
	c := &codexapi.Client{BaseURL: s.At("/openai"), APIKey: "test"}
	req := codexapi.SearchRequest{ID: "a", Model: "m", MaxOutputTokens: 5, Commands: codexapi.SearchCommands{SearchQuery: []codexapi.SearchQuery{{Q: "news"}}}}
	status := func(req codexapi.SearchRequest) int {
		var ae *codexapi.APIError
		if _, err := c.Search(context.Background(), req); errors.As(err, &ae) {
			return ae.StatusCode
		}
		return http.StatusOK
	}
	if got := status(req); got != http.StatusNotFound {
		t.Errorf("no search: %d", got)
	}
	s.ServeSearch((&apitest.Web{Pages: library}).Reply)
	reply, err := c.Search(context.Background(), req)
	if err != nil || reply.Output != "News (https://sqlite..." {
		t.Fatalf("%+v, %v", reply, err)
	}
	if got := status(codexapi.SearchRequest{ID: "a"}); got != http.StatusBadRequest {
		t.Errorf("no model: %d", got)
	}
	s.Accept(func(token string) bool { return token != "test" })
	if got := status(req); got != http.StatusUnauthorized {
		t.Errorf("a wrong key: %d", got)
	}
	if got := s.Searches(); len(got) != 3 || got[0].Commands.SearchQuery[0].Q != "news" || got[0].Header.Get("Authorization") != "Bearer test" {
		t.Errorf("searches %+v", got)
	}
}
