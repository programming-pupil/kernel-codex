//go:build darwin || linux

package pluginhost

import (
	"strings"
	"testing"
	"time"
)

// shell is a plugin written in sh, that answers with what it does at DO.
func shell(name, do string) Plugin {
	return Plugin{Name: name, Command: "/bin/sh", Args: []string{"-c", strings.Replace(`
echo '{"type":"ready","protocol":1}'
while read -r ask; do
	id=${ask#*'"id":'}; id=${id%%,*}
	DO
	echo '{"type":"line","id":'$id',"text":"'"$text"'"}'
done`, "DO", do, 1)}}
}

// patient are limits for tests that start real programs, on a machine that
// may have a lot else to do: what is to come in time is not what they test.
var patient = Limits{Start: time.Minute, Answer: time.Minute, Grace: time.Minute, Memory: 1 << 40, Starts: 3, Per: time.Hour}

func TestProgram(t *testing.T) {
	s := &screen{}
	h := newHost([]Plugin{shell("counts", `n=$((n+1)); text="asked $n times"`)}, patient, open, s.show)
	for range 3 {
		h.Update(State{})
		if h.Settle(time.Minute) != nil {
			t.Fatal("no answer")
		}
	}
	h.Close()
	if want := "counts: asked 1 times\ncounts: asked 2 times\ncounts: asked 3 times"; s.String() != want {
		t.Errorf("shown:\n%s\nwant:\n%s", s, want)
	}
}

func TestNoProgram(t *testing.T) {
	s := &screen{}
	h := newHost([]Plugin{{Name: "none", Command: "/no/such/program"}}, patient, open, s.show)
	h.Update(State{})
	h.Settle(time.Minute)
	h.Close()
	if !strings.HasPrefix(s.String(), "none: ! it cannot be started: ") {
		t.Errorf("shown: %s", s)
	}
}
