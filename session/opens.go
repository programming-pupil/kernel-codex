package session

import (
	"cmp"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
)

// Lesson 103: who can open what the server made of a conversation. The item does not say
// whose it is. The session notes who made it, and so does its file (rollout.SealedBy).

// opens says whether a model can open it.
type opens int

const (
	// mayOpen: nobody knows. It is sent, and the server says so if it cannot.
	mayOpen opens = iota
	doesOpen
	// cannotOpen: it is not even sent.
	cannotOpen
)

// opens says whether m, asked by way of c's API and at c's provider, can open what by made.
//
// For sure it is only one way: with the comp_hash of both, and those of the same server. Of
// another server's there are two answers. One that makes conversations short itself gets it,
// and says no if it cannot: OpenAI does, with a code (model.AsUnreadable). One that does not
// make any does not know the item. It may well leave it out, and answer without a word
// about it as if the conversation had only begun (openai/codex#53713 has a server that does
// so with other items). So that one is not asked.
//
// A model without a comp_hash is not known by it either way. gpt-6-luna opened what
// gpt-5.4-nano had made, and gpt-5.4-nano not what gpt-6-luna had (2026-12-31, once each).
//
// Codex has no such question. It has the comp_hash with the item, and does not look at it for
// a turn: what it goes by is the one of the turn before (core/src/session/turn.rs).
func (c *Config) opens(m models.Info, by rollout.SealedBy) opens {
	here := cmp.Or(by.Provider, c.provider()) == c.provider()
	switch {
	case !model.CapabilitiesOf(c.Engine.Model).Encrypted:
		return cannotOpen // its API has no place for it
	case by.CompHash != "" && m.CompHash != "" && by.CompHash != m.CompHash:
		return cannotOpen
	case !here && c.NoCompaction:
		return cannotOpen
	case here && (by.CompHash != "" && by.CompHash == m.CompHash || by.Model != "" && by.Model == m.Slug):
		return doesOpen
	}
	return mayOpen
}

// provider is the id of the provider the requests go to.
func (c *Config) provider() string { return cmp.Or(c.Provider, spend.OpenAI) }

// elsewhere is that id, "" for OpenAI: as answerer has it.
func (c *Config) elsewhere() string { return elsewhere(c.Provider) }

func elsewhere(provider string) string {
	if provider == spend.OpenAI {
		return ""
	}
	return provider
}

// sealedIn says whether a part of items is one that only the server can read: what it made
// itself of a conversation that got long (Lesson 102).
func sealedIn(items []codexapi.Item) bool { return slices.ContainsFunc(items, codexapi.Item.IsSealed) }

// madeBy is who made what the server made of the conversation, as far as the session knows.
// If it was told nothing, the model that answered last: it has read it.
func (t turnLast) madeBy() (by rollout.SealedBy) {
	t.p.do(func() { by = t.s.madeBy() })
	return by
}

func (s *Session) madeBy() rollout.SealedBy {
	if s.sealedBy != nil {
		return *s.sealedBy
	}
	return rollout.SealedBy{Model: s.last.by.model, CompHash: s.last.by.compHash}
}

// unopened says whether there is a part in the conversation that m cannot open, for all that
// is known, or as its server has said, and who made it.
func (tc *turnContext) unopened(m models.Info) (by rollout.SealedBy, yes bool) {
	if !sealedIn(tc.history.ForPrompt()) {
		return rollout.SealedBy{}, false
	}
	by = tc.last.madeBy()
	return by, tc.cfg.opens(m, by) == cannotOpen || tc.unread.sealedFor(m.Slug) != nil
}
