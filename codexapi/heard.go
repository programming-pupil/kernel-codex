package codexapi

import (
	"net/http"
	"time"
)

// Heard is something a server said besides the answer: the headers of a reply,
// or an event that is none of the reply's. What of it means anything is for
// whoever listens to say: package quota finds the account's limits in it.
// Lesson 90.
type Heard struct {
	// Asked is when the request went out that it came with, Got when it was
	// here. The server said it at some moment between the two.
	Asked, Got time.Time
	// Model is the one the request asked for, "" if it asked for none.
	Model string
	// Header are the headers of a reply, whatever its status, a handshake's
	// among them; nil for an event. Whoever listens may not keep it: it has
	// the reply's cookies and the account's ids too.
	Header http.Header
	// Event is a codex.rate_limits event, as it came over a WebSocket.
	Event []byte
}

// hears tells c.Heard, if there is one.
func (c *Client) hears(h Heard) {
	if c.Heard != nil {
		c.Heard(h)
	}
}
