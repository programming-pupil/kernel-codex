package modeltest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// Lesson 17: a test that checks a field or two of a request sees only
// what its author thought of. A snapshot shows all of it, as text: every
// request the model got, item by item, kept in a file next to the test.
// When a change moves an item, adds one or drops one, the test fails with
// the difference, and the reviewer reads it in the diff of the snapshot
// file. Codex renders its requests the same way (context_snapshot.rs in
// core/tests/common) and keeps them with insta.

// UpdateSnapshots names the environment variable that makes MatchSnapshot
// write the snapshot instead of checking it: the change was meant. An
// environment variable, not a -update flag: `go test ./... -update` stops
// at the first package that defines no such flag. Codex's insta reads
// INSTA_UPDATE the same way.
const UpdateSnapshots = "KCODEX_UPDATE_SNAPSHOTS"

// snapshotWidth is how much of a line a snapshot keeps, as Codex's
// (MAX_SNAPSHOT_LINE_CHARS).
const snapshotWidth = 160

// Snapshot renders prompts as text, one item a line, numbered from 00. A
// request that carries the one before it, settings and all, shows only
// the items it adds; one that does not starts a new window and shows all
// of its items. What changes from run to run is left out (the ids of
// items, encrypted reasoning) or numbered in order of first sight (call
// ids, as <CALL 1>), so the same conversation renders the same text.
func Snapshot(prompts []model.Prompt) string {
	var b strings.Builder
	calls := map[string]int{}
	var prev *model.Prompt
	window := 0
	for n, p := range prompts {
		from := 0
		if prev != nil && sameSettings(*prev, p) && hasPrefix(p.Input, prev.Input) {
			from = len(prev.Input)
		} else {
			window++
			if n > 0 {
				b.WriteString("\n")
			}
			fmt.Fprintf(&b, "## window %d\n%s\n", window, settings(p))
		}
		fmt.Fprintf(&b, "-- request %d --\n", n+1)
		for i := from; i < len(p.Input); i++ {
			writeItem(&b, i, p.Input[i], calls)
		}
		prev = &prompts[n]
	}
	return b.String()
}

// MatchSnapshot checks Snapshot(prompts) against the file
// testdata/snapshots/name.snap of the test's package, and fails the test
// with the lines that differ. With KCODEX_UPDATE_SNAPSHOTS=1 it writes the
// file instead.
func MatchSnapshot(t testing.TB, name string, prompts []model.Prompt) {
	t.Helper()
	got := Snapshot(prompts)
	path := filepath.Join("testdata", "snapshots", name+".snap")
	if os.Getenv(UpdateSnapshots) != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("modeltest: no snapshot %s (%v); run with %s=1 to write it:\n%s", path, err, UpdateSnapshots, got)
	}
	if got != string(want) {
		t.Errorf("modeltest: %s differs (- snapshot, + now; %s=1 takes the new one):\n%s",
			path, UpdateSnapshots, diff(string(want), got))
	}
}

func settings(p model.Prompt) string {
	var names []string
	for _, tool := range p.Tools {
		names = append(names, tool.Name)
	}
	r := "-"
	if p.Reasoning != nil {
		var summary string
		if p.Reasoning.Summary != "" { // Lesson 24
			summary = "summary " + p.Reasoning.Summary
		}
		r = strings.Join(slices.DeleteFunc([]string{p.Reasoning.Effort, summary, p.Reasoning.Context},
			func(s string) bool { return s == "" }), ", ")
	}
	s := fmt.Sprintf("model %s · tools [%s] · reasoning %s", p.Model, strings.Join(names, ", "), r)
	if p.Text != nil && p.Text.Verbosity != "" {
		s += " · verbosity " + p.Text.Verbosity
	}
	if p.ServiceTier != "" {
		s += " · tier " + p.ServiceTier
	}
	if p.ResponsesLite { // Lesson 25
		s += " · responses lite"
	}
	return s
}

func sameSettings(a, b model.Prompt) bool { return settings(a) == settings(b) }

// hasPrefix says whether input starts with prev, as the model sees it.
func hasPrefix(input, prev []codexapi.Item) bool {
	if len(input) < len(prev) {
		return false
	}
	for i := range prev {
		if itemText(input[i], nil) != itemText(prev[i], nil) {
			return false
		}
	}
	return true
}

func writeItem(b *strings.Builder, i int, it codexapi.Item, calls map[string]int) {
	lines := strings.Split(itemText(it, calls), "\n")
	fmt.Fprintf(b, "%02d %s\n", i, clip(lines[0]))
	for _, l := range lines[1:] {
		fmt.Fprintf(b, "   | %s\n", clip(l))
	}
}

// itemText is one item as the snapshot shows it. calls numbers the call
// ids; nil leaves them as they are, for comparing.
func itemText(it codexapi.Item, calls map[string]int) string {
	call := it.CallID
	if calls != nil && call != "" {
		if _, ok := calls[call]; !ok {
			calls[call] = len(calls) + 1
		}
		call = fmt.Sprintf("<CALL %d>", calls[call])
	}
	switch it.Type {
	case "message":
		who := it.Role
		if it.Phase != "" {
			who += "/" + it.Phase
		}
		var text []string
		for _, c := range it.Content {
			if c.Type == "input_image" { // Lesson 60
				c.Text = "[image]"
			}
			text = append(text, c.Text)
		}
		return who + ": " + strings.Join(text, "")
	case "reasoning":
		var text []string
		for _, s := range it.Summary {
			text = append(text, s.Text)
		}
		out := "reasoning"
		if len(text) > 0 {
			out += ": " + strings.Join(text, " ")
		}
		if it.EncryptedContent != "" {
			out += " <ENCRYPTED>"
		}
		return out
	case "function_call":
		return fmt.Sprintf("function_call %s %s %s", call, it.Name, it.Arguments)
	case "custom_tool_call": // Lesson 56: the input on lines of its own, as it is
		return fmt.Sprintf("custom_tool_call %s %s:\n%s", call, it.Name, strings.TrimRight(it.Input, "\n"))
	case "tool_search_call": // Lesson 65
		return fmt.Sprintf("tool_search_call %s %s", call, it.Arguments)
	case "function_call_output", "custom_tool_call_output", "tool_search_output":
		return fmt.Sprintf("%s %s: %s", it.Type, call, strings.TrimRight(it.Result().String(), "\n"))
	case "additional_tools": // Lesson 25
		ns, err := it.Namespaces()
		if err != nil {
			return "additional_tools: " + string(it.Tools)
		}
		var groups []string
		for _, n := range ns {
			if n.Type == codexapi.ToolSearchTool { // Lesson 65: beside the namespaces, not one
				groups = append(groups, n.Name)
				continue
			}
			var names []string
			for _, tool := range n.Tools {
				names = append(names, tool.Name)
			}
			groups = append(groups, n.Name+" ["+strings.Join(names, ", ")+"]")
		}
		return "additional_tools: " + strings.Join(groups, " ")
	case "web_search_call": // Lesson 63
		return "web_search_call: " + websearch.Describe(it)
	}
	return it.Type
}

func clip(s string) string {
	if r := []rune(s); len(r) > snapshotWidth {
		return string(r[:snapshotWidth]) + "…"
	}
	return s
}

// diff shows how b differs from a: lines only in a with "-", lines only
// in b with "+", and two lines of context around them; the rest is cut
// to "…". It walks the longest common subsequence, which is enough for
// snapshots of a few hundred lines.
func diff(a, b string) string {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	lcs := make([][]int, len(x)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var lines []string
	for i, j := 0, 0; i < len(x) || j < len(y); {
		switch {
		case i < len(x) && j < len(y) && x[i] == y[j]:
			lines = append(lines, "  "+x[i])
			i, j = i+1, j+1
		case i < len(x) && (j == len(y) || lcs[i+1][j] >= lcs[i][j+1]):
			lines = append(lines, "- "+x[i])
			i++
		default:
			lines = append(lines, "+ "+y[j])
			j++
		}
	}
	const context = 2
	var out strings.Builder
	cut := false
	for i, l := range lines {
		near := false
		for k := max(0, i-context); k <= min(len(lines)-1, i+context); k++ {
			if lines[k][0] != ' ' {
				near = true
			}
		}
		if near {
			out.WriteString(l + "\n")
			cut = false
		} else if !cut {
			out.WriteString("  …\n")
			cut = true
		}
	}
	return out.String()
}
