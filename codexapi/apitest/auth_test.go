package apitest_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// creds are Credentials that hand out the tokens of a list: Token the
// first, each Refresh the next. They note what Refresh was told.
type creds struct {
	mu       sync.Mutex
	tokens   []string
	at       int
	rejected []string
	tokenErr error // Token fails with it
	fail     error // Refresh fails with it
}

func (c *creds) Token(context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tokenErr != nil {
		return "", c.tokenErr
	}
	return c.tokens[c.at], nil
}

func (c *creds) Refresh(_ context.Context, rejected string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rejected = append(c.rejected, rejected)
	if c.fail != nil {
		return "", c.fail
	}
	if c.at+1 == len(c.tokens) {
		return "", codexapi.ErrNoRefresh
	}
	c.at++
	return c.tokens[c.at], nil
}

// only accepts the one token.
func only(token string) func(string) bool { return func(t string) bool { return t == token } }

// call streams one request with c, and reads the reply to its end. (The
// fake streams only: codexapi's own tests cover Create.)
func call(c *codexapi.Client) error {
	req := codexapi.ResponsesRequest{Model: "gpt-6-luna", Input: []codexapi.Item{codexapi.UserMessage("hi")}}
	st, err := c.Stream(context.Background(), req)
	if err != nil {
		return err
	}
	defer st.Close()
	for {
		if _, err := st.Recv(); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
	}
}

// tokens are the tokens the requests s got were sent with, in order.
func tokens(s *apitest.Server) []string {
	var out []string
	for _, r := range s.Requests() {
		out = append(out, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	}
	return out
}

// TestAuthToken: with Auth, the token of each request is Auth's, not
// APIKey. A token the server says no to gets the API's own 401: its code,
// its message. Lesson 27.
func TestAuthToken(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("ok"))
	s.Accept(only("test-token-1"))
	if err := call(&codexapi.Client{BaseURL: s.URL(), APIKey: "test-key-1",
		Auth: &creds{tokens: []string{"test-token-1"}}}); err != nil {
		t.Fatal(err)
	}
	if got := tokens(s); len(got) != 1 || got[0] != "test-token-1" {
		t.Errorf("sent with %q, want Auth's token", got)
	}

	s = apitest.New(t)
	s.Accept(only("test-token-1"))
	err := call(&codexapi.Client{BaseURL: s.URL(), APIKey: "test-token-0"})
	ae := (*codexapi.APIError)(nil)
	if !errors.As(err, &ae) || ae.StatusCode != http.StatusUnauthorized || ae.Code != "invalid_api_key" ||
		!strings.HasPrefix(ae.Message, "Incorrect API key provided: test-token-0.") {
		t.Fatalf("a wrong key: %v, want the API's 401", err)
	}
}

// TestAuthRefreshAfter401: a 401 to Auth's token gets one more try, with
// the token Refresh gives for the one rejected. Lesson 27.
func TestAuthRefreshAfter401(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("ok"))
	s.Accept(only("test-token-2"))
	c := &creds{tokens: []string{"test-token-1", "test-token-2"}}
	if err := call(&codexapi.Client{BaseURL: s.URL(), Auth: c}); err != nil {
		t.Fatal(err)
	}
	if got := tokens(s); strings.Join(got, " ") != "test-token-1 test-token-2" {
		t.Errorf("sent with %q, want the old token, then the new", got)
	}
	if strings.Join(c.rejected, " ") != "test-token-1" {
		t.Errorf("Refresh was told %q were rejected", c.rejected)
	}
}

// TestAuthRefreshOnce: the second try is the last. A new token the server
// says no to too, no new token to give, a Refresh that fails: the 401
// stands, and says why. Lesson 27.
func TestAuthRefreshOnce(t *testing.T) {
	refreshErr := errors.New("provider auth command `print-token` exited with status 1: not signed in")
	for _, tc := range []struct {
		name  string
		creds *creds
		sent  string
	}{
		{"rejected again", &creds{tokens: []string{"test-token-1", "test-token-2", "test-token-3"}}, "test-token-1 test-token-2"},
		{"no other", &creds{tokens: []string{"test-token-1"}}, "test-token-1"},
		{"refresh fails", &creds{tokens: []string{"test-token-1", "test-token-2"}, fail: refreshErr}, "test-token-1"},
	} {
		s := apitest.New(t)
		s.Accept(only("test-token-9"))
		err := call(&codexapi.Client{BaseURL: s.URL(), Auth: tc.creds})
		ae := (*codexapi.APIError)(nil)
		if !errors.As(err, &ae) || ae.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: %v, want the 401", tc.name, err)
		}
		if tc.creds.fail != nil && !errors.Is(err, refreshErr) {
			t.Errorf("%s: %v, want it to say why there is no new token", tc.name, err)
		}
		if got := strings.Join(tokens(s), " "); got != tc.sent {
			t.Errorf("%s: sent with %q, want %q", tc.name, got, tc.sent)
		}
	}
}

// TestAuthTokenFails: no token, no request. Lesson 27.
func TestAuthTokenFails(t *testing.T) {
	s := apitest.New(t)
	tokenErr := errors.New("provider auth command `print-token` timed out after 5000 ms")
	err := call(&codexapi.Client{BaseURL: s.URL(), Auth: &creds{tokenErr: tokenErr}})
	if !errors.Is(err, tokenErr) {
		t.Errorf("got %v, want the command's error", err)
	}
	if n := len(s.Requests()); n != 0 {
		t.Errorf("%d requests went out with no token", n)
	}
}
