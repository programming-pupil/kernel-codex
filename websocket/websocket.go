// Package websocket is a small WebSocket (RFC 6455): enough of it to keep
// one connection to the Responses API open and send it a request after a
// request. The client side opens a connection (Dial), sends text messages
// and reads them, answers the server's pings and closes; the server side
// (Accept) is there for the fake servers of tests. Lesson 32.
//
// Codex does not write its own: it uses the tungstenite crate, through
// codex-websocket-client, which adds the proxy and the certificates
// (websocket-client/src/dialer.rs). This one gets those from the
// http.Client it dials with: the handshake is an HTTP request.
//
// It leaves out what the Responses API does not need: extensions
// (permessage-deflate, which Codex turns on), subprotocols, binary
// messages sent, pings sent.
package websocket

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"unicode/utf8"
)

// Opcodes: what a frame carries (RFC 6455, section 5.2).
const (
	OpContinuation = 0x0 // the next part of a message begun before
	OpText         = 0x1 // a message in UTF-8
	OpBinary       = 0x2 // a message in bytes
	OpClose        = 0x8 // the connection closes; a code and a reason may follow
	OpPing         = 0x9 // are you there? answered with a pong
	OpPong         = 0xA // here
)

// Close codes (RFC 6455, section 7.4.1).
const (
	CloseNormal        = 1000 // done
	CloseGoingAway     = 1001 // the server is going down, or the connection's time is up
	CloseProtocol      = 1002 // the other side broke the protocol
	CloseInvalidData   = 1007 // a text message that is not UTF-8
	CloseMessageTooBig = 1009 // a message larger than the receiver takes
	CloseNoStatus      = 1005 // a close frame without a code; never sent
)

// MaxMessageSize is the largest message Conn reads: a larger one closes
// the connection with CloseMessageTooBig. It is tungstenite's default
// (64 MiB), and so Codex's.
const MaxMessageSize = 64 << 20

// FragmentSize is the most a text message puts in one frame: a longer one
// goes as several, the first a text frame, the others continuation frames.
// Codex sends a large request this way, 1 MiB to a frame (send_message in
// codex-api/src/endpoint/responses_websocket.rs), so that one huge frame
// does not hold the connection while it is written.
const FragmentSize = 1 << 20

// guid is the string RFC 6455 fixes for the handshake (section 1.3).
const guid = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// Conn is one WebSocket connection. One goroutine reads it (ReadMessage);
// any may write.
type Conn struct {
	rw     io.ReadWriteCloser
	br     *bufio.Reader
	client bool // a client masks what it sends; a server must not

	wmu     sync.Mutex
	sentEnd bool // a close frame has gone out: nothing more may

	// MaxMessageSize, if more than 0, is the largest message this Conn
	// reads, in place of the package's.
	MaxMessageSize int
}

// HandshakeError is a server that did not switch to WebSocket: it
// answered the handshake with another status. Its body and headers are
// kept: the server may say why, and when to try again.
type HandshakeError struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

func (e *HandshakeError) Error() string {
	return fmt.Sprintf("websocket handshake: HTTP %d %s", e.StatusCode, strings.TrimSpace(string(e.Body)))
}

// CloseError is the other side closing the connection, with a code and a
// reason (CloseNoStatus when its frame had none).
type CloseError struct {
	Code   int
	Reason string
}

func (e *CloseError) Error() string {
	if e.Reason == "" {
		return fmt.Sprintf("websocket closed: %d", e.Code)
	}
	return fmt.Sprintf("websocket closed: %d %s", e.Code, e.Reason)
}

// ProtocolError is a frame Conn will not take: the connection is closed
// with Code.
type ProtocolError struct {
	Code   int
	Reason string
}

func (e *ProtocolError) Error() string { return "websocket: " + e.Reason }

// Dial opens a connection to url, an http:// or https:// address: the
// handshake is an HTTP/1.1 GET that asks the server to switch protocols
// (section 4.1). It goes through client, so through the proxy it goes
// through and with the certificates it trusts. HTTP/2 has no such switch,
// but client needs no care for that: net/http sees the Upgrade header and
// opens an HTTP/1.1 connection for it. header is sent with the handshake:
// the key, say. The handshake's reply comes back with the Conn, for the
// headers the server put on it.
//
// ctx bounds the handshake only; client's Timeout is not used, for it
// would cut the connection off. A server that answers with another status
// than 101 Switching Protocols gives a *HandshakeError.
func Dial(ctx context.Context, client *http.Client, url string, header http.Header) (*Conn, *http.Response, error) {
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	key := base64.StdEncoding.EncodeToString(nonce[:])
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, nil, err
	}
	for k, vs := range header {
		req.Header[k] = vs
	}
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Sec-WebSocket-Key", key)
	req.Header.Set("Sec-WebSocket-Version", "13")

	hc := *client
	hc.Timeout = 0 // ctx bounds the handshake; the connection lasts
	// A handshake follows no redirect (section 4.1).
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := hc.Do(req)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		return nil, resp, &HandshakeError{StatusCode: resp.StatusCode, Header: resp.Header, Body: body}
	}
	// On a 101 the body is the connection itself (net/http hands it over).
	rw, ok := resp.Body.(io.ReadWriteCloser)
	switch {
	case !ok:
		resp.Body.Close()
		return nil, resp, errors.New("websocket handshake: the connection was not handed over")
	case !strings.EqualFold(resp.Header.Get("Upgrade"), "websocket"):
		rw.Close()
		return nil, resp, fmt.Errorf("websocket handshake: Upgrade is %q", resp.Header.Get("Upgrade"))
	case resp.Header.Get("Sec-WebSocket-Accept") != acceptKey(key):
		// The answer to this handshake's key: a server that did not read
		// it, a cache that replays an old reply, fails here.
		rw.Close()
		return nil, resp, errors.New("websocket handshake: wrong Sec-WebSocket-Accept")
	case resp.Header.Get("Sec-WebSocket-Extensions") != "":
		// None was asked for, so none may be in use: a frame compressed
		// by one would read as garbage.
		rw.Close()
		return nil, resp, fmt.Errorf("websocket handshake: extension %q not asked for", resp.Header.Get("Sec-WebSocket-Extensions"))
	}
	return &Conn{rw: rw, br: bufio.NewReaderSize(rw, 64<<10), client: true}, resp, nil
}

// acceptKey is the server's answer to key: SHA-1 of key and guid, in
// base64 (section 4.2.2).
func acceptKey(key string) string {
	sum := sha1.Sum([]byte(key + guid))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// ReadMessage returns the next message, text or binary, and its opcode.
// On the way it answers pings with pongs and puts the parts of a
// fragmented message together. The other side closing comes back as a
// *CloseError, after the close is answered; a frame that breaks the
// protocol as a *ProtocolError, after the connection is closed.
func (c *Conn) ReadMessage() (int, []byte, error) {
	limit := c.MaxMessageSize
	if limit <= 0 {
		limit = MaxMessageSize
	}
	var msg []byte
	op := -1 // the message's opcode, once its first frame is in
	for {
		fin, fop, payload, err := c.readFrame(limit)
		if err != nil {
			return 0, nil, err
		}
		switch fop {
		case OpPing:
			if err := c.write(OpPong, payload); err != nil {
				return 0, nil, err
			}
			continue
		case OpPong:
			continue
		case OpClose:
			ce := &CloseError{Code: CloseNoStatus}
			if len(payload) >= 2 {
				ce.Code, ce.Reason = int(binary.BigEndian.Uint16(payload)), string(payload[2:])
			}
			_ = c.write(OpClose, payload[:min(len(payload), 2)]) // the same code back (section 5.5.1)
			c.rw.Close()
			return 0, nil, ce
		case OpText, OpBinary:
			if op != -1 {
				return 0, nil, c.fail(CloseProtocol, "a new message before the last one ended")
			}
			op = fop
		case OpContinuation:
			if op == -1 {
				return 0, nil, c.fail(CloseProtocol, "a continuation frame with no message to continue")
			}
		default:
			return 0, nil, c.fail(CloseProtocol, fmt.Sprintf("unknown opcode %d", fop))
		}
		if len(msg)+len(payload) > limit {
			return 0, nil, c.fail(CloseMessageTooBig, "message too big")
		}
		msg = append(msg, payload...)
		if !fin {
			continue
		}
		if op == OpText && !utf8.Valid(msg) {
			return 0, nil, c.fail(CloseInvalidData, "text message is not UTF-8")
		}
		return op, msg, nil
	}
}

// WriteText sends one text message. A long one goes in frames of
// FragmentSize, one after the other: a pong may come between two, but no
// other message.
func (c *Conn) WriteText(text []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.sentEnd {
		return errors.New("websocket: connection closed")
	}
	op := OpText
	for {
		n := min(len(text), FragmentSize)
		fin := n == len(text)
		if err := c.writeFrame(fin, op, text[:n]); err != nil {
			return err
		}
		if fin {
			return nil
		}
		text, op = text[n:], OpContinuation
	}
}

// Close sends a close frame with code and reason, and closes the
// connection without waiting for the other side's: a peer that does not
// answer must not hold up the caller. Codex drops a socket the same way
// after an error ("Waiting for a graceful close handshake here can stall
// indefinitely").
func (c *Conn) Close(code int, reason string) error {
	payload := binary.BigEndian.AppendUint16(nil, uint16(code))
	_ = c.write(OpClose, append(payload, reason...))
	return c.rw.Close()
}

// fail closes the connection after a frame that breaks the protocol, with
// code, and says why.
func (c *Conn) fail(code int, reason string) error {
	_ = c.Close(code, reason)
	return &ProtocolError{Code: code, Reason: reason}
}

// readFrame reads one frame (section 5.2):
//
//	byte 0: FIN (the last frame of a message), 3 bits reserved, the opcode
//	byte 1: MASK, and the payload length in 7 bits: 0–125 is the length,
//	        126 says it follows in 2 bytes, 127 in 8
//	then the masking key, 4 bytes, if MASK is set; then the payload.
func (c *Conn) readFrame(limit int) (fin bool, op int, payload []byte, err error) {
	var h [2]byte
	if _, err := io.ReadFull(c.br, h[:]); err != nil {
		return false, 0, nil, err
	}
	fin, op = h[0]&0x80 != 0, int(h[0]&0x0F)
	if h[0]&0x70 != 0 {
		return false, 0, nil, c.fail(CloseProtocol, "reserved bits set: no extension was agreed on")
	}
	masked, n := h[1]&0x80 != 0, uint64(h[1]&0x7F)
	switch n {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			return false, 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			return false, 0, nil, err
		}
		n = binary.BigEndian.Uint64(ext[:])
	}
	if op >= OpClose && (n > 125 || !fin) {
		return false, 0, nil, c.fail(CloseProtocol, "a control frame must be whole and short")
	}
	if n > uint64(limit) {
		return false, 0, nil, c.fail(CloseMessageTooBig, "frame too big")
	}
	// Clients mask every frame, servers none (section 5.1): a server
	// frame that is masked, or a client frame that is not, closes the
	// connection.
	if masked == c.client {
		return false, 0, nil, c.fail(CloseProtocol, "wrong masking")
	}
	var key [4]byte
	if masked {
		if _, err := io.ReadFull(c.br, key[:]); err != nil {
			return false, 0, nil, err
		}
	}
	payload = make([]byte, n)
	if _, err := io.ReadFull(c.br, payload); err != nil {
		return false, 0, nil, err
	}
	if masked {
		mask(payload, key)
	}
	return fin, op, payload, nil
}

// write sends one whole frame, under the write lock. After a close frame
// nothing more goes out.
func (c *Conn) write(op int, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.sentEnd {
		return errors.New("websocket: connection closed")
	}
	c.sentEnd = op == OpClose
	return c.writeFrame(true, op, payload)
}

// writeFrame sends one frame; the caller holds the write lock. A client
// masks the payload with a key of 4 random bytes, new for each frame, so
// that what it sends cannot pass for anything else to a proxy on the way
// (section 10.3).
func (c *Conn) writeFrame(fin bool, op int, payload []byte) error {
	b0 := byte(op)
	if fin {
		b0 |= 0x80
	}
	frame := []byte{b0}
	var maskBit byte
	if c.client {
		maskBit = 0x80
	}
	switch n := len(payload); {
	case n <= 125:
		frame = append(frame, maskBit|byte(n))
	case n <= 0xFFFF:
		frame = append(frame, maskBit|126)
		frame = binary.BigEndian.AppendUint16(frame, uint16(n))
	default:
		frame = append(frame, maskBit|127)
		frame = binary.BigEndian.AppendUint64(frame, uint64(n))
	}
	if c.client {
		var key [4]byte
		_, _ = rand.Read(key[:])
		frame = append(frame, key[:]...)
		start := len(frame)
		frame = append(frame, payload...)
		mask(frame[start:], key)
	} else {
		frame = append(frame, payload...)
	}
	_, err := c.rw.Write(frame)
	return err
}

// mask XORs b with key, byte i with key[i%4]: the same call masks and
// unmasks.
func mask(b []byte, key [4]byte) {
	for i := range b {
		b[i] ^= key[i%4]
	}
}
