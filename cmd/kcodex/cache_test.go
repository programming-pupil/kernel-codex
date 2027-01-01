package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 77: kcodex debug cache.

// debugCache runs it, and is what it prints.
func debugCache(t *testing.T, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := run(append([]string{"debug", "cache"}, args...), &stdout, &stderr); code != 0 {
		t.Fatalf("debug cache %q: exit code = %d, stderr: %s", args, code, stderr.String())
	}
	return stdout.String()
}

// billed is r with what the server billed for it.
func billed(r modeltest.Reply, input, read, written, output int) modeltest.Reply {
	return r.Completing(func(c *codexapi.Completed) {
		c.Usage = &codexapi.Usage{InputTokens: input, OutputTokens: output, TotalTokens: input + output}
		c.Usage.InputTokensDetails.CachedTokens, c.Usage.InputTokensDetails.CacheWriteTokens = read, written
	})
}

// TestDebugCache: a session whose second turn thinks harder, whose third is
// another model's: each request, what the server read of it, what it is
// billed as, and what broke it off from the one before it.
func TestDebugCache(t *testing.T) {
	cut := modeltest.Reply{Events: []codexapi.Event{codexapi.Created{ResponseID: "resp_1"}}}
	srv := apitest.New(t,
		billed(modeltest.Calls(modeltest.Call("c1", "read_file", `{"path":"go.mod"}`), modeltest.Call("c2", "read_file", `{"path":"go.mod"}`)), 2000, 0, 1997, 30),
		cut,
		billed(modeltest.Answer("1.26。"), 2100, 1997, 100, 5),
		billed(modeltest.Answer("好。"), 2150, 0, 2147, 1200),
		billed(modeltest.Answer("谢谢。"), 2200, 0, 2197, 4))
	configHome(t, "include_environment_context = false\ninclude_permissions_instructions = false\nmodel = \"gpt-6-luna\"\nmodel_reasoning_effort = \"low\"\nopenai_base_url = \""+srv.URL()+"\"\n", "")
	t.Setenv("OPENAI_API_KEY", "test")
	workDir(t)
	got := debugCache(t, "go 是哪一版？", "再想想", "/model gpt-6.2-sol", "谢谢")
	want := `request 1 · turn 1 · 3 items
  input 2,000 = read 0 + written 1,997 + neither 3, billed as 2,499
  the model calls read_file ×2

request 2 · turn 1 · 7 items
  request 1, and 4 items after it: the first 3 can be read
request 2, again · turn 1 · 7 items
  request 1, and 4 items after it: the first 3 can be read
  input 2,100 = read 1,997 + written 100 + neither 3, billed as 328
  the model answers, 5 tokens

request 3 · turn 2 · 9 items
  request 2, and 2 items after it: the first 7 can be read
  input 2,150 = read 0 + written 2,147 + neither 3, billed as 2,687
  LESS than it could have read: not for what the request says. It may have gone to another machine, or come too late
  the model answers, 1,200 tokens

model=gpt-6.2-sol

request 4 · turn 3 · 12 items
  BREAKS: model is not what it was
    was: "gpt-6-luna"
    is:  "gpt-6.2-sol"
  nothing of it can be read
  input 2,200 = read 0 + written 2,197 + neither 3, billed as 2,749
  the model answers, 4 tokens

4 requests: input 8,450, read 1,997 (24%), written 6,441; billed as 8,263, 98% of the plain price
`
	if got != want {
		t.Errorf("it prints\n%s\nwant\n%s", got, want)
	}
	if n := len(srv.Requests()); n != 5 {
		t.Errorf("%d requests, want 5", n)
	}
}

// TestDebugCacheStopped: a turn that fails is the end of it, and what was
// sent till then is summed up.
func TestDebugCacheStopped(t *testing.T) {
	srv := apitest.New(t, billed(modeltest.Answer("好。"), 900, 0, 0, 5),
		modeltest.Fail(&codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Message: "no more"}))
	configHome(t, "include_environment_context = false\ninclude_permissions_instructions = false\nopenai_base_url = \""+srv.URL()+"\"\n", "")
	t.Setenv("OPENAI_API_KEY", "test")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "cache", "一", "二"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "no more") {
		t.Errorf("exit code = %d, stderr %q", code, stderr.String())
	}
	if want := `
request 2 · turn 2 · 5 items
  request 1, and 2 items after it: the first 3 can be read
  but that is under 1,024 tokens: too short to be kept
1 request: input 900, read 0 (0%), written 0; billed as 900, 100% of the plain price
`; !strings.HasSuffix(stdout.String(), want) {
		t.Errorf("it prints\n%s\nwant at the end%s", stdout.String(), want)
	}
}

// TestDebugCacheDry: -dry asks nobody, and needs no key; what breaks a
// request off is said all the same.
func TestDebugCacheDry(t *testing.T) {
	srv := apitest.New(t)
	home := configHome(t, "include_environment_context = false\ninclude_permissions_instructions = false\nmodel = \"gpt-5.6-luna\"\nopenai_base_url = \""+srv.URL()+"\"\n", "")
	t.Setenv("OPENAI_API_KEY", "")
	workDir(t)
	got := debugCache(t, "-dry", "-e", "low", "一", "二", "/effort high", "三")
	for _, want := range []string{
		"request 2 · turn 2 · 4 items\n  request 1, and 1 item after it: the first 3 can be read\n",
		"  BREAKS: reasoning is not what it was\n    was: {\"effort\":\"low\"",
		"\n3 requests, none sent\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
	files, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Name() != "config.toml" {
			t.Errorf("it left %s in the kcodex home", f.Name())
		}
	}
}

// TestDebugCacheRefuses: no prompt, a command of the user's, a setting there
// is not.
func TestDebugCacheRefuses(t *testing.T) {
	configHome(t, "", "")
	for _, args := range [][]string{{}, {"-dry"}, {"-dry", "!ls"}, {"-dry", "/colour red", "一"}} {
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"debug", "cache"}, args...), &stdout, &stderr); code != 2 || stderr.Len() == 0 {
			t.Errorf("%q: exit code = %d, stderr %q", args, code, stderr.String())
		}
	}
}

// TestCacheBreaks: what is said of a request whose input is not the one
// before it and more: no session of kcodex's sends one, and this is how it
// would show if it did.
func TestCacheBreaks(t *testing.T) {
	say := codexapi.UserMessage
	rule := func(words string) codexapi.Item { return fragment.New(fragment.Instructions, words) }
	answered := func(words string) codexapi.Item {
		it := modeltest.Message("final_answer", words)
		it.ID = "msg_1"
		return it
	}
	rules, answer := rule("你是跑堂。"), answered("有鱼。")
	first := []codexapi.Item{rules, say("有什么？"), answer, say("多少钱？")}
	for _, tt := range []struct {
		name string
		next []codexapi.Item
		want string
	}{
		{"an item changed", []codexapi.Item{rules, say("有什么？"), answered("有肉。"), say("多少钱？"), answer, say("来一份")}, `
  BREAKS at item 02 (the model's)
    was: …"content":[{"type":"output_text","text":"有鱼。","annotations":[],"logprobs":[]}],"ph…
    is:  …"content":[{"type":"output_text","text":"有肉。","annotations":[],"logprobs":[]}],"ph…
  the first 1 item, before anyone spoke, may be read all the same
`},
		{"the end gone", first[:3], `
  BREAKS: item 03 and what came after it are gone
  the first 1 item, before anyone spoke, may be read all the same
`},
		{"the rules changed", []codexapi.Item{rule("你是厨师。"), first[1], first[2], first[3]}, `
  BREAKS at item 00 (kcodex: instructions)
    was: …ontent":[{"type":"input_text","text":"你是跑堂。"}]}
    is:  …ontent":[{"type":"input_text","text":"你是厨师。"}]}
  nothing of it can be read
`},
	} {
		var out strings.Builder
		p := &cachePrinter{w: &out, turn: 1}
		for _, input := range [][]codexapi.Item{first, tt.next} {
			req := codexapi.ResponsesRequest{Model: "gpt-6-luna", Input: input}
			p.sent(req)
			p.replied(req, &codexapi.Response{})
		}
		_, got, _ := strings.Cut(out.String(), "request 2 · turn 1 ")
		if _, got, _ = strings.Cut(got, "\n"); "\n"+got != tt.want+"\n" {
			t.Errorf("%s: it says\n%s\nwant%s", tt.name, got, tt.want)
		}
	}
}

// TestAround: where two texts stop being the same, and no character of
// them cut in two.
func TestAround(t *testing.T) {
	long := strings.Repeat("菜单", 40)
	for _, tt := range []struct{ a, b, was, is string }{
		{`"low"`, `"high"`, `"low"`, `"high"`},
		{"", `{"ttl":"12h"}`, "(left out)", `{"ttl":"12h"}`},
		{long + "鱼" + long, long + "肉" + long, "…单" + strings.Repeat("菜单", 7) + "鱼" + strings.Repeat("菜单", 6) + "菜…", ""},
	} {
		was, is := around(tt.a, tt.b)
		if tt.is == "" {
			tt.is = strings.Replace(tt.was, "鱼", "肉", 1)
		}
		if was != tt.was || is != tt.is {
			t.Errorf("around(%.20q, %.20q) = %q, %q\nwant %q, %q", tt.a, tt.b, was, is, tt.was, tt.is)
		}
	}
}
