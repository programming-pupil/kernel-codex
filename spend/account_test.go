package spend

import (
	"maps"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

func usage(input, cached, written, output, reasoning int) *codexapi.Usage {
	u := &codexapi.Usage{InputTokens: input, OutputTokens: output, TotalTokens: input + output}
	u.InputTokensDetails.CachedTokens, u.InputTokensDetails.CacheWriteTokens = cached, written
	u.OutputTokensDetails.ReasoningTokens = reasoning
	return u
}

// Three requests of one conversation: each is billed for all of it again, so
// the sum is far more than what the conversation holds.
func TestAccountAddsEveryRequest(t *testing.T) {
	var a Account
	for _, u := range []*codexapi.Usage{
		usage(3000, 0, 2900, 200, 100),
		usage(3300, 2900, 300, 100, 0),
		usage(3500, 3200, 200, 300, 250),
	} {
		a.Add(Entry{For: Turn, Model: "gpt-6-luna", Tier: "default", Counts: Of(u)})
	}
	want := Counts{Input: 9800, Cached: 6100, Written: 3400, Output: 600, Reasoning: 350}
	if got := a.Sum(); got != want {
		t.Errorf("sum: %+v, want %+v", got, want)
	}
	if got := a.Sum().Total(); got != 10_400 {
		t.Errorf("total: %d, want 10,400: input and output, and nothing twice", got)
	}
	if a.Requests() != 3 || a.Billed != 3 || a.UnsaidCount() != 0 {
		t.Errorf("%d requests, %d billed, %d unsaid", a.Requests(), a.Billed, a.UnsaidCount())
	}
}

// What the server did not say is counted as that, by why, and what is only
// guessed of it stays out of the sum.
func TestAccountUnsaid(t *testing.T) {
	var a Account
	a.Add(Entry{For: Turn, Model: "m", Counts: Of(usage(1000, 0, 0, 50, 0))})
	a.Add(Entry{For: Turn, Model: "m", Unsaid: "stopped", Guess: Counts{Input: 1100, Output: 30}})
	a.Add(Entry{For: Turn, Model: "m", Unsaid: "stopped", Guess: Counts{Input: 1200}})
	a.Add(Entry{For: Search})
	if got := a.Sum().Total(); got != 1050 {
		t.Errorf("sum: %d, want 1,050: only what the server said", got)
	}
	if want := map[string]int{"stopped": 2, "not said": 1}; !maps.Equal(a.Unsaid, want) {
		t.Errorf("unsaid: %v, want %v", a.Unsaid, want)
	}
	if a.Guess != (Counts{Input: 2300, Output: 30}) || a.Requests() != 4 || a.Billed != 1 {
		t.Errorf("guess %+v, %d requests, %d billed", a.Guess, a.Requests(), a.Billed)
	}
}

// Requests are kept apart by what they cost: the model, the tier that served
// them, and whether the request itself was a long one.
func TestAccountKinds(t *testing.T) {
	var a Account
	for _, e := range []Entry{
		{Model: "b", Tier: "default", Counts: &Counts{Input: LongInput, Output: 1}},
		{Model: "b", Tier: "default", Counts: &Counts{Input: LongInput + 1, Output: 1}},
		{Provider: OpenAI, Model: "b", Tier: "default", Counts: &Counts{Input: 5}},
		{Model: "a", Tier: "fast", Counts: &Counts{Input: 7}},
		{Model: "a", Tier: "default", Counts: &Counts{Input: 9}},
	} {
		a.Add(e)
	}
	want := []Kind{{OpenAI, "a", "default", false}, {OpenAI, "a", "fast", false}, {OpenAI, "b", "default", false}, {OpenAI, "b", "default", true}}
	got := a.Models()
	if len(got) != len(want) {
		t.Fatalf("kinds: %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("kind %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if c := a.Kinds[Kind{OpenAI, "b", "default", false}]; c.Input != LongInput+5 {
		t.Errorf("two short requests add up to %d of input: together more than a long one, and still short", c.Input)
	}
}

// A server that says nothing, or zeros, has said nothing; a count below zero
// takes nothing away.
func TestOf(t *testing.T) {
	if Of(nil) != nil || Of(&codexapi.Usage{}) != nil {
		t.Error("no usage, or one of zeros, is not a count of 0")
	}
	u := usage(10, 0, 8, 1, 0)
	u.InputTokensDetails.CacheWriteDetails.TTL12h = 3
	if got := Of(u); got == nil || *got != (Counts{Input: 10, Written: 8, Written12: 3, Output: 1}) {
		t.Errorf("kept for twelve hours: %+v", got)
	}
	if got := Of(usage(-5, -1, 0, 10, 0)); got == nil || *got != (Counts{Output: 10}) {
		t.Errorf("counts below zero: %+v", got)
	}
}

func TestClone(t *testing.T) {
	var a Account
	a.Add(Entry{Model: "m", Counts: &Counts{Input: 1}})
	a.Add(Entry{Model: "m", Unsaid: "stopped"})
	b := a.Clone()
	b.Add(Entry{Model: "m", Counts: &Counts{Input: 1}})
	b.Add(Entry{Model: "m", Unsaid: "stopped"})
	if a.Sum().Input != 1 || a.UnsaidCount() != 1 || a.Billed != 1 {
		t.Errorf("what was added to the copy is in the first: %+v", a)
	}
}
