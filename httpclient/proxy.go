// Package httpclient builds the HTTP clients kcodex sends its requests
// with, in one place: which proxy a request goes through, which
// certificates a server's must chain to, which connections are reused.
// A request sent on a client made anywhere else would skip all three.
//
// Codex keeps it to one crate too (http-client, the only one that
// builds a reqwest client), for the same reason: "Callers that build a
// raw reqwest::Client directly bypass this policy entirely" (custom_ca.rs).
// Lesson 29.
package httpclient

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// LookupEnv reads a variable of the environment: os.LookupEnv, or a
// test's.
type LookupEnv func(name string) (string, bool)

// Proxy is where requests go through, as the environment says. Read it
// with ProxyFromEnv; the zero Proxy sends every request direct.
//
// The variables are Codex's, which are curl's: a request to an https
// address goes through HTTPS_PROXY, one to an http address through
// HTTP_PROXY, and either, if its own is not set, through ALL_PROXY;
// NO_PROXY lists the hosts that go direct. The upper-case name is read
// first, then the lower-case one; a blank value is no value. Codex's
// default (OutboundProxyPolicy::ReqwestDefault) leaves it to reqwest,
// which reads them so.
//
// Go's own http.ProxyFromEnvironment reads no ALL_PROXY, and reads the
// variables once in a process. ProxyFromEnv reads them each time it is
// called: when a Factory is made.
//
// One rule is Go's, not Codex's: localhost and loopback addresses always
// go direct. A model on this machine (Ollama, say) is not on the other
// side of the company's proxy; reqwest would send it there unless
// NO_PROXY said otherwise.
type Proxy struct {
	// http, https and all are HTTP_PROXY, HTTPS_PROXY and ALL_PROXY; nil
	// if not set.
	http, https, all setting
	no               noProxy
}

// setting is one proxy variable: the address, and the name it was read
// from.
type setting struct {
	url  *url.URL
	from string
}

// ProxyFromEnv reads the proxy variables from env. A value that is not
// an address is an error, which names the variable: requests would
// otherwise go direct, or fail, with no word why. One with no scheme,
// "proxy.corp:8080", is taken as http://, as curl and Go take it.
func ProxyFromEnv(env LookupEnv) (*Proxy, error) {
	p := &Proxy{}
	for _, v := range []struct {
		name string
		s    *setting
	}{{"HTTP_PROXY", &p.http}, {"HTTPS_PROXY", &p.https}, {"ALL_PROXY", &p.all}} {
		raw, from := lookup(env, v.name)
		if raw == "" {
			continue
		}
		u, err := parseProxy(raw, from)
		if err != nil {
			return nil, err
		}
		*v.s = setting{u, from}
	}
	no, _ := lookup(env, "NO_PROXY")
	p.no = parseNoProxy(no)
	return p, nil
}

// lookup reads the variable upper, then its lower-case name; blank is not
// set. It returns the value and the name it was read from.
func lookup(env LookupEnv, upper string) (string, string) {
	for _, name := range []string{upper, strings.ToLower(upper)} {
		if v, ok := env(name); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), name
		}
	}
	return "", ""
}

// parseProxy parses raw, the value of the variable from.
func parseProxy(raw, from string) (*url.URL, error) {
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("%s is not a proxy address: %q", from, Redact(raw))
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("%s = %s: kcodex takes http, https, socks5 and socks5h proxies, not %s",
			from, Redact(raw), u.Scheme)
	}
	return u, nil
}

// Route is what Proxy says about a request to u: the proxy it goes
// through, nil to go direct, and why: the variable the proxy came from,
// or what sends it direct. The variables are tried in Codex's order
// (resolve_env_proxy_route): https and wss addresses take HTTPS_PROXY,
// http and ws ones HTTP_PROXY, wss falls back to HTTP_PROXY too, and any
// to ALL_PROXY.
func (p *Proxy) Route(u *url.URL) (*url.URL, string) {
	var order []setting
	switch u.Scheme {
	case "https":
		order = []setting{p.https, p.all}
	case "wss":
		order = []setting{p.https, p.http, p.all}
	case "http", "ws":
		order = []setting{p.http, p.all}
	default:
		order = []setting{p.all}
	}
	var proxy setting
	for _, s := range order {
		if s.url != nil {
			proxy = s
			break
		}
	}
	if proxy.url == nil {
		return nil, "no proxy set"
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "localhost" || isLoopback(host) {
		return nil, "this machine"
	}
	if p.no.matches(host, port(u)) {
		return nil, "NO_PROXY"
	}
	return proxy.url, proxy.from
}

// Func is p as http.Transport.Proxy takes it.
func (p *Proxy) Func() func(*http.Request) (*url.URL, error) {
	return func(r *http.Request) (*url.URL, error) {
		proxy, _ := p.Route(r.URL)
		return proxy, nil
	}
}

// isLoopback reports whether host is a loopback address: 127.0.0.0/8, ::1.
func isLoopback(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

// port is u's port, or its scheme's.
func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch u.Scheme {
	case "https", "wss":
		return "443"
	}
	return "80"
}

// noProxy is NO_PROXY, parsed: the hosts that go direct.
type noProxy struct {
	all     bool
	nets    []netip.Prefix
	domains []domain
}

// domain is an entry of NO_PROXY that is a name: it covers the name and
// every name under it. port, if not "", is the only port it covers.
type domain struct{ name, port string }

// parseNoProxy reads NO_PROXY as curl does, and reqwest after it (and Go):
// entries split by commas; "*" is every host; an IP address, or a network
// like 10.0.0.0/8, covers the addresses in it; any other entry is a name,
// and covers that name and the names under it, "example.com" as much as
// ".example.com" (or "*.example.com"). A name may end in ":port".
func parseNoProxy(s string) noProxy {
	var n noProxy
	for _, e := range strings.Split(s, ",") {
		e = strings.ToLower(strings.TrimSpace(e))
		switch e {
		case "":
		case "*":
			n.all = true
		default:
			if prefix, err := netip.ParsePrefix(e); err == nil {
				n.nets = append(n.nets, prefix.Masked())
			} else if ip, err := netip.ParseAddr(strings.Trim(e, "[]")); err == nil {
				n.nets = append(n.nets, netip.PrefixFrom(ip, ip.BitLen()))
			} else {
				var d domain
				d.name = e
				if h, p, err := net.SplitHostPort(e); err == nil {
					d.name, d.port = h, p
				}
				d.name = strings.TrimPrefix(strings.TrimPrefix(d.name, "*"), ".")
				if d.name != "" {
					n.domains = append(n.domains, d)
				}
			}
		}
	}
	return n
}

// matches reports whether a request to host and port goes direct.
func (n noProxy) matches(host, port string) bool {
	if n.all {
		return true
	}
	if ip, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		for _, p := range n.nets {
			if p.Contains(ip.Unmap()) {
				return true
			}
		}
		return false
	}
	for _, d := range n.domains {
		if d.port != "" && d.port != port {
			continue
		}
		// The name itself, or one under it: a dot must come before the
		// suffix, or "notexample.com" would go direct for "example.com".
		if host == d.name || strings.HasSuffix(host, "."+d.name) {
			return true
		}
	}
	return false
}

// Redact is a proxy address fit to print: its password, if it has one,
// hidden. Codex hides the whole address (OutboundProxyRoute's Debug says
// <redacted>); the host is what a user checks, so kcodex keeps it.
func Redact(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		// Not an address: hide all that may be a user and a password.
		if at := strings.LastIndex(raw, "@"); at >= 0 {
			start := strings.Index(raw, "://") + len("://")
			if start < len("://") || start > at {
				start = 0
			}
			return raw[:start] + "xxxxx" + raw[at:]
		}
		return raw
	}
	if u.User == nil {
		return raw
	}
	if _, has := u.User.Password(); has {
		u.User = url.UserPassword(u.User.Username(), "xxxxx")
	}
	return u.String()
}
