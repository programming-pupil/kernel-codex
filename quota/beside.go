package quota

import "time"

// Lesson 104: a request that is not one of the turn's, and could be done without. What it uses
// is gone for those that could not.

// RoomBeside says whether there is room for a request of so many tokens to model beside those
// of a turn, each about as large, as far as anybody knows. There is not if a window is as good
// as used up, or if the model's tokens for this minute do not do for two. A limit of another
// model counts, too: the server does not say whose it is.
func (k *Keeper) RoomBeside(model string, tokens int64, now time.Time) bool {
	for _, g := range k.Groups() {
		for _, w := range []*Window{g.Primary, g.Secondary} {
			if w != nil && w.State(now) != Over && w.Used >= float64(levels[len(levels)-1]) {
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
