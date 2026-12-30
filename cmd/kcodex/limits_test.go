package main

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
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
