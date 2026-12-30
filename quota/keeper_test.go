package quota_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/quota"
)

// used are the headers of a server that has used percent of a window of five
// hours that has an hour to go.
func used(percent float64) http.Header {
	return http.Header{"x-codex-primary-used-percent": {strconv.FormatFloat(percent, 'f', -1, 64)}, "x-codex-primary-window-minutes": {"300"},
		"x-codex-primary-reset-at": {strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)}}
}

func five(t *testing.T, k *quota.Keeper) *quota.Window {
	t.Helper()
	gs := k.Groups()
	if len(gs) != 1 || gs[0].ID != "codex" || gs[0].Primary == nil {
		t.Fatalf("not one group with a window: %+v", gs)
	}
	return gs[0].Primary
}

// readAll sends p and reads the reply to its end.
func readAll(m model.Model, p model.Prompt) error {
	s, err := m.Stream(context.Background(), p)
	if err != nil {
		return err
	}
	defer s.Close()
	for {
		if _, err := s.Recv(); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
	}
}

// TestHeardEverywhere: whichever way a reply comes, and whether it is one or
// an error, what it says of the limits gets to the Keeper.
func TestHeardEverywhere(t *testing.T) {
	refused := &codexapi.APIError{StatusCode: 429, Type: "usage_limit_reached", Message: "The usage limit has been reached"}
	ask := model.Prompt{Model: "gpt-6-luna", Input: []codexapi.Item{codexapi.UserMessage("hello")}}
	for _, c := range []struct {
		name   string
		script []modeltest.Reply
		send   func(c *codexapi.Client) error
		fails  bool
	}{
		{"streaming", []modeltest.Reply{modeltest.Answer("hi")}, func(c *codexapi.Client) error { return readAll(model.Streaming{Client: c}, ask) }, false},
		{"refused", []modeltest.Reply{modeltest.Fail(refused)}, func(c *codexapi.Client) error { return readAll(model.Streaming{Client: c}, ask) }, true},
		{"WebSocket", []modeltest.Reply{modeltest.Answer("hi")}, func(c *codexapi.Client) error { return readAll(&model.WebSocket{Client: c}, ask) }, false},
		{"WebSocket, refused", []modeltest.Reply{modeltest.Fail(refused)}, func(c *codexapi.Client) error { return readAll(&model.WebSocket{Client: c}, ask) }, true},
		{"WebSocket, a warmup", nil, func(c *codexapi.Client) error {
			_, err := (&model.WebSocket{Client: c}).Prewarm(context.Background(), ask)
			return err
		}, false},
		{"a search", nil, func(c *codexapi.Client) error {
			_, err := c.Search(context.Background(), codexapi.SearchRequest{Model: "gpt-6-luna"})
			return err
		}, true}, // the server has no such address: a 404 speaks too
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := apitest.New(t, c.script...)
			srv.SayLimits(func() http.Header { return used(72.5) })
			k := quota.NewKeeper()
			client := &codexapi.Client{BaseURL: srv.URL(), APIKey: "test-key-1"}
			client.Heard = k.Heard
			before := time.Now()
			if err := c.send(client); (err != nil) != c.fails {
				t.Fatalf("err = %v", err)
			}
			w := five(t, k)
			if w.Used != 72.5 || w.Minutes != 300 || time.Until(w.Resets) < 59*time.Minute || time.Until(w.Resets) > time.Hour {
				t.Errorf("%+v", w)
			}
			if w.Asked.Before(before) || w.Got.Before(w.Asked) || w.Got.After(time.Now()) {
				t.Errorf("asked %v, got %v", w.Asked, w.Got)
			}
		})
	}
}

// TestHeardOfAKey: an API key's limits come with a reply over HTTP, one set
// for each model.
func TestHeardOfAKey(t *testing.T) {
	srv := apitest.New(t, modeltest.Answer("a"), modeltest.Answer("b"))
	left := 90
	srv.SayLimits(func() http.Header {
		left -= 10
		return http.Header{"x-ratelimit-limit-requests": {"100"}, "x-ratelimit-remaining-requests": {strconv.Itoa(left)}, "x-ratelimit-reset-requests": {"12s"}}
	})
	k, client := quota.NewKeeper(), &codexapi.Client{BaseURL: srv.URL(), APIKey: "test-key-1"}
	client.Heard = k.Heard
	for _, m := range []string{"gpt-6-luna", "gpt-6-sol"} {
		if err := readAll(model.Streaming{Client: client}, model.Prompt{Model: m, Input: []codexapi.Item{codexapi.UserMessage("hello")}}); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, g := range k.Groups() {
		got = append(got, fmt.Sprint(g.Model, " ", g.Requests.Left, " of ", g.Requests.Limit, " ", g.Requests.Full.Sub(g.Requests.Got)))
	}
	if want := []string{"gpt-6-luna 80 of 100 12s", "gpt-6-sol 70 of 100 12s"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestKeeperSkew: an event has no Date. The clock is known from the last reply
// that had one, the handshake's.
func TestKeeperSkew(t *testing.T) {
	now := time.Now()
	server := now.Add(2 * time.Hour) // this computer is two hours slow
	k := quota.NewKeeper()
	k.Heard(codexapi.Heard{Asked: now, Got: now, Header: http.Header{"Date": {server.UTC().Format(http.TimeFormat)}}})
	k.Heard(codexapi.Heard{Asked: now, Got: now, Event: fmt.Appendf(nil, `{"type":"codex.rate_limits","rate_limits":{"primary":{"used_percent":5,"reset_at":%d}}}`, server.Add(time.Hour).Unix())})
	if d := five(t, k).Resets.Sub(now) - time.Hour; d.Abs() > 2*time.Second {
		t.Errorf("off by %v", d)
	}
}

// ahead is a server whose clock is so far ahead of this computer's.
type ahead time.Duration

func (d ahead) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil {
		resp.Header.Set("Date", time.Now().Add(time.Duration(d)).UTC().Format(http.TimeFormat))
	}
	return resp, err
}

// TestHandshakeClock: over a WebSocket the handshake is all that says what
// time it is on the server.
func TestHandshakeClock(t *testing.T) {
	srv := apitest.New(t, modeltest.Answer("hi"))
	srv.SayLimits(func() http.Header {
		h := used(5)
		h["x-codex-primary-reset-at"] = []string{strconv.FormatInt(time.Now().Add(3*time.Hour).Unix(), 10)}
		return h
	})
	k := quota.NewKeeper()
	client := &codexapi.Client{BaseURL: srv.URL(), APIKey: "test-key-1", HTTP: &http.Client{Transport: ahead(2 * time.Hour)}, Heard: k.Heard}
	if err := readAll(&model.WebSocket{Client: client}, model.Prompt{Model: "gpt-6-luna", Input: []codexapi.Item{codexapi.UserMessage("hello")}}); err != nil {
		t.Fatal(err)
	}
	if d := time.Until(five(t, k).Resets) - time.Hour; d.Abs() > time.Minute {
		t.Errorf("off by %v", d)
	}
}

// TestWatch: every watcher is told, and none that has stopped; and the Keeper
// can be read while others write to it.
func TestWatch(t *testing.T) {
	k := quota.NewKeeper()
	var a, b int
	stopA := k.Watch(func(quota.Notice) { a++ })
	k.Watch(func(quota.Notice) { b++ })
	hear := func(percent float64) {
		now := time.Now()
		h := http.Header{}
		for name, v := range used(percent) {
			h.Set(name, v[0])
		}
		k.Heard(codexapi.Heard{Asked: now, Got: now, Header: h})
	}
	hear(60)
	stopA()
	hear(80)
	if a != 1 || b != 2 {
		t.Errorf("told %d and %d times", a, b)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 50 {
				hear(float64(i*10 + j%10))
				for _, g := range k.Groups() {
					_ = g.Lines(time.Now())
				}
			}
		})
	}
	wg.Wait()
}
