package apitest_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 34: the fake serves the catalog next to the API, or at an address
// of its own, checks the token as for a request for the model, and counts
// the GETs.
func TestServeModels(t *testing.T) {
	s := apitest.New(t)
	s.ServeModels("", func(n int) apitest.ModelsReply {
		return apitest.ModelsReply{Catalog: []byte(`{"models":[]}`), ETag: `"v1"`}
	})
	c := &codexapi.Client{BaseURL: s.URL(), APIKey: "test"}
	reply, err := c.ListModels(context.Background(), "", "0.172.0")
	if err != nil || reply.ETag != `"v1"` || string(reply.Body) != `{"models":[]}` {
		t.Fatalf("reply %+v, %v", reply, err)
	}
	rs := s.Requests()
	if len(rs) != 1 || rs[0].Path != "/v1/models" || rs[0].Query.Get("client_version") != "0.172.0" {
		t.Fatalf("requests %+v", rs)
	}

	s.ServeModels("/catalog", func(n int) apitest.ModelsReply {
		return apitest.ModelsReply{Err: &codexapi.APIError{StatusCode: http.StatusForbidden, Message: "no"}}
	})
	s.Accept(func(token string) bool { return token == "test" })
	_, err = c.ListModels(context.Background(), s.ModelsURL("/catalog"), "0.172.0")
	var ae *codexapi.APIError
	if !errors.As(err, &ae) || ae.StatusCode != http.StatusForbidden {
		t.Fatalf("err = %v", err)
	}
	c.APIKey = "wrong"
	if _, err = c.ListModels(context.Background(), s.ModelsURL("/catalog"), "0.172.0"); !errors.As(err, &ae) ||
		ae.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a wrong key: %v", err)
	}
	if s.ModelsFetched() != 2 {
		t.Fatalf("%d GETs counted, want 2: the one refused for its key is not", s.ModelsFetched())
	}
}

// A reply whose Header has X-Models-Etag carries it over HTTP in the
// header, over a WebSocket in codex.response.metadata: either way the
// client hands it out first. modeltest, one layer up, does the same.
func TestModelsETagReplies(t *testing.T) {
	reply := modeltest.Answer("hi")
	reply.Header = http.Header{codexapi.ModelsETagHeader: {`"v2"`}}
	s := apitest.New(t, reply, reply)
	c := wsClient(s)
	first := func(st *codexapi.EventStream) codexapi.Event {
		evs, err := readAll(st)
		if err != nil || len(evs) < 2 {
			t.Fatalf("%v, %v", evs, err)
		}
		return evs[0]
	}
	st, err := c.Stream(context.Background(), codexapi.ResponsesRequest{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if ev := first(st); ev != (codexapi.ModelsETag{ETag: `"v2"`}) {
		t.Fatalf("over HTTP: %v", ev)
	}
	st, err = connect(t, c).Stream(context.Background(), codexapi.ResponsesRequest{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if ev := first(st); ev != (codexapi.ModelsETag{ETag: `"v2"`}) {
		t.Fatalf("over a WebSocket: %v", ev)
	}

	m := modeltest.New(t, reply)
	ms, err := m.Stream(context.Background(), model.Prompt{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("hi")}})
	if err != nil {
		t.Fatal(err)
	}
	if ev, err := ms.Recv(); err != nil || ev != (codexapi.ModelsETag{ETag: `"v2"`}) {
		t.Fatalf("modeltest: %v, %v", ev, err)
	}
}
