package session

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/quota"
)

// says has k hear that percent of five hours is used.
func says(k *quota.Keeper, percent float64) {
	now := time.Now()
	h := http.Header{}
	h.Set("x-codex-primary-used-percent", strconv.FormatFloat(percent, 'f', -1, 64))
	h.Set("x-codex-primary-window-minutes", "300")
	h.Set("x-codex-primary-reset-at", strconv.FormatInt(now.Add(time.Hour).Unix(), 10))
	k.Heard(codexapi.Heard{Asked: now, Got: now, Header: h})
}

// lows are the uses that the LimitLow events of s waiting to be read tell of.
func lows(t *testing.T, s *Session) (all []float64) {
	t.Helper()
	now, cancel := context.WithCancel(t.Context())
	cancel() // read what is there, wait for nothing
	for {
		ev, err := s.NextEvent(now)
		if err != nil {
			return all
		}
		if low, ok := ev.Msg.(LimitLow); ok {
			if ev.ID != "" {
				t.Errorf("LimitLow of turn %q", ev.ID)
			}
			all = append(all, low.Window.Used)
		}
	}
}

// TestLimitLow: a session hands on what the account's Keeper has to say, once,
// with no turn's id; two sessions of one account both do; and one that is
// closed is not told any more.
func TestLimitLow(t *testing.T) {
	k := quota.NewKeeper()
	var both [2]*Session
	for i := range both {
		c := config(modeltest.New(t))
		c.Limits = k
		s := Start(t.Context(), c)
		t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
		both[i] = s
	}
	says(k, 40)
	says(k, 91)
	says(k, 92)
	if a, b := lows(t, both[0]), lows(t, both[1]); !slices.Equal(a, []float64{91}) || !slices.Equal(b, a) {
		t.Errorf("told of %v and %v, want 91 each", a, b)
	}
	if err := both[0].ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	says(k, 96)
	if a, b := lows(t, both[0]), lows(t, both[1]); a != nil || !slices.Equal(b, []float64{96}) {
		t.Errorf("with one closed: told of %v and %v, want nothing and 96", a, b)
	}
}
