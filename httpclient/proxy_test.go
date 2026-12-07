package httpclient

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/httpclient/proxytest"
)

// env is a test's environment: the variables in it, nothing else.
func env(vars map[string]string) LookupEnv {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// route is where p sends a request to target: the proxy's address, or
// "direct", and why.
func route(t *testing.T, p *Proxy, target string) string {
	t.Helper()
	proxy, why := p.Route(mustURL(t, target))
	if proxy == nil {
		return "direct (" + why + ")"
	}
	return proxy.String() + " (" + why + ")"
}

// TestProxyVariables: which variable a request goes by, as Codex reads
// them: by the scheme of the address, ALL_PROXY when its own is not set,
// upper case before lower case, a blank value no value.
func TestProxyVariables(t *testing.T) {
	const https, http = "https://api.openai.com/v1/responses", "http://models.example.com/v1/responses"
	tests := []struct {
		name  string
		vars  map[string]string
		https string // where a request to https goes
		http  string // and one to http
	}{
		{"none", nil, "direct (no proxy set)", "direct (no proxy set)"},
		{"https only", map[string]string{"HTTPS_PROXY": "http://p1:8080"},
			"http://p1:8080 (HTTPS_PROXY)", "direct (no proxy set)"},
		{"http only", map[string]string{"HTTP_PROXY": "http://p2:8080"},
			"direct (no proxy set)", "http://p2:8080 (HTTP_PROXY)"},
		{"all", map[string]string{"ALL_PROXY": "http://p3:8080"},
			"http://p3:8080 (ALL_PROXY)", "http://p3:8080 (ALL_PROXY)"},
		{"own before all", map[string]string{"HTTPS_PROXY": "http://p1:8080", "ALL_PROXY": "http://p3:8080"},
			"http://p1:8080 (HTTPS_PROXY)", "http://p3:8080 (ALL_PROXY)"},
		{"lower case", map[string]string{"https_proxy": "http://p4:8080", "all_proxy": "socks5h://p5:1080"},
			"http://p4:8080 (https_proxy)", "socks5h://p5:1080 (all_proxy)"},
		{"upper before lower", map[string]string{"HTTPS_PROXY": "http://up:1", "https_proxy": "http://low:2"},
			"http://up:1 (HTTPS_PROXY)", "direct (no proxy set)"},
		{"blank is not set", map[string]string{"HTTPS_PROXY": " ", "https_proxy": "http://low:2"},
			"http://low:2 (https_proxy)", "direct (no proxy set)"},
		{"no scheme is http", map[string]string{"HTTPS_PROXY": "proxy.corp:3128"},
			"http://proxy.corp:3128 (HTTPS_PROXY)", "direct (no proxy set)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := ProxyFromEnv(env(tt.vars))
			if err != nil {
				t.Fatal(err)
			}
			if got := route(t, p, https); got != tt.https {
				t.Errorf("https: %s, want %s", got, tt.https)
			}
			if got := route(t, p, http); got != tt.http {
				t.Errorf("http: %s, want %s", got, tt.http)
			}
		})
	}
}

// TestProxyWebSocket: wss takes HTTPS_PROXY, then HTTP_PROXY, then
// ALL_PROXY, as in Codex; ws takes HTTP_PROXY, then ALL_PROXY.
func TestProxyWebSocket(t *testing.T) {
	p, err := ProxyFromEnv(env(map[string]string{"HTTP_PROXY": "http://p2:8080", "ALL_PROXY": "http://p3:8080"}))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := route(t, p, "wss://api.openai.com/v1/responses"), "http://p2:8080 (HTTP_PROXY)"; got != want {
		t.Errorf("wss: %s, want %s", got, want)
	}
	p, _ = ProxyFromEnv(env(map[string]string{"ALL_PROXY": "http://p3:8080"}))
	if got, want := route(t, p, "ws://models.example.com/"), "http://p3:8080 (ALL_PROXY)"; got != want {
		t.Errorf("ws: %s, want %s", got, want)
	}
}

// TestNoProxy: NO_PROXY as curl reads it: a name covers the names under
// it, but not a name that merely ends the same way; IP addresses and
// networks; a port; "*".
func TestNoProxy(t *testing.T) {
	tests := []struct {
		noProxy string
		direct  []string
		proxied []string
	}{
		{"example.com", []string{"https://example.com/", "https://api.example.com/", "http://a.b.example.com/"},
			[]string{"https://notexample.com/", "https://example.com.evil.test/"}},
		{".example.com", []string{"https://example.com/", "https://api.example.com/"}, []string{"https://notexample.com/"}},
		{"*.example.com", []string{"https://api.example.com/"}, []string{"https://notexample.com/"}},
		{"EXAMPLE.com", []string{"https://api.Example.COM./"}, nil},
		{"10.0.0.0/8, 192.168.1.5", []string{"https://10.1.2.3/", "https://192.168.1.5:8443/"},
			[]string{"https://11.0.0.1/", "https://192.168.1.6/"}},
		{"2001:db8::/32", []string{"https://[2001:db8::7]/"}, []string{"https://[2001:db9::7]/"}},
		{"example.com:8443", []string{"https://api.example.com:8443/"}, []string{"https://api.example.com/"}},
		{"*", []string{"https://api.openai.com/", "http://10.0.0.1/"}, nil},
		{" , ,", nil, []string{"https://api.openai.com/"}},
	}
	for _, tt := range tests {
		p, err := ProxyFromEnv(env(map[string]string{"ALL_PROXY": "http://proxy:3128", "NO_PROXY": tt.noProxy}))
		if err != nil {
			t.Fatal(err)
		}
		for _, target := range tt.direct {
			if got := route(t, p, target); got != "direct (NO_PROXY)" {
				t.Errorf("NO_PROXY=%q: %s goes %s, want direct", tt.noProxy, target, got)
			}
		}
		for _, target := range tt.proxied {
			if got := route(t, p, target); !strings.HasPrefix(got, "http://proxy:3128") {
				t.Errorf("NO_PROXY=%q: %s goes %s, want through the proxy", tt.noProxy, target, got)
			}
		}
	}
}

// TestProxyThisMachine: localhost and loopback addresses go direct, with
// no NO_PROXY: Go's rule, not reqwest's.
func TestProxyThisMachine(t *testing.T) {
	p, err := ProxyFromEnv(env(map[string]string{"ALL_PROXY": "http://proxy:3128"}))
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"http://localhost:11434/v1", "http://127.0.0.1:1234/v1", "https://[::1]:8443/",
		"http://127.1.2.3/", "http://LOCALHOST./"} {
		if got := route(t, p, target); got != "direct (this machine)" {
			t.Errorf("%s goes %s, want direct", target, got)
		}
	}
}

// TestProxyBad: a value that is no proxy address is an error that names
// the variable, the password in it hidden.
func TestProxyBad(t *testing.T) {
	for vars, want := range map[[2]string]string{
		{"HTTPS_PROXY", "http://[::1"}:                `HTTPS_PROXY is not a proxy address: "http://[::1"`,
		{"all_proxy", "ftp://u:secret@proxy:21"}:      "all_proxy = ftp://u:xxxxx@proxy:21: kcodex takes http, https, socks5 and socks5h proxies, not ftp",
		{"HTTP_PROXY", "http://u:secret@[::1:3128/x"}: `HTTP_PROXY is not a proxy address: "http://xxxxx@[::1:3128/x"`,
	} {
		_, err := ProxyFromEnv(env(map[string]string{vars[0]: vars[1]}))
		if err == nil || err.Error() != want {
			t.Errorf("%s=%s: err = %v, want %s", vars[0], vars[1], err, want)
		}
	}
}

func TestRedact(t *testing.T) {
	for in, want := range map[string]string{
		"http://u:secret@proxy:8080": "http://u:xxxxx@proxy:8080",
		"http://u@proxy:8080":        "http://u@proxy:8080",
		"http://proxy:8080":          "http://proxy:8080",
		"http://u:secret@[::1/x":     "http://xxxxx@[::1/x",
	} {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
}

// client is a client whose requests go by p, trusting srv's certificate.
func client(p *Proxy, srv *httptest.Server) *http.Client {
	t := srv.Client().Transport.(*http.Transport).Clone()
	t.Proxy = p.Func()
	return &http.Client{Transport: t}
}

// get gets target with c and returns the body.
func get(t *testing.T, c *http.Client, target string) string {
	t.Helper()
	resp, err := c.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}

// TestProxyTunnel: with only ALL_PROXY set, a request to an https
// address asks the proxy for a tunnel (CONNECT) to the host it names;
// the proxy sees the host, not the request. One to an http address goes
// to the proxy whole. A server on this machine stands for both hosts.
func TestProxyTunnel(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello from "+r.Host)
	}))
	defer srv.Close()
	proxy := proxytest.New(t, proxytest.Options{Origin: srv.Listener.Addr().String()})
	p, err := ProxyFromEnv(env(map[string]string{"ALL_PROXY": proxy.URL()}))
	if err != nil {
		t.Fatal(err)
	}
	c := client(p, srv)
	// httptest's certificate is for example.com, among others.
	if got := get(t, c, "https://example.com/v1/models"); got != "hello from example.com" {
		t.Errorf("got %q", got)
	}
	seen := proxy.Seen()
	if len(seen) != 1 || seen[0].Method != "CONNECT" || seen[0].Host != "example.com:443" || seen[0].Path != "" {
		t.Fatalf("the proxy saw %+v, want one CONNECT example.com:443", seen)
	}

	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "plain "+r.URL.Path)
	}))
	defer plain.Close()
	proxy = proxytest.New(t, proxytest.Options{Origin: plain.Listener.Addr().String()})
	p, _ = ProxyFromEnv(env(map[string]string{"ALL_PROXY": proxy.URL()}))
	if got := get(t, client(p, srv), "http://models.example.com/v1/models"); got != "plain /v1/models" {
		t.Errorf("got %q", got)
	}
	if seen := proxy.Seen(); len(seen) != 1 || seen[0].Method != "GET" || seen[0].Path != "/v1/models" {
		t.Errorf("the proxy saw %+v, want the GET itself", seen)
	}
}

// TestProxyAuth: a proxy that wants a password gets it from the address
// (Go sends it as Proxy-Authorization); a wrong one is a 407. The proxy's
// log shows the header, its value masked.
func TestProxyAuth(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	proxy := proxytest.New(t, proxytest.Options{Origin: srv.Listener.Addr().String(), User: "kc", Password: "s3cret"})
	p, err := ProxyFromEnv(env(map[string]string{"HTTPS_PROXY": proxy.URL()}))
	if err != nil {
		t.Fatal(err)
	}
	get(t, client(p, srv), "https://example.com/")
	seen := proxy.Seen()
	if len(seen) != 1 || seen[0].Status != 200 || !slices.Equal(seen[0].Header["Proxy-Authorization"], []string{proxytest.Masked}) {
		t.Fatalf("the proxy saw %+v", seen)
	}

	wrong := strings.Replace(proxy.URL(), "s3cret", "nope", 1)
	p, _ = ProxyFromEnv(env(map[string]string{"HTTPS_PROXY": wrong}))
	_, err = client(p, srv).Get("https://example.com/")
	if err == nil || !strings.Contains(err.Error(), "Proxy Authentication Required") {
		t.Errorf("err = %v, want a 407", err)
	}
}
