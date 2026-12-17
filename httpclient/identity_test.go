package httpclient

import (
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// TestUserAgent: name/version (system; arch) terminal. The terminal is
// TERM_PROGRAM, with its version; else TERM; else unknown. What a header
// may not hold, or Codex lets through in a terminal's name, becomes "_".
// Lesson 30.
func TestUserAgent(t *testing.T) {
	head := "kcodex/1.2.3 (" + system() + "; " + runtime.GOARCH + ") "
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"TERM_PROGRAM": "iTerm.app", "TERM_PROGRAM_VERSION": "3.5.0", "TERM": "xterm-256color"}, "iTerm.app/3.5.0"},
		{map[string]string{"TERM_PROGRAM": "Apple_Terminal", "TERM": "xterm-256color"}, "Apple_Terminal"},
		{map[string]string{"TERM": "xterm-256color"}, "xterm-256color"},
		{map[string]string{}, "unknown"},
		{map[string]string{"TERM_PROGRAM": "我的 终端", "TERM_PROGRAM_VERSION": "1.0;beta"}, "_____/1.0_beta"},
		{map[string]string{"TERM": "vt100\r\nX-Injected: 1"}, "vt100__X-Injected__1"},
	} {
		if got := UserAgent("kcodex", "1.2.3", env(c.env)); got != head+c.want {
			t.Errorf("%v: got %q, want %q", c.env, got, head+c.want)
		}
	}
	if got := UserAgent("kc\tdex", "1.0\n", env(nil)); strings.ContainsAny(got, "\t\n") ||
		!strings.HasPrefix(got, "kc_dex/1.0_ (") {
		t.Errorf("got %q: not printable ASCII", got)
	}
}

// TestFactoryIdentity: the clients of a Factory WithIdentity send its
// originator and User-Agent with every request, unless the request has
// its own; the request handed to the client is left as it was. Without
// an identity, Go's User-Agent goes, and no originator. Lesson 30.
func TestFactoryIdentity(t *testing.T) {
	var mu sync.Mutex
	var got []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Header.Clone())
		mu.Unlock()
	}))
	defer srv.Close()
	f, err := New(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	id := Identity{Originator: "kcodex", UserAgent: "kcodex/1.2.3 (test; arm64) unknown"}
	send := func(c *http.Client, ua string) *http.Request {
		r, err := http.NewRequest(http.MethodGet, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		if ua != "" {
			r.Header.Set("User-Agent", ua)
		}
		resp, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return r
	}
	mine := f.WithIdentity(id)
	r := send(mine.Client(Options{}), "")
	send(mine.Client(Options{}), "gateway-probe/1")
	send(f.Client(Options{}), "")

	if len(r.Header) != 0 {
		t.Errorf("the request handed over now has %v", r.Header)
	}
	want := []struct{ originator, ua string }{
		{"kcodex", id.UserAgent},
		{"kcodex", "gateway-probe/1"},
		{"", "Go-http-client/1.1"},
	}
	for i, w := range want {
		if o, ua := got[i].Get(OriginatorHeader), got[i].Get("User-Agent"); o != w.originator || ua != w.ua {
			t.Errorf("request %d: originator %q, User-Agent %q; want %q, %q", i+1, o, ua, w.originator, w.ua)
		}
	}
}
