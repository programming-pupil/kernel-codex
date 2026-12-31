package promptcache_test

import (
	"testing"
	"time"

	kclock "github.com/programming-pupil/kernel-codex/clock"
	"github.com/programming-pupil/kernel-codex/promptcache"
)

// TestKept: half an hour from the last time it was read, or, asked for twelve hours, those from
// the first time, whichever is later.
func TestKept(t *testing.T) {
	now := time.Now()
	at := func(ago time.Duration) time.Time { return now.Add(-ago) }
	const m, h = time.Minute, time.Hour
	for _, tt := range []struct {
		name       string
		from, read time.Time
		ttl        string
		want       time.Duration
	}{
		{"nobody asked yet", time.Time{}, time.Time{}, "", 0},
		{"just now", at(0), at(0), "", 30 * m},
		{"read again", at(20 * h), at(25 * m), "30m", 5 * m},
		{"half an hour ago", at(30 * m), at(30 * m), "", 0},
		{"long ago", at(3 * h), at(3 * h), "", 0},
		{"for twelve hours", at(3 * h), at(3 * h), promptcache.TTL12h, 9 * h},
		{"for twelve hours, and read since", at(3 * h), at(1 * h), promptcache.TTL12h, 9 * h},
		{"for twelve hours, which are over", at(13 * h), at(25 * m), promptcache.TTL12h, 5 * m},
		{"for twelve hours, and both are over", at(13 * h), at(31 * m), promptcache.TTL12h, 0},
		{"for twelve hours, from nobody knows when", time.Time{}, at(31 * m), promptcache.TTL12h, 0},
	} {
		got := promptcache.Kept{From: tt.from, Read: tt.read}.Left(tt.ttl, func(t time.Time) time.Duration { return kclock.Between(t, now) })
		if got != tt.want {
			t.Errorf("%s: %v left, want %v", tt.name, got, tt.want)
		}
	}
}

// TestKeptAsked: a request that found nothing begins the twelve hours; one that found some of it
// does not.
func TestKeptAsked(t *testing.T) {
	first, then := time.Now(), time.Now().Add(time.Hour)
	k := promptcache.Kept{}.Asked(first, 0)
	if want := (promptcache.Kept{From: first, Read: first}); k != want {
		t.Errorf("%v, want %v", k, want)
	}
	if got, want := k.Asked(then, 1_024), (promptcache.Kept{From: first, Read: then}); got != want {
		t.Errorf("found: %v, want %v", got, want)
	}
	if got, want := k.Asked(then, 0), (promptcache.Kept{From: then, Read: then}); got != want {
		t.Errorf("not found: %v, want %v", got, want)
	}
	if got, want := (promptcache.Kept{}).Asked(then, 9), (promptcache.Kept{Read: then}); got != want {
		t.Errorf("found, for somebody else had asked: %v, want %v", got, want)
	}
}
