package main

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/provider"
	"github.com/programming-pupil/kernel-codex/quota"
)

// fiveHours are the headers of a server that has used percent of five hours
// that have one to go.
func fiveHours(percent float64) http.Header {
	return http.Header{"x-codex-primary-used-percent": {strconv.FormatFloat(percent, 'f', -1, 64)}, "x-codex-primary-window-minutes": {"300"},
		"x-codex-primary-reset-at": {strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)}}
}

// wire are the two ways a provider may be asked: %s is where.
var wire = []struct{ name, config string }{
	{"HTTP", "openai_base_url = \"%s\"\n"},
	{"WebSocket", wsProvider},
}

// TestExecLimitLow: exec says it when a limit is nearly used up, as the reply
// that tells comes in, once; and nothing while there is plenty.
func TestExecLimitLow(t *testing.T) {
	for _, w := range wire {
		t.Run(w.name, func(t *testing.T) {
			srv := apitest.New(t, modeltest.Calls(modeltest.Call("c1", "read_file", `{"path":"go.mod"}`)),
				modeltest.Calls(modeltest.Call("c2", "read_file", `{"path":"go.mod"}`)), modeltest.Answer("1.26。"))
			srv.SayLimits(func() http.Header { // nothing much, then 91%, then 92%
				return fiveHours([]float64{40, 40, 91, 92}[min(3, len(srv.Prompts()))])
			})
			code, _, stderr := execTo(t, fmt.Sprintf(w.config, srv.URL()), map[string]string{"OPENAI_API_KEY": "test"})
			if code != 0 {
				t.Fatalf("exit code %d: %s", code, stderr)
			}
			// An hour from now may be tomorrow, and then it says the day too; or next year.
			said := regexp.MustCompile(`(?m)^warning: 5h limit: 9% left; resets at \d\d:\d\d( on \d{1,2} \w{3}( \d{4})?)?, in (59 minutes|1h00m)$`)
			if n := len(said.FindAllString(stderr, -1)); n != 1 || strings.Count(stderr, "5h limit") != 1 {
				t.Errorf("said it %d times, want once:\n%s", n, stderr)
			}
		})
	}
}

// TestExecRefused: exec says what a refusal for a limit means, whichever way
// it comes, and nothing of the kind for another error. The server is not
// OpenAI, and nobody is sent to OpenAI's pages. What it says goes to the
// terminal without the parts a terminal would obey.
func TestExecRefused(t *testing.T) {
	for _, w := range wire {
		for _, c := range []struct {
			name  string
			reply modeltest.Reply
			want  string
		}{
			{"no balance", modeltest.Fail(&codexapi.APIError{StatusCode: 429, Type: "insufficient_quota", Code: "credit_balance_exhausted", Message: "No \x1b[2Jcredits."}),
				"ERROR: request 1: HTTP 429 credit_balance_exhausted: No [2Jcredits.\nThe balance this request is paid from is used up. Waiting does not help.\nSee your account at %s.\n"},
			{"no balance, inside the stream", modeltest.Reply{End: &codexapi.StreamError{Event: "response.failed", Code: "credit_balance_exhausted", Message: "No credits."}},
				"The balance this request is paid from is used up. Waiting does not help.\nSee your account at %s.\n"},
			{"another error", modeltest.Fail(&codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Message: "No."}),
				"ERROR: request 1: HTTP 400 invalid_request_error: No.\n"},
		} {
			t.Run(w.name+", "+c.name, func(t *testing.T) {
				srv := apitest.New(t, c.reply)
				name := strings.TrimSuffix(strings.TrimPrefix(srv.URL(), "http://"), "/v1")
				if w.name == "WebSocket" {
					name = "WS"
				}
				code, _, stderr := execTo(t, fmt.Sprintf(w.config, srv.URL()), map[string]string{"OPENAI_API_KEY": "test"})
				if want := strings.Replace(c.want, "%s", name, 1); code != 1 || !strings.Contains(stderr, want) {
					t.Errorf("exit %d, no %q in:\n%s", code, want, stderr)
				}
				if n := strings.Count(stderr, "Waiting"); n != strings.Count(c.want, "Waiting") {
					t.Errorf("%d times Waiting:\n%s", n, stderr)
				}
			})
		}
	}
}

func TestPlaceOf(t *testing.T) {
	for _, c := range []struct {
		id, name, base string
		want           quota.Place
	}{
		{"openai", "OpenAI", "", quota.Place{Name: "OpenAI", OpenAI: true}},
		{"mine", "Mine", "https://api.openai.com/v1", quota.Place{Name: "OpenAI", OpenAI: true}},
		{"openai", "OpenAI", "https://llm.corp.test/v1", quota.Place{Name: "llm.corp.test"}},
		{"openai", "OpenAI", "https://api.openai.com.evil.test/v1", quota.Place{Name: "api.openai.com.evil.test"}},
		{"router", "Router", "https://router.test/v1", quota.Place{Name: "Router"}},
	} {
		if got := placeOf(c.id, provider.Info{Name: c.name, BaseURL: c.base}); got != c.want {
			t.Errorf("%s at %q: %+v", c.id, c.base, got)
		}
	}
}

// limitsOf runs kcodex limits as execTo ran exec, in the same home.
func limitsOf(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(append([]string{"limits"}, args...), &out, &errOut)
	return code, out.String(), errOut.String()
}

// TestLimits: exec is gone, and kcodex limits knows what it heard; a second
// exec does not tell the user again; another key's limits are its own; and
// neither asks the server for anything.
func TestLimits(t *testing.T) {
	for _, w := range wire {
		t.Run(w.name, func(t *testing.T) {
			srv := apitest.New(t, modeltest.Answer("好。"), modeltest.Answer("好。"))
			srv.SayLimits(func() http.Header { return fiveHours(91) })
			code, _, stderr := execTo(t, fmt.Sprintf(w.config, srv.URL()), map[string]string{"OPENAI_API_KEY": "test-key-1"})
			if code != 0 || strings.Count(stderr, "5h limit: 9% left") != 1 {
				t.Fatalf("exec: exit %d: %s", code, stderr)
			}
			var out, errOut bytes.Buffer
			if code := run([]string{"exec", "再说"}, &out, &errOut); code != 0 || strings.Contains(errOut.String(), "5h limit") {
				t.Errorf("exec again: exit %d: %s", code, errOut.String())
			}
			asked := len(srv.Requests())
			code, stdout, stderr := limitsOf(t)
			want := regexp.MustCompile(`^\S+, last heard (just now|\d+ seconds? ago)\n  5h limit  9% left; resets at \d\d:\d\d.*, in (59 minutes|1h)\n$`)
			if code != 0 || !want.MatchString(stdout) {
				t.Errorf("limits: exit %d: %s%s", code, stdout, stderr)
			}
			if w.name == "HTTP" { // the WebSocket provider of the test has no key
				t.Setenv("OPENAI_API_KEY", "test-key-2")
				if _, stdout, _ := limitsOf(t); !strings.HasSuffix(stdout, " has not said yet what is left.\n") {
					t.Errorf("another key: %s", stdout)
				}
			}
			if n := len(srv.Requests()); n != asked {
				t.Errorf("limits sent %d requests", n-asked)
			}
			b, err := os.ReadFile(filepath.Join(os.Getenv("KCODEX_HOME"), quota.File))
			if err != nil || bytes.Contains(b, []byte("test-key")) {
				t.Errorf("%v: %s", err, b)
			}
		})
	}
}

// TestLimitsOfAKey: with a key for OpenAI itself there is nothing to show, and
// the command says why, and where to look; without a key, there is no account.
func TestLimitsOfAKey(t *testing.T) {
	configHome(t, "", "")
	t.Setenv("OPENAI_API_KEY", "test-key-1")
	code, stdout, stderr := limitsOf(t)
	for _, want := range []string{"OpenAI has not said yet what is left.\n", "not over a\nWebSocket", quota.BalancePage, quota.LimitsPage} {
		if code != 0 || !strings.Contains(stdout, want) {
			t.Errorf("exit %d, no %q: %s%s", code, want, stdout, stderr)
		}
	}
	t.Setenv("OPENAI_API_KEY", "")
	if code, stdout, stderr := limitsOf(t); code != 1 || stdout != "" || stderr != "kcodex: OPENAI_API_KEY is not set\n" {
		t.Errorf("without a key: exit %d: %s%s", code, stdout, stderr)
	}
	if code, _, _ := limitsOf(t, "now"); code != 2 {
		t.Errorf("an argument too many: exit %d", code)
	}
}

// TestPrintLimits: old numbers and new ones, side by side.
func TestPrintLimits(t *testing.T) {
	now := time.Date(2027, 3, 10, 12, 0, 0, 0, time.UTC)
	at := func(ago time.Duration) quota.Span { return quota.Span{Asked: now.Add(-ago), Got: now.Add(-ago)} }
	var out strings.Builder
	printLimits(&out, quota.Place{Name: "OpenAI", OpenAI: true}, []quota.Group{
		{ID: "codex", Plan: "plus", Primary: &quota.Window{Used: 73, Minutes: 300, Resets: now.Add(-20 * time.Minute), Span: at(2 * time.Hour)},
			Secondary: &quota.Window{Used: 39, Minutes: 10080, Resets: now.Add(75 * time.Hour), Span: at(2 * time.Hour)}},
		{ID: "codex_other", Name: "Other models", Primary: &quota.Window{Used: 5, Minutes: 300, Resets: now.Add(time.Hour), Span: at(3 * time.Minute)}},
	}, now)
	want := `OpenAI, plan plus, last heard 3 minutes ago
  5h limit                  started over at 11:40, 20 minutes ago; nothing said of it since
  weekly limit              61% left at 10:00, 2h ago, maybe less by now; resets at 15:00 on 13 Mar, in 3 days
  5h limit of Other models  95% left; resets at 13:00, in 1h
`
	if out.String() != want {
		t.Errorf("got\n%s\nwant\n%s", out.String(), want)
	}
}
