package quota

import "time"

// Lesson 104: a request that is not one of the turn's, and could be done without. What it uses
// is gone for those that could not.

// RoomBeside says whether there is room for a request of so many tokens to model beside those
// of a turn, each about as large, as far as anybody knows. There is not if a window is as good
// as used up, or if the model's tokens for this minute do not do for two. A limit of another
// model counts, too: the server does not say whose it is.
func (k *Keeper) RoomBeside(model string, tokens int64, now time.Time) bool {
	return k.room(model, tokens, now, levels[len(levels)-1])
}

// RoomUnasked is RoomBeside for a request that nobody waits for, and nobody may ever need: it is
// sent while the user is away. Then there is to be more left: a window is too full for it once it
// has come to the second level at which they are told (75%). Codex writes no memories from there
// on, either (memories.min_rate_limit_remaining_percent, 25). Lesson 105.
func (k *Keeper) RoomUnasked(model string, tokens int64, now time.Time) bool {
	return k.room(model, tokens, now, levels[1])
}

// room is RoomBeside, if a window is used up from full percent on.
func (k *Keeper) room(model string, tokens int64, now time.Time, full int) bool {
	for _, g := range k.Groups() {
		for _, w := range []*Window{g.Primary, g.Secondary} {
			if w != nil && w.State(now) != Over && w.Used >= float64(full) {
				return false
			}
		}
		if g.Model != "" && g.Model != model {
			continue
		}
		for _, r := range []*Rate{g.Tokens, g.ProjectTokens} {
			if r != nil && r.State(now) == Fresh && r.Left < 2*tokens {
				return false
			}
		}
	}
	return true
}
