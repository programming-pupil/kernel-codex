// Package proxytest is a fake forward proxy on a local port, for tests
// and demos of what goes through a proxy: it notes each tunnel and each
// request, the secrets in their headers masked.
//
// It tunnels: a CONNECT gets a connection to the host it names, and the
// bytes go through untouched; the proxy sees the host, never what is
// said. A plain-HTTP request it sends on whole, and sees all of it.
// Lesson 29.
package proxytest

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
)

// Options say how the proxy works.
type Options struct {
	// Origin, if not "", is where every tunnel and every request goes,
	// whatever host it names: "127.0.0.1:port" of a fake server standing
	// in for api.openai.com, say. "": the host named.
	Origin string
	// User and Password, if User is not "", are what the proxy wants in
	// Proxy-Authorization (Basic); without them it answers 407.
	User, Password string
}

// Seen is what the proxy saw: a CONNECT, or a request.
type Seen struct {
	Conn   int    // which client connection it came on: 1, 2, ...
	Method string // "CONNECT", or the request's
	Host   string // host:port of a CONNECT; the Host of a request
	Path   string // a request's path; "" for a CONNECT
	// Header of a request (or a CONNECT), the values of the headers that
	// carry secrets replaced by Masked.
	Header http.Header
	Status int // what the proxy, or the server behind it, answered
}

// Masked stands for the value of a header that carries a secret.
const Masked = "<masked>"

// secret are the headers Seen masks.
var secret = []string{"Authorization", "Proxy-Authorization", "Openai-Organization",
	"Openai-Project", "Cookie", "Set-Cookie", "Api-Key", "X-Api-Key"}

// Proxy is the fake. Make one with New.
type Proxy struct {
	o     Options
	srv   *http.Server
	l     net.Listener
	conns atomic.Int64
	up    *http.Transport // where requests are sent on

	mu   sync.Mutex
	seen []Seen
}

type connKey struct{}

// New starts a proxy, and stops it when the test ends.
func New(t testing.TB, o Options) *Proxy {
	t.Helper()
	if os.Getenv(apitest.NoNetwork) != "" {
		t.Skipf("proxytest: %s is set: no local port to listen on", apitest.NoNetwork)
	}
	p, err := Start("127.0.0.1:0", o)
	if err != nil {
		t.Fatalf("proxytest: %v", err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

// Start starts a proxy listening on addr, for a demo outside a test.
func Start(addr string, o Options) (*Proxy, error) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	p := &Proxy{o: o, l: l, up: &http.Transport{Proxy: nil, ForceAttemptHTTP2: false}}
	if o.Origin != "" {
		p.up.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, o.Origin)
		}
	}
	p.srv = &http.Server{
		Handler: http.HandlerFunc(p.serve),
		ConnContext: func(ctx context.Context, _ net.Conn) context.Context {
			return context.WithValue(ctx, connKey{}, int(p.conns.Add(1)))
		},
	}
	go func() { _ = p.srv.Serve(l) }()
	return p, nil
}

// URL is the proxy's address, as HTTPS_PROXY takes it: with User and
// Password in it if set.
func (p *Proxy) URL() string {
	u := url.URL{Scheme: "http", Host: p.l.Addr().String()}
	if p.o.User != "" {
		u.User = url.UserPassword(p.o.User, p.o.Password)
	}
	return u.String()
}

// Addr is the proxy's host:port.
func (p *Proxy) Addr() string { return p.l.Addr().String() }

// Seen returns what the proxy saw so far, oldest first.
func (p *Proxy) Seen() []Seen {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.seen)
}

// Conns is how many connections clients opened to the proxy.
func (p *Proxy) Conns() int { return int(p.conns.Load()) }

// Close stops the proxy and drops its connections.
func (p *Proxy) Close() error { return p.srv.Close() }

func (p *Proxy) note(s Seen) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seen = append(p.seen, s)
}

// mask is h with the values of the secret headers masked.
func mask(h http.Header) http.Header {
	h = h.Clone()
	for _, name := range secret {
		if _, ok := h[name]; ok {
			h[name] = []string{Masked}
		}
	}
	return h
}

// authorized reports whether r carries the credentials the proxy wants.
func (p *Proxy) authorized(r *http.Request) bool {
	if p.o.User == "" {
		return true
	}
	user, pass, ok := (&http.Request{Header: http.Header{
		"Authorization": r.Header.Values("Proxy-Authorization")}}).BasicAuth()
	return ok && user == p.o.User && pass == p.o.Password
}

func (p *Proxy) serve(w http.ResponseWriter, r *http.Request) {
	conn := r.Context().Value(connKey{}).(int)
	seen := Seen{Conn: conn, Method: r.Method, Host: r.Host, Header: mask(r.Header)}
	if r.Method != http.MethodConnect {
		seen.Path = r.URL.Path
	}
	if !p.authorized(r) {
		seen.Status = http.StatusProxyAuthRequired
		p.note(seen)
		w.Header().Set("Proxy-Authenticate", `Basic realm="proxytest"`)
		http.Error(w, "proxy authentication required", http.StatusProxyAuthRequired)
		return
	}
	if r.Method != http.MethodConnect {
		p.forward(w, r, seen)
		return
	}
	target := r.Host
	if p.o.Origin != "" {
		target = p.o.Origin
	}
	up, err := net.Dial("tcp", target)
	if err != nil {
		seen.Status = http.StatusBadGateway
		p.note(seen)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	seen.Status = http.StatusOK
	p.note(seen)
	w.WriteHeader(http.StatusOK)
	client, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		up.Close()
		return
	}
	go splice(client, buf, up)
}

// splice copies between the client, whose bytes read so far are in buf,
// and up, until either side is done.
func splice(client net.Conn, buf *bufio.ReadWriter, up net.Conn) {
	defer client.Close()
	defer up.Close()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, buf); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, up); done <- struct{}{} }()
	<-done
}

// forward sends a plain-HTTP request on, to Origin or where it names, and
// copies the reply back.
func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, seen Seen) {
	out := r.Clone(r.Context())
	out.RequestURI = ""
	out.Header.Del("Proxy-Authorization")
	out.Header.Del("Proxy-Connection")
	resp, err := p.up.RoundTrip(out)
	if err != nil {
		seen.Status = http.StatusBadGateway
		p.note(seen)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	seen.Status = resp.StatusCode
	p.note(seen)
	for k, vs := range resp.Header {
		w.Header()[k] = vs
	}
	w.WriteHeader(resp.StatusCode)
	copyFlushing(w, resp.Body)
}

// copyFlushing copies body to w, flushing as it goes: a stream of events
// reaches the client as it comes.
func copyFlushing(w io.Writer, body io.Reader) {
	f, _ := w.(http.Flusher)
	buf := make([]byte, 32<<10)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if f != nil {
				f.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}
