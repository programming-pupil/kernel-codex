package websocket

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// pipe is two ends of a connection in memory. A write waits for the
// other end to read it, so a test whose two sides both write would hang:
// after 10 seconds every read and write fails instead.
func pipe(t *testing.T) (a, b net.Conn) {
	t.Helper()
	a, b = net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	end := time.Now().Add(10 * time.Second)
	if err := a.SetDeadline(end); err != nil {
		t.Fatal(err)
	}
	if err := b.SetDeadline(end); err != nil {
		t.Fatal(err)
	}
	return a, b
}

// pair is a client and a server joined by a pipe, the handshake skipped.
func pair(t *testing.T) (client, server *Conn) {
	t.Helper()
	a, b := pipe(t)
	return &Conn{rw: a, br: bufio.NewReader(a), client: true}, &Conn{rw: b, br: bufio.NewReader(b)}
}

// async runs f in a goroutine; the error it returns is read from the
// channel.
func async(f func() error) <-chan error {
	ch := make(chan error, 1)
	go func() { ch <- f() }()
	return ch
}

// The example of RFC 6455, section 1.3: the key the client sent, and the
// answer the server must give.
func TestAcceptKey(t *testing.T) {
	if got, want := acceptKey("dGhlIHNhbXBsZSBub25jZQ=="), "s3pPLMBiTxaQ9kYGzzhZRbK+xOo="; got != want {
		t.Fatalf("acceptKey = %s, want %s", got, want)
	}
}

// A frame's length takes 7 bits, 7+16 or 7+64: each size crosses the line
// at its edge, both ways.
func TestFrameLengths(t *testing.T) {
	for _, n := range []int{0, 1, 125, 126, 127, 0xFFFF, 0x10000, 300_000} {
		client, server := pair(t)
		msg := bytes.Repeat([]byte("x"), n)
		sent := async(func() error { return client.WriteText(msg) })
		op, got, err := server.ReadMessage()
		if err != nil || op != OpText || !bytes.Equal(got, msg) {
			t.Fatalf("n=%d: server read op=%d len=%d err=%v", n, op, len(got), err)
		}
		if err := <-sent; err != nil {
			t.Fatal(err)
		}
		sent = async(func() error { return server.WriteText(msg) })
		if _, got, err := client.ReadMessage(); err != nil || !bytes.Equal(got, msg) {
			t.Fatalf("n=%d: client read len=%d err=%v", n, len(got), err)
		}
		if err := <-sent; err != nil {
			t.Fatal(err)
		}
	}
}

// What a client sends is masked: the bytes on the wire are not the
// text, and the header says so. The server unmasks it.
func TestClientMasks(t *testing.T) {
	a, b := pipe(t)
	client := &Conn{rw: a, br: bufio.NewReader(a), client: true}
	sent := async(func() error { return client.WriteText([]byte("hello")) })
	raw := make([]byte, 2+4+5)
	if _, err := io.ReadFull(b, raw); err != nil {
		t.Fatal(err)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if raw[0] != 0x81 || raw[1] != 0x80|5 {
		t.Fatalf("header = % x, want 81 85 (FIN, text; MASK, 5 bytes)", raw[:2])
	}
	if bytes.Contains(raw, []byte("hello")) {
		t.Fatalf("the text went out unmasked: % x", raw)
	}
	var key [4]byte
	copy(key[:], raw[2:6])
	mask(raw[6:], key)
	if string(raw[6:]) != "hello" {
		t.Fatalf("unmasked = %q", raw[6:])
	}
}

// A server must not mask: a client that gets a masked frame closes the
// connection with 1002.
func TestClientRefusesMaskedFrame(t *testing.T) {
	client, server := pair(t)
	server.client = true // so it masks, as a server must not
	async(func() error { return server.WriteText([]byte("hi")) })
	async(func() error { _, _, err := server.ReadMessage(); return err }) // takes the client's close
	_, _, err := client.ReadMessage()
	var pe *ProtocolError
	if !errors.As(err, &pe) || pe.Code != CloseProtocol {
		t.Fatalf("err = %v, want a ProtocolError 1002", err)
	}
}

// A message in pieces, a ping between them: the client answers the ping
// at once and hands over the message whole.
func TestFragmentsAndPing(t *testing.T) {
	client, server := pair(t)
	read := make(chan []byte, 1)
	go func() {
		_, msg, _ := client.ReadMessage()
		read <- msg
	}()
	if err := server.WriteFrame(false, OpText, []byte("hel")); err != nil {
		t.Fatal(err)
	}
	if err := server.Ping([]byte("are you there")); err != nil {
		t.Fatal(err)
	}
	// The pong comes before the rest of the message is sent.
	if op, payload, err := server.readFrameForTest(); err != nil || op != OpPong || string(payload) != "are you there" {
		t.Fatalf("server read op=%d %q err=%v, want the pong", op, payload, err)
	}
	if err := server.WriteFrame(true, OpContinuation, []byte("lo")); err != nil {
		t.Fatal(err)
	}
	if got := <-read; string(got) != "hello" {
		t.Fatalf("client read %q, want hello", got)
	}
}

// readFrameForTest reads one frame as it comes, control frames included.
func (c *Conn) readFrameForTest() (int, []byte, error) {
	_, op, payload, err := c.readFrame(MaxMessageSize)
	return op, payload, err
}

// A text longer than FragmentSize goes in frames of FragmentSize: the
// first a text frame, the rest continuations, FIN on the last.
func TestWriteTextFragments(t *testing.T) {
	client, server := pair(t)
	text := bytes.Repeat([]byte("a"), FragmentSize+10)
	sent := async(func() error { return client.WriteText(text) })
	type frame struct {
		fin bool
		op  int
		n   int
	}
	var got []frame
	for len(got) == 0 || !got[len(got)-1].fin {
		fin, op, payload, err := server.readFrame(MaxMessageSize)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, frame{fin, op, len(payload)})
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	want := []frame{{false, OpText, FragmentSize}, {true, OpContinuation, 10}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("frames = %+v, want %+v", got, want)
	}
}

// The server closes with a code and a reason: the client gets them, and
// sends the code back.
func TestCloseFromServer(t *testing.T) {
	client, server := pair(t)
	go server.Close(CloseMessageTooBig, "message too big")
	_, _, err := client.ReadMessage()
	var ce *CloseError
	if !errors.As(err, &ce) || ce.Code != CloseMessageTooBig || ce.Reason != "message too big" {
		t.Fatalf("err = %v, want a CloseError 1009", err)
	}
}

// A message larger than the client takes closes the connection with 1009;
// a text that is not UTF-8, with 1007.
func TestReadLimits(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload []byte
		code    int
	}{
		{"too big", bytes.Repeat([]byte("x"), 11), CloseMessageTooBig},
		{"not UTF-8", []byte{0xff, 0xfe}, CloseInvalidData},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, server := pair(t)
			client.MaxMessageSize = 10
			async(func() error { return server.WriteText(tc.payload) })
			closed := async(func() error { _, _, err := server.ReadMessage(); return err })
			_, _, err := client.ReadMessage()
			var pe *ProtocolError
			if !errors.As(err, &pe) || pe.Code != tc.code {
				t.Fatalf("err = %v, want a ProtocolError %d", err, tc.code)
			}
			var ce *CloseError
			if err := <-closed; !errors.As(err, &ce) || ce.Code != tc.code {
				t.Fatalf("the server read %v, want the close %d", err, tc.code)
			}
		})
	}
}

// Dial and Accept over a real HTTP server: the handshake, the headers the
// server adds, a message each way.
func TestDialAccept(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := Accept(w, r, http.Header{"X-Max": {"1024"}})
		if err != nil {
			return
		}
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.WriteText(append([]byte("echo: "), msg...))
		_, _, _ = conn.ReadMessage() // until the client closes
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := Dial(ctx, srv.Client(), srv.URL+"/v1/responses", http.Header{"Authorization": {"Bearer k"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(CloseNormal, "")
	if resp.StatusCode != http.StatusSwitchingProtocols || resp.Header.Get("X-Max") != "1024" {
		t.Fatalf("handshake reply %d, X-Max %q", resp.StatusCode, resp.Header.Get("X-Max"))
	}
	if err := conn.WriteText([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	if _, msg, err := conn.ReadMessage(); err != nil || string(msg) != "echo: hi" {
		t.Fatalf("read %q, %v", msg, err)
	}
}

// The http.Client of a Responses client speaks HTTP/2 over TLS and may
// have a Timeout: the handshake still goes over HTTP/1.1, and the
// connection outlives both the Timeout and the ctx of the handshake.
func TestDialOverHTTP2Client(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := Accept(w, r, nil)
		if err != nil {
			return
		}
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.WriteText(msg)
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	client := srv.Client()
	client.Timeout = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	conn, resp, err := Dial(ctx, client, srv.URL, nil)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(CloseNormal, "")
	if resp.ProtoMajor != 1 {
		t.Fatalf("handshake over %s", resp.Proto)
	}
	time.Sleep(100 * time.Millisecond) // past the Timeout
	if err := conn.WriteText([]byte("still here")); err != nil {
		t.Fatal(err)
	}
	if _, msg, err := conn.ReadMessage(); err != nil || string(msg) != "still here" {
		t.Fatalf("read %q, %v", msg, err)
	}
}

// A server that does not switch: the status, its headers and its body
// come back in a HandshakeError.
func TestDialRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3")
		http.Error(w, "upgrade required", http.StatusUpgradeRequired)
	}))
	defer srv.Close()
	_, _, err := Dial(context.Background(), srv.Client(), srv.URL, nil)
	var he *HandshakeError
	if !errors.As(err, &he) || he.StatusCode != http.StatusUpgradeRequired ||
		he.Header.Get("Retry-After") != "3" || !strings.Contains(string(he.Body), "upgrade required") {
		t.Fatalf("err = %v, want a HandshakeError 426 with its header and body", err)
	}
}

// A server whose answer is not the one to this handshake's key is not
// taken for a WebSocket server.
func TestDialWrongAccept(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Sec-WebSocket-Key", "c29tZSBvdGhlciBrZXkhIQ==") // answer another key
		_, _ = Accept(w, r, nil)
	}))
	defer srv.Close()
	_, _, err := Dial(context.Background(), srv.Client(), srv.URL, nil)
	if err == nil || !strings.Contains(err.Error(), "Sec-WebSocket-Accept") {
		t.Fatalf("err = %v, want a wrong Sec-WebSocket-Accept", err)
	}
}

// The close frame's payload: the code in two bytes, then the reason.
func TestClosePayload(t *testing.T) {
	client, server := pair(t)
	go client.Close(CloseNormal, "bye")
	fin, op, payload, err := server.readFrame(MaxMessageSize)
	if err != nil || !fin || op != OpClose || binary.BigEndian.Uint16(payload) != CloseNormal || string(payload[2:]) != "bye" {
		t.Fatalf("fin=%v op=%d payload=% x err=%v", fin, op, payload, err)
	}
}
