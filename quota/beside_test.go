package quota

import (
	"testing"
	"time"
)

// TestRoomBeside: what is known of the limits, and whether a request of 100,000 tokens that is
// not one of the turn's is sent. Lesson 104.
func TestRoomBeside(t *testing.T) {
	window := func(used float64) *Window {
		return &Window{Used: used, Minutes: 300, Resets: noon.Add(time.Hour), Span: at(0, 1)}
	}
	rate := func(left int64) *Rate {
		return &Rate{Limit: 2_000_000, Left: left, Full: noon.Add(time.Minute), Span: at(0, 1)}
	}
	for _, tc := range []struct {
		name  string
		g     Group
		after time.Duration
		want  bool
	}{
		{"nothing said", Group{ID: "codex"}, time.Second, true},
		{"a window with room", Group{ID: "codex", Primary: window(94)}, time.Second, true},
		{"one as good as used up", Group{ID: "codex", Primary: window(95)}, time.Second, false},
		{"the weekly one", Group{ID: "codex", Primary: window(10), Secondary: window(99)}, time.Second, false},
		{"said a while ago: it is no less by now", Group{ID: "codex", Primary: window(95)}, 50 * time.Minute, false},
		{"over since", Group{ID: "codex", Primary: window(95)}, 2 * time.Hour, true},
		{"this minute's tokens do for both", Group{Model: "m", Tokens: rate(200_000)}, time.Second, true},
		{"for the turn's only", Group{Model: "m", Tokens: rate(199_999)}, time.Second, false},
		{"the project's", Group{Model: "m", Tokens: rate(1_000_000), ProjectTokens: rate(150_000)}, time.Second, false},
		{"another model's", Group{Model: "n", Tokens: rate(0)}, time.Second, true},
		{"last minute's", Group{Model: "m", Tokens: rate(0)}, 2 * time.Minute, true},
	} {
		k := NewKeeper()
		k.join(*board(tc.g), noon.Add(time.Second))
		if got := k.RoomBeside("m", 100_000, noon.Add(tc.after)); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}
