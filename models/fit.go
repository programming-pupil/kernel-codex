package models

import "slices"

// Lesson 34: a catalog the server sent may take from a model an effort,
// or a tier, the settings ask for. A session then brings its settings
// back within what the entry offers, for the turns to come. Codex's
// normalize (core/src/session/model_catalog_settings.rs).

// efforts are the efforts that have a place in a row, lowest first.
var efforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

// Fit is the effort and the tier to ask m for, given the ones the
// settings ask for:
//   - an effort m does not list becomes the highest m lists that is no
//     higher; ultra and persistent, which have no place in the row,
//     become m's default, if m lists it; an effort of the program's own
//     stays, and so does any effort if m lists none;
//   - priority or ultrafast, if m does not offer it, becomes "default",
//     the standard tier.
//
// The rest stays as it is.
func (m Info) Fit(effort, tier string) (string, string) {
	if effort != "" && len(m.SupportedReasoningLevels) > 0 && !m.takes(effort) {
		if rank := slices.Index(efforts, effort); rank >= 0 {
			for _, l := range slices.Backward(efforts[:rank]) {
				if m.takes(l) {
					effort = l
					break
				}
			}
		} else if (effort == "ultra" || effort == "persistent") && m.takes(m.DefaultReasoningLevel) {
			effort = m.DefaultReasoningLevel
		}
	}
	if t := NormalizeServiceTier(tier); (t == TierPriority || t == "ultrafast") && !m.SupportsServiceTier(t) {
		tier = TierDefault
	}
	return effort, tier
}
