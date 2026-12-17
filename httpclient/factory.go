package httpclient

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Factory makes the HTTP clients kcodex sends its requests with: every
// one goes through the proxy the environment says, and trusts the
// certificates it says. Make one with New.
//
// The clients of one Factory share one Transport, and so its
// connections: two requests to one server, the second goes on the
// connection of the first, through the tunnel the proxy opened for it.
// Codex builds a client for each request instead, on its HTTP path
// (create_client_for_route in login's default_client.rs), and opens a
// connection for each.
type Factory struct {
	proxy *Proxy
	trust *Trust
	base  *http.Transport
	id    Identity // Lesson 30
}

// New reads the proxy and the certificates to trust from env, and makes
// a Factory. An error says which variable is wrong.
func New(env LookupEnv) (*Factory, error) {
	p, err := ProxyFromEnv(env)
	if err != nil {
		return nil, err
	}
	t, err := TrustFromEnv(env, x509.SystemCertPool)
	if err != nil {
		return nil, err
	}
	return NewFactory(p, t), nil
}

// NewFactory makes a Factory whose clients go through p and trust t.
func NewFactory(p *Proxy, t *Trust) *Factory {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = p.Func()
	base.TLSClientConfig = &tls.Config{RootCAs: t.Pool}
	return &Factory{proxy: p, trust: t, base: base}
}

// Options say how a client of a Factory works, besides the proxy and the
// certificates.
type Options struct {
	// Timeout is how long a request may take, the reply read to the end
	// included; 0 for no limit. A model's reply streams for minutes: its
	// client has none, and its own idle timeout (Lesson 15).
	Timeout time.Duration
	// ConnectTimeout is how long a connection may take to open, to the
	// proxy when there is one; 0 for Go's (30 seconds). A client with one
	// has connections of its own.
	ConnectTimeout time.Duration
}

// WithIdentity is a Factory like f, whose clients put id's headers on
// each request: originator and User-Agent. It shares f's Transport, and
// so its connections. Lesson 30.
func (f *Factory) WithIdentity(id Identity) *Factory {
	g := *f
	g.id = id
	return &g
}

// Client makes a client.
func (f *Factory) Client(o Options) *http.Client {
	t := f.base
	if o.ConnectTimeout > 0 {
		t = t.Clone()
		t.DialContext = (&net.Dialer{Timeout: o.ConnectTimeout, KeepAlive: 30 * time.Second}).DialContext
	}
	var rt http.RoundTripper = hinted{t, f.trust}
	if f.id != (Identity{}) {
		rt = identified{hinted{t, f.trust}, f.id}
	}
	return &http.Client{Transport: rt, Timeout: o.Timeout}
}

// Route is where a request to u goes, and why: see Proxy.Route.
func (f *Factory) Route(u *url.URL) (*url.URL, string) { return f.proxy.Route(u) }

// Trust is what the clients trust.
func (f *Factory) Trust() *Trust { return f.trust }

// hinted is a Transport whose error about a certificate refused says
// what was trusted, and what to do.
type hinted struct {
	t     *http.Transport
	trust *Trust
}

func (h hinted) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := h.t.RoundTrip(r)
	if err != nil && Untrusted(err) {
		err = &UntrustedError{Err: err, Trust: h.trust}
	}
	return resp, err
}

// CloseIdleConnections lets http.Client's close the Transport's.
func (h hinted) CloseIdleConnections() { h.t.CloseIdleConnections() }

// UntrustedError is a server's certificate refused, with what kcodex
// trusted. Codex takes it for a connection that failed, and waits for
// the network (Lesson 15).
type UntrustedError struct {
	Err   error
	Trust *Trust
}

func (e *UntrustedError) Error() string {
	msg := e.Err.Error() + " (trusted: " + e.Trust.String()
	if !e.Trust.adds() {
		msg += "; if a proxy here re-signs HTTPS, set " + CAVar + " to a PEM file of its CA"
	}
	return msg + ")"
}

func (e *UntrustedError) Unwrap() error { return e.Err }

// String says what t trusts: "the system's certificates", "1 certificate
// in KCODEX_CA_CERTIFICATE = /path/ca.pem", and so on.
func (t *Trust) String() string {
	var parts []string
	if len(t.Files) == 0 || t.Files[0].Var != CertFileVar {
		parts = append(parts, "the system's certificates")
	}
	for _, f := range t.Files {
		n := fmt.Sprintf("%d certificates", len(f.Certs))
		if len(f.Certs) == 1 {
			n = "1 certificate"
		}
		parts = append(parts, fmt.Sprintf("%s in %s = %s", n, f.Var, f.Path))
	}
	return strings.Join(parts, " and ")
}

// adds reports whether KCODEX_CA_CERTIFICATE adds a file.
func (t *Trust) adds() bool {
	for _, f := range t.Files {
		if f.Var == CAVar {
			return true
		}
	}
	return false
}
