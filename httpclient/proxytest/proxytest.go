// Package proxytest is a fake forward proxy on a local port, for tests
// and demos of what goes through a proxy: it notes each tunnel and each
// request, the secrets in their headers masked.
//
// It works two ways. By default it tunnels: a CONNECT gets a connection
// to the host it names, and the bytes go through untouched; the proxy
// sees the host, never what is said. With Inspect it opens the TLS of
// each tunnel itself, as a company's TLS inspection does: it shows the
// client a certificate for the host, signed by its own CA, reads each
// request, and sends it on. A client that does not trust that CA refuses
// the certificate. Codex's tests have a proxy of the second kind
// (spawn_tls_intercepting_proxy in http-client/tests/ca_env.rs). Lesson
// 29.
package proxytest

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Options say how the proxy works.
type Options struct {
	// Origin, if not "", is where every tunnel and every request goes,
	// whatever host it names: "127.0.0.1:port" of a fake server standing
	// in for api.openai.com, say. "": the host named.
	Origin string
	// Inspect opens each tunnel's TLS with a certificate CA signs (a new
	// CA if nil), and sends each request on: over plain HTTP to Origin
	// if set, else over TLS to the host the CONNECT named.
	Inspect bool
	CA      *CA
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
	// Err is what went wrong as the proxy saw it: dialing the host, or
	// the TLS of an inspected tunnel ("remote error: tls: bad
	// certificate": the client refused the proxy's certificate). "" if
	// nothing did.
	Err string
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

	mu      sync.Mutex
	seen    []Seen
	changed chan struct{} // closed when something more is seen
}

type connKey struct{}

// noNetwork is apitest.NoNetwork, the variable set where no port may be
// opened. proxytest cannot import apitest: apitest imports model, which
// imports httpclient, whose tests import proxytest.
const noNetwork = "KCODEX_SANDBOX_NETWORK_DISABLED"

// New starts a proxy, and stops it when the test ends.
func New(t testing.TB, o Options) *Proxy {
	t.Helper()
	if os.Getenv(noNetwork) != "" {
		t.Skipf("proxytest: %s is set: no local port to listen on", noNetwork)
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
	if o.Inspect && o.CA == nil {
		ca, err := NewCA("proxytest inspection CA")
		if err != nil {
			return nil, err
		}
		o.CA = ca
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	p := &Proxy{o: o, l: l, up: &http.Transport{Proxy: nil, ForceAttemptHTTP2: false}, changed: make(chan struct{})}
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

// CA is the CA an inspecting proxy signs with; nil if it does not inspect.
func (p *Proxy) CA() *CA { return p.o.CA }

// Seen returns what the proxy saw so far, oldest first.
func (p *Proxy) Seen() []Seen {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.seen)
}

// Wait waits until the proxy has seen n things, for 5 seconds at most,
// and returns what it saw. A client can be done before the proxy is: it
// refused the proxy's certificate and hung up, and the proxy notes that
// a moment later.
func (p *Proxy) Wait(n int) []Seen {
	timeout := time.After(5 * time.Second)
	for {
		p.mu.Lock()
		seen, changed := slices.Clone(p.seen), p.changed
		p.mu.Unlock()
		if len(seen) >= n {
			return seen
		}
		select {
		case <-changed:
		case <-timeout:
			return seen
		}
	}
}

// Conns is how many connections clients opened to the proxy.
func (p *Proxy) Conns() int { return int(p.conns.Load()) }

// Close stops the proxy and drops its connections.
func (p *Proxy) Close() error { return p.srv.Close() }

func (p *Proxy) note(s Seen) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seen = append(p.seen, s)
	close(p.changed)
	p.changed = make(chan struct{})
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
	if p.o.Inspect {
		p.inspect(w, r, seen)
		return
	}
	target := r.Host
	if p.o.Origin != "" {
		target = p.o.Origin
	}
	up, err := net.Dial("tcp", target)
	if err != nil {
		seen.Status = http.StatusBadGateway
		seen.Err = err.Error()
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
		seen.Err = err.Error()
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

// inspect answers a CONNECT by opening its TLS with a certificate for
// the host it names, then reads the requests inside one by one, notes
// them, and sends them on.
func (p *Proxy) inspect(w http.ResponseWriter, r *http.Request, seen Seen) {
	host := r.Host
	w.WriteHeader(http.StatusOK)
	raw, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer raw.Close()
	cert, err := p.o.CA.Leaf(hostOnly(host))
	if err != nil {
		return
	}
	tc := tls.Server(&prefixed{Conn: raw, r: buf.Reader}, &tls.Config{
		Certificates: []tls.Certificate{*cert},
		NextProtos:   []string{"http/1.1"},
	})
	defer tc.Close()
	seen.Status = http.StatusOK
	if err := tc.Handshake(); err != nil {
		seen.Err = err.Error() // the client refused the certificate
		p.note(seen)
		return
	}
	p.note(seen)
	br := bufio.NewReader(tc)
	for {
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		seen := Seen{Conn: seen.Conn, Method: req.Method, Host: req.Host, Path: req.URL.Path, Header: mask(req.Header)}
		req.URL.Host = host
		req.URL.Scheme = "https"
		if p.o.Origin != "" {
			req.URL.Scheme = "http"
		}
		req.RequestURI = ""
		resp, err := p.up.RoundTrip(req)
		if err != nil {
			seen.Status = http.StatusBadGateway
			seen.Err = err.Error()
			p.note(seen)
			fmt.Fprintf(tc, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
			return
		}
		seen.Status = resp.StatusCode
		p.note(seen)
		err = resp.Write(tc)
		resp.Body.Close()
		if err != nil || resp.Close {
			return
		}
	}
}

// hostOnly is host:port without the port.
func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return strings.Trim(hostport, "[]")
}

// prefixed is a connection whose first bytes were read into r already.
type prefixed struct {
	net.Conn
	r *bufio.Reader
}

func (c *prefixed) Read(b []byte) (int, error) { return c.r.Read(b) }
