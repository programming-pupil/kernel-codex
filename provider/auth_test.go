package provider_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/provider"
)

func ms(n int64) *int64 { return &n }

// printToken writes a script in a folder of its own that prints a new
// token each time it runs, test-token-1, test-token-2..., and notes each
// run in runs.log; before it prints, it runs pre, if any. It returns the
// auth that runs it, from its folder, as a config would say it, and the
// number of runs so far.
func printToken(t *testing.T, pre string) (provider.CommandAuth, func() int) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\n" + pre + "\necho run >> runs.log\nn=$(wc -l < runs.log | tr -d ' ')\necho \"test-token-$n\"\n"
	if err := os.WriteFile(filepath.Join(dir, "print-token.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	runs := func() int {
		b, err := os.ReadFile(filepath.Join(dir, "runs.log"))
		if errors.Is(err, os.ErrNotExist) {
			return 0
		} else if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(b), "\n")
	}
	// A minute to run, not 5 seconds: a test machine may be busy.
	return provider.CommandAuth{Command: "./print-token.sh", Cwd: dir, TimeoutMS: ms(60_000)}, runs
}

// clock is a clock a test moves by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

func (c *clock) Add(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.now = c.now.Add(d) }

func token(t *testing.T, c *provider.CommandToken) string {
	t.Helper()
	tok, err := c.Token(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// TestCommandTokenKept: the command runs when a token is first wanted,
// and its token is kept for the refresh interval; then it runs again.
// Lesson 27.
func TestCommandTokenKept(t *testing.T) {
	a, runs := printToken(t, "")
	a.RefreshIntervalMS = ms(60_000)
	clk := &clock{now: time.Unix(1_700_000_000, 0)}
	c := provider.NewCommandToken(a)
	c.Now = clk.Now
	if runs() != 0 {
		t.Fatal("the command ran before a token was wanted")
	}
	for range 3 {
		if tok := token(t, c); tok != "test-token-1" {
			t.Fatalf("token %q", tok)
		}
	}
	clk.Add(59 * time.Second)
	if tok := token(t, c); tok != "test-token-1" || runs() != 1 {
		t.Fatalf("at 59s: %q, %d runs", tok, runs())
	}
	clk.Add(time.Second)
	if tok := token(t, c); tok != "test-token-2" || runs() != 2 {
		t.Fatalf("at 60s: %q, %d runs", tok, runs())
	}
}

// TestCommandTokenUntil401: with refresh_interval_ms = 0, a token is kept
// however old, until the server says no to it. Lesson 27.
func TestCommandTokenUntil401(t *testing.T) {
	a, runs := printToken(t, "")
	a.RefreshIntervalMS = ms(0)
	clk := &clock{now: time.Unix(1_700_000_000, 0)}
	c := provider.NewCommandToken(a)
	c.Now = clk.Now
	token(t, c)
	clk.Add(24 * time.Hour)
	if tok := token(t, c); tok != "test-token-1" || runs() != 1 {
		t.Fatalf("a day later: %q, %d runs", tok, runs())
	}
	tok, err := c.Refresh(context.Background(), "test-token-1")
	if err != nil || tok != "test-token-2" || token(t, c) != "test-token-2" {
		t.Fatalf("after a 401: %q, %v", tok, err)
	}
}

// TestCommandTokenRefreshOnce: the requests the server said no to all at
// once, with the same token, get one new token: the first to ask runs the
// command, the others find a token other than the one rejected, and take
// it. Were each to run the command, a gateway that gives out one token at
// a time would revoke the token one got for the next. Lesson 27.
func TestCommandTokenRefreshOnce(t *testing.T) {
	a, runs := printToken(t, "sleep 0.2")
	c := provider.NewCommandToken(a)
	rejected := token(t, c)
	var wg sync.WaitGroup
	got := make([]string, 8)
	for i := range got {
		wg.Go(func() {
			tok, err := c.Refresh(context.Background(), rejected)
			if err != nil {
				t.Error(err)
			}
			got[i] = tok
		})
	}
	wg.Wait()
	if n := runs(); n != 2 {
		t.Errorf("%d runs, want 2: the first token, then one new", n)
	}
	for _, tok := range got {
		if tok != "test-token-2" {
			t.Errorf("tokens %q, want test-token-2 for all", got)
			break
		}
	}
}

// TestCommandTokenOneRun: the requests that want a token at once, and find
// none, wait for one run of the command, and share its token. Lesson 27.
func TestCommandTokenOneRun(t *testing.T) {
	a, runs := printToken(t, "sleep 0.2")
	c := provider.NewCommandToken(a)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if tok, err := c.Token(context.Background()); err != nil || tok != "test-token-1" {
				t.Errorf("%q, %v", tok, err)
			}
		})
	}
	wg.Wait()
	if n := runs(); n != 1 {
		t.Errorf("%d runs, want 1", n)
	}
}

// TestCommandTokenGiveUp: a request that stops while another runs the
// command does not wait for it. Lesson 27.
func TestCommandTokenGiveUp(t *testing.T) {
	a, _ := printToken(t, "sleep 1")
	c := provider.NewCommandToken(a)
	first := make(chan struct{})
	go func() {
		defer close(first)
		_, _ = c.Token(context.Background())
	}()
	defer func() { <-first }()         // let it end before its folder goes
	time.Sleep(100 * time.Millisecond) // the first is running the command
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := c.Token(ctx); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 500*time.Millisecond {
		t.Errorf("%v after %v, want to give up at once", err, time.Since(start))
	}
}

// TestRunAuthCommandNoCwd: with no Cwd the command runs from the working
// directory, and ./ stays on its path: not a bare name to look up in
// $PATH. Lesson 27.
func TestRunAuthCommandNoCwd(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "print-token.sh"), []byte("#!/bin/sh\necho test-token-1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	tok, err := provider.RunAuthCommand(context.Background(), provider.CommandAuth{Command: "./print-token.sh", TimeoutMS: ms(60_000)})
	if tok != "test-token-1" || err != nil {
		t.Errorf("%q, %v", tok, err)
	}
}

// TestRunAuthCommandStopped: a request that runs out of time while the
// command runs gets its own error, not the command's timeout. Lesson 27.
func TestRunAuthCommandStopped(t *testing.T) {
	a, _ := printToken(t, "sleep 5")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := provider.RunAuthCommand(ctx, a); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%v, want the request's own deadline", err)
	}
}

// TestRunAuthCommand: what the command must do, and what is said when it
// does not, in Codex's words; a failed run keeps no token, so the next
// request runs it again. Lesson 27.
func TestRunAuthCommand(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) provider.CommandAuth {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return provider.CommandAuth{Command: "./" + name, Cwd: dir, TimeoutMS: ms(60_000)}
	}
	slow := write("slow.sh", "sleep 5")
	slow.TimeoutMS = ms(200)
	for _, tc := range []struct {
		name  string
		auth  provider.CommandAuth
		token string
		err   string
	}{
		{"trimmed", write("ok.sh", "printf '  test-token-1\\n\\n'"), "test-token-1", ""},
		{"bare name", provider.CommandAuth{Command: "echo", Args: []string{"test-token-2"}, TimeoutMS: ms(60_000)}, "test-token-2", ""},
		{"absolute", provider.CommandAuth{Command: filepath.Join(dir, "ok.sh"), TimeoutMS: ms(60_000)}, "test-token-1", ""},
		{"fails", write("fail.sh", "echo 'not signed in: run gw-login' >&2; exit 3"), "",
			"provider auth command `./fail.sh` exited with exit status 3: not signed in: run gw-login"},
		{"empty", write("empty.sh", "echo"), "", "provider auth command `./empty.sh` produced an empty token"},
		{"two lines", write("two.sh", "echo test-token-1; echo test-token-2"), "",
			"provider auth command `./two.sh` printed more than one line: a token is all it may print"},
		{"not UTF-8", write("bytes.sh", "printf '\\377'"), "", "provider auth command `./bytes.sh` wrote non-UTF-8 data to stdout"},
		{"not found", provider.CommandAuth{Command: "./missing.sh", Cwd: dir}, "", "provider auth command `./missing.sh` failed to start: "},
		{"timeout", slow, "", "provider auth command `./slow.sh` timed out after 200 ms"},
	} {
		start := time.Now()
		tok, err := provider.RunAuthCommand(context.Background(), tc.auth)
		if tok != tc.token || (err == nil) != (tc.err == "") || err != nil && !strings.HasPrefix(err.Error(), tc.err) {
			t.Errorf("%s: %q, %v; want %q, %q", tc.name, tok, err, tc.token, tc.err)
		}
		if d := time.Since(start); d > 10*time.Second {
			t.Errorf("%s: took %v", tc.name, d)
		}
	}

	a, runs := printToken(t, "[ -f fail ] && exit 1")
	if err := os.WriteFile(filepath.Join(a.Cwd, "fail"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	c := provider.NewCommandToken(a)
	if _, err := c.Token(context.Background()); err == nil {
		t.Fatal("no error from a command that failed")
	}
	if err := os.Remove(filepath.Join(a.Cwd, "fail")); err != nil {
		t.Fatal(err)
	}
	if tok := token(t, c); tok != "test-token-1" || runs() != 1 {
		t.Errorf("after a failed run: %q, %d runs", tok, runs())
	}
}

// TestCheckAuth: an auth command takes the place of a key, so a provider
// with one may not have a key besides; the command is not blank, it has
// time to run, and a token is not kept for less than no time. Codex's
// words. Lesson 27.
func TestCheckAuth(t *testing.T) {
	gw := func(change func(*provider.Info)) map[string]provider.Info {
		p := provider.Info{Name: "Gateway", BaseURL: "https://gw.example/v1",
			Auth: &provider.CommandAuth{Command: "./print-token.sh"}}
		change(&p)
		return map[string]provider.Info{"gw": p}
	}
	if _, err := provider.Merge(provider.BuiltIn(""), gw(func(*provider.Info) {})); err != nil {
		t.Fatalf("auth alone: %v", err)
	}
	for _, tc := range []struct {
		change func(*provider.Info)
		want   string
	}{
		{func(p *provider.Info) { p.EnvKey = "GW_KEY" },
			"model_providers.gw: provider auth cannot be combined with env_key"},
		{func(p *provider.Info) {
			p.EnvKey, p.ExperimentalBearerToken, p.RequiresOpenAIAuth = "GW_KEY", "test-token-1", true
		}, "model_providers.gw: provider auth cannot be combined with env_key, experimental_bearer_token, requires_openai_auth"},
		{func(p *provider.Info) { p.Auth.Command = "  " }, "model_providers.gw: provider auth.command must not be empty"},
		{func(p *provider.Info) { p.Auth.TimeoutMS = ms(0) }, "model_providers.gw: auth.timeout_ms = 0: it must be more than 0"},
		{func(p *provider.Info) { p.Auth.RefreshIntervalMS = ms(-1) },
			"model_providers.gw: auth.refresh_interval_ms = -1: it must not be negative; 0 fetches a new token only after a 401"},
	} {
		if _, err := provider.Merge(provider.BuiltIn(""), gw(tc.change)); err == nil || err.Error() != tc.want {
			t.Errorf("got %v, want %s", err, tc.want)
		}
	}
	if _, err := provider.Merge(provider.BuiltIn(""), gw(func(p *provider.Info) { p.Auth.RefreshIntervalMS = ms(0) })); err != nil {
		t.Errorf("refresh_interval_ms = 0: %v", err)
	}
}

// TestAuthDefaults: Codex's defaults, 5 seconds to run and a token kept 5
// minutes. Lesson 27.
func TestAuthDefaults(t *testing.T) {
	var a provider.CommandAuth
	if a.Timeout() != 5*time.Second || a.RefreshInterval() != 5*time.Minute {
		t.Errorf("defaults: %v, %v", a.Timeout(), a.RefreshInterval())
	}
	a = provider.CommandAuth{TimeoutMS: ms(30_000), RefreshIntervalMS: ms(0)}
	if a.Timeout() != 30*time.Second || a.RefreshInterval() != 0 {
		t.Errorf("set: %v, %v", a.Timeout(), a.RefreshInterval())
	}
}

// TestClientCommandAuth: a client made from a provider with an auth
// command sends the command's token; the server says no to the first,
// and the request goes again with the next; the next request keeps it.
// Lesson 27.
func TestClientCommandAuth(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("one"), modeltest.Answer("two"))
	s.Accept(func(tok string) bool { return tok == "test-token-2" })
	a, runs := printToken(t, "")
	p := provider.Info{Name: "Gateway", BaseURL: s.URL(), Auth: &a}
	c, err := p.Client(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if runs() != 0 {
		t.Fatal("the command ran before a request went")
	}
	for range 2 {
		st, err := c.Stream(context.Background(), codexapi.ResponsesRequest{Model: "m",
			Input: []codexapi.Item{codexapi.UserMessage("hi")}})
		if err != nil {
			t.Fatal(err)
		}
		for {
			if _, err := st.Recv(); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatal(err)
			}
		}
	}
	var sent []string
	for _, r := range s.Requests() {
		sent = append(sent, r.Header.Get("Authorization"))
	}
	if strings.Join(sent, ", ") != "Bearer test-token-1, Bearer test-token-2, Bearer test-token-2" || runs() != 2 {
		t.Errorf("sent %v, %d runs", sent, runs())
	}
}
