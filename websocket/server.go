package websocket

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Accept takes a handshake on the server side: it answers r with 101
// Switching Protocols, header added, and returns the connection. A
// request that is not a WebSocket handshake gets a 400. It is here for the
// fake servers of tests; kcodex itself serves no WebSocket.
func Accept(w http.ResponseWriter, r *http.Request, header http.Header) (*Conn, error) {
	key := r.Header.Get("Sec-WebSocket-Key")
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || key == "" ||
		r.Header.Get("Sec-WebSocket-Version") != "13" {
		http.Error(w, "not a websocket handshake", http.StatusBadRequest)
		return nil, errors.New("websocket: not a handshake")
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, errors.New("websocket: the connection cannot be taken over")
	}
	nc, brw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(brw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n", acceptKey(key))
	for k, vs := range header {
		for _, v := range vs {
			fmt.Fprintf(brw, "%s: %s\r\n", k, v)
		}
	}
	fmt.Fprint(brw, "\r\n")
	if err := brw.Flush(); err != nil {
		nc.Close()
		return nil, err
	}
	return &Conn{rw: nc, br: brw.Reader}, nil
}

// WriteFrame sends one frame as it is given: fin, opcode, payload. A
// fake server uses it to send what Conn's own writes never would: a
// message in pieces, a ping between them, a frame that breaks the rules.
func (c *Conn) WriteFrame(fin bool, op int, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return c.writeFrame(fin, op, payload)
}

// Ping sends a ping; the other side's ReadMessage answers it.
func (c *Conn) Ping(payload []byte) error { return c.write(OpPing, payload) }
