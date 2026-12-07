package httpclient

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/httpclient/proxytest"
)

// TestFactoryReuse: the clients of a Factory share connections. Two
// requests to one server through a proxy, from two clients of one
// Factory: one CONNECT, one connection to the proxy. A client with a
// connect timeout has connections of its own, through the proxy too.
func TestFactoryReuse(t *testing.T) {
	ca := proxytest.MustCA(t, "corp root")
	srv := ca.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	proxy := proxytest.New(t, proxytest.Options{Origin: srv.Listener.Addr().String()})
	f, err := New(env(map[string]string{
		"HTTPS_PROXY": proxy.URL(),
		CAVar:         ca.WriteFile(t, t.TempDir(), "corp.pem"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []*http.Client{f.Client(Options{}), f.Client(Options{Timeout: time.Minute})} {
		if got := get(t, c, "https://api.openai.test/v1/models"); got != "ok" {
			t.Fatalf("got %q", got)
		}
	}
	if n, conns := len(proxy.Seen()), proxy.Conns(); n != 1 || conns != 1 {
		t.Errorf("the proxy saw %d CONNECTs on %d connections, want 1 on 1", n, conns)
	}

	if got := get(t, f.Client(Options{ConnectTimeout: 5 * time.Second}), "https://api.openai.test/v1/models"); got != "ok" {
		t.Fatalf("got %q", got)
	}
	if n, conns := len(proxy.Seen()), proxy.Conns(); n != 2 || conns != 2 {
		t.Errorf("the proxy saw %d CONNECTs on %d connections, want 2 on 2", n, conns)
	}
}

// TestFactoryUntrusted: a certificate refused says what was trusted;
// and, if KCODEX_CA_CERTIFICATE added nothing, what to do.
func TestFactoryUntrusted(t *testing.T) {
	ca := proxytest.MustCA(t, "corp root")
	other := proxytest.MustCA(t, "other root")
	srv := ca.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	path := other.WriteFile(t, t.TempDir(), "other.pem")
	tests := []struct {
		vars map[string]string
		want string
	}{
		{nil, "(trusted: the system's certificates; if a proxy here re-signs HTTPS, set KCODEX_CA_CERTIFICATE to a PEM file of its CA)"},
		{map[string]string{CAVar: path}, "(trusted: the system's certificates and 1 certificate in KCODEX_CA_CERTIFICATE = " + path + ")"},
		{map[string]string{CertFileVar: path}, "(trusted: 1 certificate in SSL_CERT_FILE = " + path +
			"; if a proxy here re-signs HTTPS, set KCODEX_CA_CERTIFICATE to a PEM file of its CA)"},
	}
	for _, tt := range tests {
		f, err := New(env(tt.vars))
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.Client(Options{}).Get(srv.URL)
		var ue *UntrustedError
		if !errors.As(err, &ue) || !Untrusted(err) || !strings.HasSuffix(err.Error(), tt.want) {
			t.Errorf("err = %v\nwant it to end %s", err, tt.want)
		}
	}
}

// TestFactoryBad: New says which variable is wrong.
func TestFactoryBad(t *testing.T) {
	for _, tt := range []struct {
		vars map[string]string
		want string
	}{
		{map[string]string{"HTTPS_PROXY": "ftp://proxy:21"}, "HTTPS_PROXY = ftp://proxy:21: "},
		{map[string]string{CAVar: "/nonexistent/ca.pem"}, "KCODEX_CA_CERTIFICATE = /nonexistent/ca.pem: "},
	} {
		if _, err := New(env(tt.vars)); err == nil || !strings.HasPrefix(err.Error(), tt.want) {
			t.Errorf("New(%v) = %v, want %s…", tt.vars, err, tt.want)
		}
	}
}
