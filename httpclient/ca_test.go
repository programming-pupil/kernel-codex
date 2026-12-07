package httpclient

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/httpclient/proxytest"
)

// systemOf is a test's system: it trusts the CAs given, and no other.
func systemOf(cas ...*proxytest.CA) SystemRoots {
	return func() (*x509.CertPool, error) {
		pool := x509.NewCertPool()
		for _, ca := range cas {
			pool.AddCert(ca.Cert())
		}
		return pool, nil
	}
}

// trusting is a client that trusts what tr says, and goes direct.
func trusting(tr *Trust) *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: tr.Pool}}}
}

// TestTrustNone: with neither variable set, or set blank, the system's
// certificates, as Go has them: the pool is nil, and the system's is not
// even read.
func TestTrustNone(t *testing.T) {
	tr, err := TrustFromEnv(env(map[string]string{CAVar: " ", CertFileVar: ""}), func() (*x509.CertPool, error) {
		t.Error("read the system's certificates")
		return nil, nil
	})
	if err != nil || tr.Pool != nil || len(tr.Files) != 0 {
		t.Errorf("TrustFromEnv = %+v, %v; want the system's", tr, err)
	}
}

// TestTrust: KCODEX_CA_CERTIFICATE adds to the system's certificates,
// SSL_CERT_FILE stands in for them. Three servers on this machine: one
// whose CA the system trusts, one a company's, one another's.
func TestTrust(t *testing.T) {
	public := proxytest.MustCA(t, "public root")
	corp := proxytest.MustCA(t, "corp root")
	other := proxytest.MustCA(t, "other root")
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	servers := map[string]*httptest.Server{
		"corp": corp.Server(t, ok), "other": other.Server(t, ok), "public": public.Server(t, ok),
	}
	dir := t.TempDir()
	corpFile, otherFile := corp.WriteFile(t, dir, "corp.pem"), other.WriteFile(t, dir, "other.pem")

	tests := []struct {
		name    string
		vars    map[string]string
		files   string // the variables of the files read, in order
		trusted string // the servers the client trusts
	}{
		{"KCODEX_CA_CERTIFICATE adds", map[string]string{CAVar: corpFile},
			"KCODEX_CA_CERTIFICATE", "corp public"},
		{"SSL_CERT_FILE replaces", map[string]string{CertFileVar: corpFile},
			"SSL_CERT_FILE", "corp"},
		{"both", map[string]string{CertFileVar: corpFile, CAVar: otherFile},
			"SSL_CERT_FILE KCODEX_CA_CERTIFICATE", "corp other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, err := TrustFromEnv(env(tt.vars), systemOf(public))
			if err != nil {
				t.Fatal(err)
			}
			var files []string
			for _, f := range tr.Files {
				files = append(files, f.Var)
			}
			if got := strings.Join(files, " "); got != tt.files {
				t.Errorf("files read: %s, want %s", got, tt.files)
			}
			c := trusting(tr)
			defer c.CloseIdleConnections()
			var trusted []string
			for _, name := range slices.Sorted(maps.Keys(servers)) {
				resp, err := c.Get(servers[name].URL)
				switch {
				case err == nil:
					resp.Body.Close()
					trusted = append(trusted, name)
				case !Untrusted(err):
					t.Errorf("%s: %v, want a certificate refused", name, err)
				}
			}
			if got := strings.Join(trusted, " "); got != tt.trusted {
				t.Errorf("trusted %q, want %q", got, tt.trusted)
			}
		})
	}
}

// TestTrustOpenSSL: a bundle as OpenSSL writes them: text between the
// blocks, a list of revoked certificates (skipped), a TRUSTED
// CERTIFICATE (the certificate, then OpenSSL's trust settings).
func TestTrustOpenSSL(t *testing.T) {
	corp := proxytest.MustCA(t, "corp root")
	other := proxytest.MustCA(t, "other root")
	// The trust settings: a SEQUENCE holding the OID of serverAuth.
	aux := []byte{0x30, 0x0a, 0x06, 0x08, 0x2b, 0x06, 0x01, 0x05, 0x05, 0x07, 0x03, 0x01}
	bundle := "# the company's roots\n" +
		string(pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: []byte{0x30, 0x00}})) +
		"subject=CN = corp root\n" +
		string(pem.EncodeToMemory(&pem.Block{Type: "TRUSTED CERTIFICATE", Bytes: append(slices.Clone(corp.Cert().Raw), aux...)})) +
		string(other.PEM())
	path := filepath.Join(t.TempDir(), "bundle.pem")
	if err := os.WriteFile(path, []byte(bundle), 0o644); err != nil {
		t.Fatal(err)
	}
	tr, err := TrustFromEnv(env(map[string]string{CAVar: path}), systemOf())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(tr.Files[0].Certs); n != 2 {
		t.Fatalf("read %d certificates, want 2", n)
	}
	c := trusting(tr)
	defer c.CloseIdleConnections()
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	for _, srv := range []*httptest.Server{corp.Server(t, ok), other.Server(t, ok)} {
		resp, err := c.Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
}

// TestTrustBad: a file that cannot be read, or holds no certificate, is
// an error that names the variable and the file, and says what to do.
func TestTrustBad(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	block := func(typ string, b []byte) string { return string(pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: b})) }
	tests := []struct {
		name, path, want string
	}{
		{"missing", filepath.Join(dir, "missing.pem"), "no such file or directory"},
		{"empty", write("empty.pem", ""), "no certificates in it"},
		{"not PEM", write("der.crt", "0\x82\x01\x0a"), "no certificates in it"},
		{"a CRL only", write("crl.pem", block("X509 CRL", []byte{0x30, 0x00})), "no certificates in it"},
		{"a key only", write("key.pem", block("EC PRIVATE KEY", []byte{0x30, 0x00})), "no certificates in it"},
		{"not a certificate", write("bad.pem", block("CERTIFICATE", []byte("hello"))), "certificate 1: x509: malformed certificate"},
	}
	for _, tt := range tests {
		for _, name := range []string{CAVar, CertFileVar} {
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				_, err := TrustFromEnv(env(map[string]string{name: tt.path}), systemOf())
				want := name + " = " + tt.path + ": " + tt.want + ". " + caHint
				if err == nil || err.Error() != want {
					t.Errorf("err = %v\nwant %s", err, want)
				}
			})
		}
	}
}

// TestInspectingProxy: a proxy that opens the TLS of each tunnel itself,
// as a company's TLS inspection does, shows a certificate its own CA
// signed. A client that does not trust that CA refuses it, and the proxy
// sees nothing of the request; one told to trust it by
// KCODEX_CA_CERTIFICATE goes through, and the proxy reads it all.
func TestInspectingProxy(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer api.Close()
	proxy := proxytest.New(t, proxytest.Options{Inspect: true, Origin: api.Listener.Addr().String()})
	p, err := ProxyFromEnv(env(map[string]string{"HTTPS_PROXY": proxy.URL()}))
	if err != nil {
		t.Fatal(err)
	}
	send := func(tr *Trust) error {
		tp := &http.Transport{Proxy: p.Func(), TLSClientConfig: &tls.Config{RootCAs: tr.Pool}}
		defer tp.CloseIdleConnections()
		req, _ := http.NewRequest(http.MethodPost, "https://api.openai.test/v1/responses", strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer test-key-made-up")
		resp, err := (&http.Client{Transport: tp}).Do(req)
		if err != nil {
			return err
		}
		return resp.Body.Close()
	}

	// The system's certificates: the proxy's CA, made just now, is not
	// among them.
	err = send(&Trust{})
	if !Untrusted(err) {
		t.Fatalf("err = %v, want the proxy's certificate refused", err)
	}
	t.Logf("the client: %v", err)
	seen := proxy.Wait(1)
	if len(seen) != 1 || seen[0].Method != "CONNECT" || !strings.Contains(seen[0].Err, "remote error: tls") {
		t.Fatalf("the proxy saw %+v, want one CONNECT the client hung up on", seen)
	}
	t.Logf("the proxy: CONNECT %s: %s", seen[0].Host, seen[0].Err)

	path := proxy.CA().WriteFile(t, t.TempDir(), "proxy-ca.pem")
	tr, err := TrustFromEnv(env(map[string]string{CAVar: path}), systemOf())
	if err != nil {
		t.Fatal(err)
	}
	if err := send(tr); err != nil {
		t.Fatal(err)
	}
	seen = proxy.Seen()[1:]
	if len(seen) != 2 || seen[0].Method != "CONNECT" || seen[0].Err != "" ||
		seen[1].Method != "POST" || seen[1].Path != "/v1/responses" ||
		!slices.Equal(seen[1].Header["Authorization"], []string{proxytest.Masked}) {
		t.Fatalf("the proxy saw %+v, want the CONNECT, then the POST, its key masked", seen)
	}
}
