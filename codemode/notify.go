package codemode

import "time"

// Lesson 73: a script that has something to say now. What it shows waits
// until somebody looks, and nobody may for minutes: the model is at
// something else, or its turn is over.

const (
	// maxNotices is how many times a script may ask for the model's
	// attention. Each may cost a request, and a turn does not end while there
	// is something new for the model to read: without a bound, a script in a
	// loop would keep it going, and paid for, for ever. Codex has none.
	maxNotices = 20
	// maxNotice is how long one may be that goes out by itself, in bytes.
	maxNotice = 2000
	// moment is how long whoever waits for the script looks on after it said
	// something: that may have been its last line.
	moment = 20 * time.Millisecond
)

// notify is the script's notify(value). If somebody waits for the script, it
// is shown, and they are to look now, as after yield_control(): their answer
// has it. If nobody does, it goes out by itself (Script.Notify).
//
// Which of the two is decided under the lock that Take takes: up to there it
// is in what Take returns, after that it goes out. So it is told once,
// whenever it comes.
//
// Nothing is lost for being too much: what is beyond maxNotices, or
// maxNotice, is shown, for whoever looks next.
func (r *run) notify(text string) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.notices++
	if r.notices > maxNotices {
		r.quiet++
		r.shown.text(text)
		r.mu.Unlock()
		return
	}
	if r.looked || r.tell == nil {
		r.shown.text(text)
		r.askLook(true)
		r.mu.Unlock()
		return
	}
	said := text
	if len(text) > maxNotice {
		said = text[:cut([]byte(text), maxNotice, -1)] + "… (cut: wait gives you all of it)"
		r.shown.text(text)
	}
	r.mu.Unlock()
	r.tell(said) // not with the lock held: whoever is told may be looking
}

// askLook has whoever waits for the script look now; said: because it said
// something. mu is held.
func (r *run) askLook(said bool) {
	select {
	case r.yield <- said:
	default:
	}
}

// handOver has whoever waits for the script look at what it has shown, now:
// the one waiting, or, if nobody is, the next who comes to. Taken, however
// that came about, it is over with. It is sent with the lock held, so that
// one never outlives what it was sent for (Take).
//
// In Codex it counts only if somebody waits as it is called.
func (r *run) handOver() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.askLook(false)
}

// waits is nothing here: what the script says is there as it says it.
func (r *run) waits() {}
