package main

import (
	"bytes"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 88: kcodex debug tokens.

func debugTokens(t *testing.T, want int, args ...string) (stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	if code := run(append([]string{"debug", "tokens"}, args...), &out, &errs); code != want {
		t.Fatalf("debug tokens %q: exit code = %d, stderr: %s", args, code, errs.String())
	}
	return out.String(), errs.String()
}

// tokenRows are the lines of its table, a number for each column that has one.
func tokenRows(t *testing.T, out string) [][]float64 {
	t.Helper()
	var rows [][]float64
	for line := range strings.Lines(out) {
		if !regexp.MustCompile(`^ +\d+  +\d+  `).MatchString(line) {
			continue
		}
		var row []float64
		for _, f := range regexp.MustCompile(`[+-]?[\d,]+(\.\d+)?%?|-`).FindAllString(line, -1) {
			n, err := strconv.ParseFloat(strings.TrimSuffix(strings.ReplaceAll(f, ",", ""), "%"), 64)
			if err != nil {
				n = -1 // "-": not counted
			}
			row = append(row, n)
		}
		rows = append(rows, row)
	}
	return rows
}

// TestDebugTokens: each request with what it was said to have before it went,
// what the server counted, and how far off the two guesses were.
func TestDebugTokens(t *testing.T) {
	cut := modeltest.Reply{Events: []codexapi.Event{codexapi.Created{ResponseID: "resp_1"}}}
	srv := apitest.New(t,
		billed(modeltest.Calls(modeltest.Call("c1", "read_file", `{"path":"go.mod"}`)), 2000, 0, 0, 30),
		cut,
		billed(modeltest.Answer("1.26。"), 2100, 0, 0, 5),
		billed(modeltest.Answer("谢谢。"), 2200, 0, 0, 4))
	configHome(t, "include_environment_context = false\nmodel = \"gpt-6-luna\"\nopenai_base_url = \""+srv.URL()+"\"\n", "")
	t.Setenv("OPENAI_API_KEY", "test")
	workDir(t)
	out, _ := debugTokens(t, 0, "go 是哪一版？", "/model gpt-6.2-sol", "谢谢")
	rows := tokenRows(t, out)
	// Of each: request, turn, counted, estimated, said, it had, off, all, off.
	if len(rows) != 4 || len(rows[0]) != 9 || len(rows[1]) != 7 {
		t.Fatalf("it prints\n%s", out)
	}
	for i, want := range [][3]float64{{1, 0, 2000}, {1, 2030, -1}, {1, 2030, 2100}, {2, 2105, 2200}} {
		r := rows[i]
		if r[0] != float64(i+1) || r[1] != want[0] || r[2] != want[1] || r[5] != want[2] || r[4] != r[2]+r[3] {
			t.Errorf("request %d: %v, want turn, counted and had %v", i+1, r, want)
		}
		// In percent of what the request had, not of what it and its reply did.
		if r[5] > 0 && (math.Abs(r[6]-100*(r[4]-r[5])/r[5]) > 0.06 || math.Abs(r[8]-100*(r[7]-r[5])/r[5]) > 0.06) {
			t.Errorf("request %d: %v: off by something else", i+1, r)
		}
	}
	if first := rows[0]; first[4] != first[7] || first[6] != first[8] {
		t.Errorf("of the first request all is guessed at, both ways: %v", first)
	}
	// The history as the model has it, whoever is asked: the rules it was
	// given first are in the count, and not said to be new.
	if n := rows[2][3]; n == 0 || n > 100 {
		t.Errorf("a file of a few lines is said to be %v tokens", n)
	}
	// The window is the other model's by now.
	if want := "2,204 of 475,000 tokens used, 99% left\n"; !strings.HasSuffix(out, want) || !strings.Contains(out, "\nmodel=gpt-6.2-sol\n") {
		t.Errorf("it prints\n%swant at the end %q", out, want)
	}
	// Up to the line there is less room than the window has: 90 % of 500,000. Lesson 106.
	if want := fmt.Sprintf("\nas the last request went, about %s more went in before the conversation is made short\n", thousands(450_000-int(rows[3][4]))); !strings.Contains(out, want) {
		t.Errorf("it prints\n%swant %q", out, want)
	}
}

// TestDebugTokensGoesIn: if nothing makes room, it counts down to the end of the window, and
// says so; and that it is not known, of a model whose window nobody knows. Lesson 106.
func TestDebugTokensGoesIn(t *testing.T) {
	srv := apitest.New(t, billed(modeltest.Answer("好。"), 2000, 0, 0, 5))
	configHome(t, "include_environment_context = false\nmodel = \"gpt-6-luna\"\nopenai_base_url = \""+srv.URL()+"\"\n[features]\nauto_compaction = false\n", "")
	t.Setenv("OPENAI_API_KEY", "test")
	workDir(t)
	out, _ := debugTokens(t, 0, "一")
	if want := fmt.Sprintf("about %s more went in; nothing makes room then\n", thousands(258_400-int(tokenRows(t, out)[0][4]))); !strings.Contains(out, want) {
		t.Errorf("it prints\n%swant %q", out, want)
	}
	var b strings.Builder
	(&tokenPrinter{w: &b, n: 1}).goesIn()
	if b.String() != "how much more goes in is not known\n" {
		t.Errorf("of a window nobody knows it prints %q", b.String())
	}
}

// TestDebugTokensNoCount: nothing is sent, or nothing comes back: what each
// request is said to have is there all the same.
func TestDebugTokensNoCount(t *testing.T) {
	configHome(t, "include_environment_context = false\nmodel = \"gpt-6-luna\"\nopenai_base_url = \"http://127.0.0.1:1/v1\"\nrequest_max_retries = 0\nstream_max_retries = 0\n", "")
	workDir(t)
	out, _ := debugTokens(t, 0, "-dry", "一", "二")
	rows := tokenRows(t, out)
	if len(rows) != 2 || rows[0][5] != -1 || rows[1][2] != 0 || rows[1][3] <= rows[0][3] || !strings.HasSuffix(out, "\n2 requests, none counted\n") {
		t.Errorf("-dry prints\n%s", out)
	}
	t.Setenv("OPENAI_API_KEY", "test")
	srv := apitest.New(t, modeltest.Reply{Err: &codexapi.APIError{StatusCode: 400, Message: "no"}})
	out, errs := debugTokens(t, 1, "-c", `openai_base_url="`+srv.URL()+`"`, "一")
	if rows := tokenRows(t, out); len(rows) != 1 || rows[0][5] != -1 || errs == "" {
		t.Errorf("a request refused prints\n%s%s", out, errs)
	}
}

// TestDebugTokensUsage: no prompt, and a command of yours, are refused.
func TestDebugTokensUsage(t *testing.T) {
	configHome(t, "", "")
	workDir(t)
	if _, errs := debugTokens(t, 2); errs != debugTokensUsage {
		t.Errorf("without a prompt: %s", errs)
	}
	if _, errs := debugTokens(t, 2, "!ls"); !strings.Contains(errs, `"!ls": a command of yours`) {
		t.Errorf("a command: %s", errs)
	}
}

// TestBlocksTokens: -blocks says of each item about how many tokens it has,
// and of all of them.
func TestBlocksTokens(t *testing.T) {
	configHome(t, "include_environment_context = false\ninclude_permissions_instructions = false\n", "")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "prompt-input", "-blocks", "你好"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	var ns []int
	for _, m := range regexp.MustCompile(`(?m) bytes +~([\d,]+) tokens$`).FindAllStringSubmatch(stdout.String(), -1) {
		n, _ := strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
		ns = append(ns, n)
	}
	if len(ns) != 4 || ns[0] != ns[1]+ns[2]+ns[3] || ns[3] < 8 || ns[3] > 14 {
		t.Errorf("%v of\n%s", ns, stdout.String())
	}
}
