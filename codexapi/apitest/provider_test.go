package apitest_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestAtAndRequests: At moves the API to another path, as Azure's base
// URL ends in /openai; Requests says where each request went, its query
// and its headers, the 404 of one sent to the old path too. Lesson 26.
func TestAtAndRequests(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("ok"))
	base := s.At("/openai")
	req := codexapi.ResponsesRequest{Model: "gpt-6-luna", Input: []codexapi.Item{codexapi.UserMessage("hi")}}

	_, err := (&codexapi.Client{BaseURL: s.URL()}).Stream(context.Background(), req)
	if ae := (*codexapi.APIError)(nil); !errors.As(err, &ae) || ae.StatusCode != http.StatusNotFound {
		t.Fatalf("at /v1: %v, want a 404", err)
	}
	c := &codexapi.Client{BaseURL: base, APIKey: "test-key-1", Query: url.Values{"api-version": {"2025-04-01-preview"}},
		Header: http.Header{"X-Team": {"course"}}}
	st, err := c.Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := st.Recv(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
	_ = st.Close()

	got := s.Requests()
	if len(got) != 2 || got[0].Path != "/v1/responses" || got[1].Path != "/openai/responses" {
		t.Fatalf("requests went to %v", got)
	}
	if r := got[1]; r.Query.Get("api-version") != "2025-04-01-preview" || r.Header.Get("X-Team") != "course" ||
		r.Header.Get("Authorization") != "Bearer test-key-1" {
		t.Errorf("second request: query %v, headers %v", r.Query, r.Header)
	}
	if _, ok := got[0].Header["Authorization"]; ok {
		t.Error("the first request had no key, yet sent Authorization")
	}
	if n := len(s.Prompts()); n != 1 {
		t.Errorf("%d prompts, want the second request's only: the first went nowhere", n)
	}
}
