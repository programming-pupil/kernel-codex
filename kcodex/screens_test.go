//go:build unix

package kcodex_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// doors is a program that fills the screen: a menu of two, the first chosen, which any
// key leaves with what was typed.
const doors = `stty raw -echo
printf 'till setup\r\n\033[?1049h\033[H\033[2J\033[?25lWhich door? (%s)\033[3;3H\033[7m north \033[m\033[4;3H south ' "$TERM"
key=$(dd bs=1 count=1 2>/dev/null)
printf '\033[?25h\033[?1049ldoor: %s\r\n' "$key"`

// TestWhatOfAScreen goes through what can start a program that fills the screen, and what
// can type at it: the model reads the screen, a script what was written, and with the
// feature off the model reads that too.
func TestWhatOfAScreen(t *testing.T) {
	const (
		page = "till setup\r\n\n[kcodex: this program fills the screen, 24 rows of 80 columns. What is on it now%s:]\n" +
			"Which door? (xterm-256color)\n\n  ⟦north⟧\n   south\n[kcodex: What is between ⟦ and ⟧ is highlighted.]"
		drawn = "till setup\r\n\x1b[?1049h\x1b[H\x1b[2J\x1b[?25lWhich door? (%s)\x1b[3;3H\x1b[7m north \x1b[m\x1b[4;3H south "
	)
	start, _ := json.Marshal(map[string]any{"cmd": doors, "tty": true, "yield_time_ms": 1500})
	const poll, key = `{"session_id":1000,"chars":"","yield_time_ms":5000}`, `{"session_id":1000,"chars":"s","yield_time_ms":10000}`
	script := func(source string) []codexapi.Item {
		return []codexapi.Item{modeltest.CustomCall("c1", "exec", source)}
	}
	for _, tt := range []struct {
		name  string
		calls []codexapi.Item
		want  []string // the end of each result
		off   []string // the same, with terminal_screens off and nothing washed
	}{
		{"exec_command", []codexapi.Item{modeltest.Call("c1", "exec_command", string(start))},
			[]string{fmt.Sprintf(page, "")}, []string{fmt.Sprintf(drawn, "dumb")}},
		{"write_stdin", []codexapi.Item{modeltest.Call("c1", "exec_command", string(start)), modeltest.Call("c2", "write_stdin", poll), modeltest.Call("c3", "write_stdin", key)},
			[]string{fmt.Sprintf(page, ""), strings.TrimPrefix(fmt.Sprintf(page, ", the same as before this call"), "till setup\r\n\n"), "Output:\ndoor: s\r\n"},
			[]string{fmt.Sprintf(drawn, "dumb"), "Output:\n", "Output:\n\x1b[?25h\x1b[?1049ldoor: s\r\n"}},
		{"a script", script("const r = await tools.exec_command(" + string(start) + "); text(JSON.stringify(r.output))"),
			[]string{jsonText(fmt.Sprintf(drawn, "xterm-256color"))}, []string{jsonText(fmt.Sprintf(drawn, "dumb"))}},
	} {
		for _, off := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, off %v", tt.name, off), func(t *testing.T) {
				o := kcodextest.Options{Layer: kcodextest.Layers[len(kcodextest.Layers)-1], Timeout: time.Minute,
					Config: kcodex.Config{ModelName: "gpt-6-luna", Features: map[string]bool{"terminal_screens": !off, "washed_outputs": !off},
						BypassApprovals: true, Tools: []kcodex.Tool{kcodex.ExecCommand(), kcodex.WriteStdin(), kcodex.CodeMode(), kcodex.CodeModeWait()}}}
				if tt.name == "a script" {
					o.Config.ToolMode = kcodex.ToolModeCodeMode
				}
				var replies []modeltest.Reply
				for _, c := range tt.calls {
					replies = append(replies, modeltest.Calls(c))
				}
				h := kcodextest.NewWith(t, o, append(replies, modeltest.Answer("好。"))...)
				if _, err := h.Run("看看"); err != nil {
					t.Fatal(err)
				}
				want := tt.want
				if off {
					want = tt.off
				}
				rs := results(h)
				if len(rs) != len(want) {
					t.Fatalf("%d results: %q", len(rs), rs)
				}
				for i, got := range rs {
					if !strings.HasSuffix(got, want[i]) {
						t.Errorf("%d. the model reads …%q\nwant %q", i, got[max(0, len(got)-len(want[i])-40):], want[i])
					}
				}
			})
		}
	}
}

// jsonText is s as JSON.stringify has it.
func jsonText(s string) string {
	b, _ := json.Marshal(s)
	return strings.ReplaceAll(string(b), `\u001b`, "\\u001b")
}
