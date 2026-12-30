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
			said := regexp.MustCompile(`(?m)^warning: 5h limit: 9% left; resets at \d\d:\d\d, in (59 minutes|1h00m)$`)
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

// TestExecLimitsKept: exec is gone, and the next one goes on from what it
// heard: it does not tell the user again. No key is in the file.
func TestExecLimitsKept(t *testing.T) {
	srv := apitest.New(t, modeltest.Answer("好。"), modeltest.Answer("好。"))
	srv.SayLimits(func() http.Header { return fiveHours(91) })
	code, _, stderr := execTo(t, fmt.Sprintf(wire[0].config, srv.URL()), map[string]string{"OPENAI_API_KEY": "test-key-1"})
	if code != 0 || strings.Count(stderr, "5h limit: 9% left") != 1 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"exec", "再说"}, &out, &errOut); code != 0 || strings.Contains(errOut.String(), "5h limit") {
		t.Errorf("again: exit %d: %s", code, errOut.String())
	}
	b, err := os.ReadFile(filepath.Join(os.Getenv("KCODEX_HOME"), quota.File))
	if err != nil || !bytes.Contains(b, []byte(`"used_percent": 91`)) || bytes.Contains(b, []byte("test-key")) {
		t.Errorf("%v: %s", err, b)
	}
}
