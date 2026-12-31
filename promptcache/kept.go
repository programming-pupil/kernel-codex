package promptcache

import "time"

// Lesson 105: how long the server still has a conversation in its cache.

// Kept is what is known of what the server keeps of a conversation. The zero value: nothing.
type Kept struct {
	// From is when it read the start of it as new: it kept that from then on. Zero: nobody
	// knows, for it had it already when this program came to ask.
	From time.Time
	// Read is when it read it last, in a request, or in one sent ahead of it.
	Read time.Time
}

// Asked is k after a request that was sent at at, and of which the server read cached tokens
// from its cache. From is another only if that was none of it: as long as it has the start, it
// has it from before.
func (k Kept) Asked(at time.Time, cached int) Kept {
	if k.Read = at; cached <= 0 {
		k.From = at
	}
	return k
}

// Left is for how long the server is sure to keep it yet, asked to keep it for ttl; 0: it may
// have dropped it. It does not say when it does, and often has it for longer. ago is how long
// ago a time was.
//
// To read it begins the half hour anew, and never the twelve hours: "A 30-minute read refreshes
// coverage to at least 30 minutes after that read. If it uses an entry with valid 12-hour
// coverage, it preserves the later of the existing expiry and 30 minutes after the read. It does
// not restart a 12-hour clock" (OpenAI's prompt caching guide, 2026-12-31). What comes later in
// a conversation is kept for longer than its start, and that is no use: a request is read from
// the cache from its start on, or not at all. So a conversation that is thirteen hours old is
// gone half an hour after its last request, whatever ttl says.
func (k Kept) Left(ttl string, ago func(time.Time) time.Duration) time.Duration {
	if k.Read.IsZero() {
		return 0
	}
	left := 30*time.Minute - ago(k.Read)
	if ttl == TTL12h && !k.From.IsZero() {
		left = max(left, 12*time.Hour-ago(k.From))
	}
	return max(left, 0)
}
