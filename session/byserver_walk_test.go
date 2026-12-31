package session

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 102: the walks of Lesson 98, with the server making the conversation short.

// seals is what the server makes of a conversation with m: only m's family opens it.
func (s *moody) seals(n int, m models.Info) codexapi.Item {
	return codexapi.Item{Type: "compaction", ID: fmt.Sprintf("cmp_%d", n), EncryptedContent: sealedFor + m.CompHash + "\n" + strings.Repeat("A", 1_000+s.r.IntN(20_000))}
}

// balks is a reply to a compaction_trigger that will not do, now and then.
func (s *moody) balks(n int, model string) (bool, modeltest.Reply) {
	fail := func(status int, code string) modeltest.Reply {
		s.billed[model]-- // it counted it for answered
		return modeltest.Fail(&codexapi.APIError{StatusCode: status, Code: code, Message: "no"})
	}
	twice := codexapi.Item{Type: "compaction", ID: fmt.Sprintf("cmp_%d", n), EncryptedContent: "gAAA"}
	switch s.r.IntN(12) {
	case 0:
		return true, withUsage(modeltest.Items(), 100)
	case 1:
		return true, withUsage(modeltest.Items(twice, twice), 100)
	case 2:
		return true, withUsage(modeltest.Answer("好。"), 100)
	case 3:
		return true, fail(400, "invalid_value")
	case 4, 5:
		return true, fail(503, "")
	case 6:
		return true, fail(429, "rate_limit_exceeded") // nobody else is asked: it says no to all
	}
	return false, modeltest.Reply{}
}

// oneShort checks that what a long conversation came down to is there once, whoever made it,
// and what asked for it not at all.
func oneShort(t *testing.T, items []codexapi.Item) {
	t.Helper()
	n := 0
	for i, it := range items {
		if kind, _ := fragment.KindOf(it); it.IsSealed() || kind == fragment.ConversationSummary {
			if n++; i != compact.Last(items) {
				t.Errorf("item %d of %d is a summary, or what the server made, and not the last one", i, len(items))
			}
		}
		if it.Type == "compaction_trigger" {
			t.Errorf("item %d of %d asks the server to make the conversation short", i, len(items))
		}
	}
	if n > 1 {
		t.Errorf("the conversation was made short %d times over: %q", n, describeItems(slices.Clone(items)))
	}
}

// TestByServerWalk: all that TestHandoverWalk says goes for these walks too, on a server
// that makes the conversation short, or half of the time does something else; and what it
// made is there once, last of what was before, and is sent only to a model that can open it.
func TestByServerWalk(t *testing.T) {
	var w walked
	w.walks(t, compact.ByServer)
	if w.made.Load() < 15 || w.instead.Load() < 50 || w.handedOver.Load() < 25 || w.sealedUp.Load() < 8 || w.refused.Load() < 5 {
		t.Errorf("made by the server %d times, not %d, handed over %d, for what is sealed %d, refused %d: the walks go nowhere near", w.made.Load(), w.instead.Load(), w.handedOver.Load(), w.sealedUp.Load(), w.refused.Load())
	}
}
