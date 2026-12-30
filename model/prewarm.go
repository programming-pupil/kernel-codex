package model

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 33: the first request of a session waits for more than the
// model. Over a WebSocket it waits for the handshake, and the server reads
// the instructions and the tools before it reads what the user said. Both
// can be done before the user says anything: open the connection, and
// send the request as it will be but for the user's words, asking for no
// reply (codexapi.ResponsesRequest.Warmup). The server answers with an id;
// the user's request carries on from it, with only what is new. Codex
// does this as each session starts (prewarm_websocket, called by
// session/startup_prewarm.rs).

// Prewarmer is a Model that can get ready for a request before it comes.
type Prewarmer interface {
	// Prewarm gets ready for a request that starts as p does: p is the
	// next request but for what the user will add. It returns once ready,
	// or once it gave up. An error says only that it did not get ready:
	// the next request does what it would have done without.
	//
	// Warmed is what it sent for that, and what the server said it cost, an
	// error or none; nil if it sent nothing, or nothing that was taken up.
	Prewarm(ctx context.Context, p Prompt) (*Warmed, error)
}

// Warmed is a request that asked for no reply. It is billed for what the
// server read of it, as any other is. Lesson 89.
type Warmed struct {
	Model string          // the one the server named, if it did
	Tier  string          // the one it was served in, if it said so
	Usage *codexapi.Usage // nil: it did not say, or was not heard out
}

// Prewarm opens the connection, if none is kept, and sends p as a warmup:
// the request the next one will carry on from. Then it keeps the
// connection, as after any whole reply.
//
// A connection kept, open, whose last reply was whole, is ready as it is,
// if p goes on from that reply: nothing is sent. A turn that went well
// leaves the connection warm. If p does not, because the tools are others
// now (Lesson 67), or the model is, it is sent as a warmup over the same
// connection. Codex looks at the connection alone (is_websocket_prewarmed):
// got ready with the old tools, it stays so, and the next request finds
// nothing to go on from.
//
// A server with no WebSocket, a warmup longer than it takes in a message:
// the WebSocket is given up (FallBack), and Prewarm does what HTTP's does.
func (m *WebSocket) Prewarm(ctx context.Context, p Prompt) (*Warmed, error) {
	if m.fellBack.Load() {
		return prewarmOther(ctx, m.HTTP, p)
	}
	req, err := request(p)
	if err != nil {
		return nil, err
	}
	c := m.take()
	if c != nil {
		if _, ok := c.carryOn(req); ok {
			m.keep(c)
			return nil, nil
		}
	}
	if c == nil {
		var header http.Header
		if p.Meta != nil {
			header = p.Meta.Header()
		}
		sock, err := m.Client.Connect(ctx, header)
		if err != nil {
			if noWebsocket(err) && m.HTTP != nil {
				m.FallBack()
				return prewarmOther(ctx, m.HTTP, p)
			}
			return nil, err
		}
		c = &wsConn{sock: sock}
	}
	req.Warmup = true
	s, err := c.sock.Stream(ctx, req)
	var tooLarge *codexapi.MessageTooLargeError
	if errors.As(err, &tooLarge) && m.HTTP != nil {
		m.FallBack()
		_ = c.sock.Close()
		return prewarmOther(ctx, m.HTTP, p)
	}
	if err != nil {
		if c.sock.Usable() {
			m.keep(c)
		} else {
			_ = c.sock.Close()
		}
		if NotTaken(err) {
			return nil, err
		}
		return &Warmed{}, err
	}
	sent := &Warmed{}
	c.last, c.reply, c.added = req, "", nil
	w := &wsStream{s: s, c: c, m: m} // keeps c once Completed comes
	defer w.Close()
	for {
		ev, err := w.Recv()
		if errors.Is(err, io.EOF) {
			return sent, ErrStreamClosed
		}
		if err != nil {
			var se *codexapi.StreamError
			if errors.As(err, &se) {
				sent.Usage, sent.Tier = se.Usage, se.ServiceTier
			}
			if NotTaken(err) || se != nil && se.Event == "error" && se.Usage == nil {
				return nil, err // refused in place of an answer
			}
			return sent, err
		}
		switch ev := ev.(type) {
		case codexapi.ServerModel:
			sent.Model = ev.Model
		case codexapi.Completed:
			sent.Usage, sent.Tier = ev.Usage, ev.ServiceTier
			return sent, nil
		}
	}
}

// Prewarmed reports whether the next request finds a connection ready:
// one kept, open, whose last reply was whole. Codex's
// is_websocket_prewarmed.
func (m *WebSocket) Prewarmed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.kept != nil && m.kept.reply != "" && m.kept.sock.Usable()
}

// Prewarm gets the token, if the client gets it from Auth: a command that
// may take a while (Lesson 27) runs now, not while the user waits. Over
// HTTP there is no connection to keep; Codex too only gets the token
// ready for a provider with no WebSocket (prewarm_auth).
func (m Streaming) Prewarm(ctx context.Context, _ Prompt) (*Warmed, error) {
	return nil, prewarmAuth(ctx, m.Client)
}

// Prewarm gets the token, as Streaming's does.
func (m Chat) Prewarm(ctx context.Context, _ Prompt) (*Warmed, error) {
	return nil, prewarmAuth(ctx, m.Client)
}

func prewarmAuth(ctx context.Context, c *codexapi.Client) error {
	if c == nil || c.Auth == nil {
		return nil
	}
	_, err := c.Auth.Token(ctx)
	return err
}

// prewarmOther is m's Prewarm, if it has one.
func prewarmOther(ctx context.Context, m Model, p Prompt) (*Warmed, error) {
	if w, ok := m.(Prewarmer); ok {
		return w.Prewarm(ctx, p)
	}
	return nil, nil
}
