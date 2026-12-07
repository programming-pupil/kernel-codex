package main

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/httpclient"
	"github.com/programming-pupil/kernel-codex/httpclient/proxytest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// httpEnv sets the proxy and certificate variables to vars for the rest
// of the test, and every other one of them blank: not set.
func httpEnv(t *testing.T, vars map[string]string) {
	t.Helper()
	for _, v := range append(slices.Clone(proxyVars), httpclient.CAVar, httpclient.CertFileVar) {
		t.Setenv(v, vars[v])
	}
}

// inspectingProxy is a proxy that opens HTTPS itself, as a company's may,
// and sends what it reads on to api.
func inspectingProxy(t *testing.T, api *apitest.Server) *proxytest.Proxy {
	t.Helper()
	u, err := url.Parse(api.URL())
	if err != nil {
		t.Fatal(err)
	}
	return proxytest.New(t, proxytest.Options{Inspect: true, Origin: u.Host})
}

// The address exec sends to: .test names never resolve, so a request
// that skipped the proxy would fail at once, and reach no one.
const testBaseURL = "https://api.openai.test/v1"

// TestExecThroughProxy: exec's requests go through HTTPS_PROXY. This
// proxy opens HTTPS with its own CA: trusted, as KCODEX_CA_CERTIFICATE
// says, the turn goes through, and the proxy sees all, the key masked in
// its log. Lesson 29.
func TestExecThroughProxy(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	proxy := inspectingProxy(t, api)
	httpEnv(t, map[string]string{
		"HTTPS_PROXY":    proxy.URL(),
		httpclient.CAVar: proxy.CA().WriteFile(t, t.TempDir(), "proxy-ca.pem"),
	})
	code, stdout, stderr := execTo(t, `openai_base_url = "`+testBaseURL+`"`, map[string]string{"OPENAI_API_KEY": "test-key-1"})
	if code != 0 || stdout != "好。\n" {
		t.Fatalf("exit %d, stdout %q, stderr: %s", code, stdout, stderr)
	}
	seen := proxy.Seen()
	if len(seen) != 2 || seen[0].Method != "CONNECT" || seen[0].Host != "api.openai.test:443" ||
		seen[1].Method != "POST" || seen[1].Path != "/v1/responses" ||
		!slices.Equal(seen[1].Header["Authorization"], []string{proxytest.Masked}) {
		t.Errorf("the proxy saw %+v", seen)
	}
}

// TestExecUntrustedProxy: without its CA, the proxy's certificate is
// refused, once: asked again, it would show the same. The error says
// what was trusted and what to set; nothing reached the server.
func TestExecUntrustedProxy(t *testing.T) {
	api := apitest.New(t)
	proxy := inspectingProxy(t, api)
	httpEnv(t, map[string]string{"HTTPS_PROXY": proxy.URL()})
	code, _, stderr := execTo(t, `openai_base_url = "`+testBaseURL+`"`, map[string]string{"OPENAI_API_KEY": "test-key-1"})
	if code == 0 || !strings.Contains(stderr, "x509: certificate signed by unknown authority (trusted: the system's certificates;"+
		" if a proxy here re-signs HTTPS, set KCODEX_CA_CERTIFICATE to a PEM file of its CA)") {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if seen := proxy.Wait(1); len(seen) != 1 || seen[0].Method != "CONNECT" {
		t.Errorf("the proxy saw %+v, want one CONNECT", seen)
	}
	if n := len(api.Requests()); n != 0 {
		t.Errorf("the server got %d requests", n)
	}
}

// TestExecConfigServerThroughProxy: the config server's bundle is
// fetched as the model's requests go, through HTTPS_PROXY, trusting
// KCODEX_CA_CERTIFICATE: a client of its own would skip both.
func TestExecConfigServerThroughProxy(t *testing.T) {
	srv := configServer(t, &config.Bundle{Config: config.Fragments{EnterpriseManaged: []config.Fragment{
		{ID: "cfg-1", Name: "org", Contents: "model = \"gpt-6-mini\"\n"},
	}}})
	u, err := url.Parse(srv)
	if err != nil {
		t.Fatal(err)
	}
	proxy := proxytest.New(t, proxytest.Options{Inspect: true, Origin: u.Host})
	httpEnv(t, map[string]string{
		"HTTPS_PROXY":    proxy.URL(),
		httpclient.CAVar: proxy.CA().WriteFile(t, t.TempDir(), "proxy-ca.pem"),
	})
	configHome(t, "", "")
	requirements(t, "[config_server]\nbase_url = \"https://config.corp.test\"\n")
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "说好"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, &stderr)
	}
	if got := m.Prompts()[0].Model; got != "gpt-6-mini" {
		t.Errorf("model %s, want the config server's gpt-6-mini", got)
	}
	seen := proxy.Seen()
	if len(seen) != 2 || seen[0].Method != "CONNECT" || seen[0].Host != "config.corp.test:443" ||
		seen[1].Method != "GET" || seen[1].Path != config.BundlePath {
		t.Errorf("the proxy saw %+v", seen)
	}
}

// TestExecBadCAFile: a CA file that holds no certificate stops exec
// before any request, and says which variable named it.
func TestExecBadCAFile(t *testing.T) {
	api := apitest.New(t) // a request here fails the test
	path := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	httpEnv(t, map[string]string{httpclient.CAVar: path})
	code, _, stderr := execTo(t, `openai_base_url = "`+api.URL()+`"`, map[string]string{"OPENAI_API_KEY": "test-key-1"})
	if want := "kcodex: KCODEX_CA_CERTIFICATE = " + path + ": no certificates in it."; code != 1 || !strings.Contains(stderr, want) {
		t.Errorf("exit %d, stderr: %s\nwant %s", code, stderr, want)
	}
}

// TestDebugHTTP: debug http shows the variables set, the password of a
// proxy hidden, what is trusted, and where each address goes: an http
// one through ALL_PROXY, HTTPS_PROXY being for https.
func TestDebugHTTP(t *testing.T) {
	ca := proxytest.MustCA(t, "corp root")
	path := ca.WriteFile(t, t.TempDir(), "corp.pem")
	httpEnv(t, map[string]string{
		"HTTPS_PROXY":    "http://kc:s3cret@proxy.corp.example:3128",
		"ALL_PROXY":      "socks5h://proxy.corp.example:1080",
		"no_proxy":       ".corp.example",
		httpclient.CAVar: path,
	})
	var stdout, stderr bytes.Buffer
	code := run([]string{"debug", "http", "https://api.openai.com/v1/responses", "https://models.corp.example/v1",
		"http://localhost:11434/v1", "http://example.com/"}, &stdout, &stderr)
	want := `proxy variables:
    HTTPS_PROXY = http://kc:xxxxx@proxy.corp.example:3128
    ALL_PROXY = socks5h://proxy.corp.example:1080
    no_proxy = .corp.example
certificates:
    the system's certificates and 1 certificate in KCODEX_CA_CERTIFICATE = ` + path + `
requests:
    https://api.openai.com/v1/responses → http://kc:xxxxx@proxy.corp.example:3128 (HTTPS_PROXY)
    https://models.corp.example/v1 → direct (NO_PROXY)
    http://localhost:11434/v1 → direct (this machine)
    http://example.com/ → socks5h://proxy.corp.example:1080 (ALL_PROXY)
`
	if code != 0 || stdout.String() != want {
		t.Errorf("exit %d, stdout:\n%s\nwant:\n%s\nstderr: %s", code, &stdout, want, &stderr)
	}
}
