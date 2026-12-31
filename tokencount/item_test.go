package tokencount

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/images"
)

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// near fails the test if got is more than part of want away from it.
func near(t *testing.T, what string, got, want int64, part float64) {
	t.Helper()
	t.Logf("%s: %d, the server %d", what, got, want)
	if d := float64(got - want); d > part*float64(want) || -d > part*float64(want) {
		t.Errorf("%s: %d tokens, where the server counts %d", what, got, want)
	}
}

func callAndOutput(id, arguments, output string) []codexapi.Item {
	return []codexapi.Item{{Type: "function_call", CallID: id, Name: "read_file", Arguments: arguments},
		{Type: "function_call_output", CallID: id, Output: output}}
}

// TestItemAgainstTheServer: items as they come in a session, by the same
// counter as the texts.
func TestItemAgainstTheServer(t *testing.T) {
	log := callAndOutput("call_1", `{"path":"orders/2031-05-05.log"}`, read(t, "log.txt"))
	near(t, "a call and its long output", Items(log), 1771, 0.05)
	short := callAndOutput("call_1", `{"path":"a"}`, "资料：\n")
	near(t, "a call and its short output", Items(short), 31, 0.25)
	if got := Item(codexapi.UserMessage("资料：\n")); got < 6 || got > 13 { // the server: 6
		t.Errorf("a message of two words is %d tokens", got)
	}
	if got := Item(codexapi.ConfigurationUpdate("high")); got != 0 {
		t.Errorf("a change of effort is %d tokens, want none", got)
	}
}

// TestItemIsWhatTheModelSees: what the model does not see does not count, and
// each thing it does see does.
func TestItemIsWhatTheModelSees(t *testing.T) {
	words := strings.Repeat("a word ", 100) // 200 tokens
	for _, tt := range []struct {
		name string
		it   codexapi.Item
		want int64
	}{
		{"a message", codexapi.UserMessage(words), 200},
		{"its id, who wrote it", codexapi.Item{Type: "message", ID: words, Role: "user", Notes: []codexapi.Note{{Kind: words}}}, 0},
		{"a call's name and arguments", codexapi.Item{Type: "function_call", CallID: words, Namespace: "clock", Name: "curr_time", Arguments: words}, 204},
		{"a custom call's input", codexapi.Item{Type: "custom_tool_call", Name: "exec", Input: words}, 201},
		{"an output", codexapi.Item{Type: "custom_tool_call_output", CallID: words, Output: words}, 200},
		{"an output in parts", codexapi.Item{Type: "function_call_output", OutputParts: []codexapi.ContentPart{codexapi.TextPart(words), codexapi.TextPart(words)}}, 400},
		{"a search the server made", codexapi.Item{Type: "web_search_call", Action: json.RawMessage(`"` + words + `"`)}, 202},
		{"reasoning as text", codexapi.Item{Type: "reasoning", Content: []codexapi.ContentPart{codexapi.TextPart(words)}}, 200},
		{"reasoning as text, and its summary", codexapi.Item{Type: "reasoning", EncryptedContent: "x", Summary: []codexapi.ContentPart{codexapi.TextPart(words)}}, 0},
	} {
		if got := Item(tt.it) - itemShell; got != tt.want {
			t.Errorf("%s: %d tokens, want %d", tt.name, got, tt.want)
		}
	}
}

// TestItemPicture: a picture goes by its size, not by the bytes of its file,
// a tool's as the user's; one that cannot be read, for as much as one can be.
func TestItemPicture(t *testing.T) {
	const w, h = 320, 200
	noise := image.NewGray(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(1, 2))
	for i := range noise.Pix {
		noise.Pix[i] = byte(r.Uint32())
	}
	var file bytes.Buffer
	if err := png.Encode(&file, noise); err != nil {
		t.Fatal(err)
	}
	url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(file.Bytes())
	if len(url) < 50_000 {
		t.Fatalf("%d bytes: too few to tell", len(url))
	}
	for _, tt := range []struct {
		url  string
		want int64
	}{{url, images.Tokens(w, h)}, {"https://shop.test/a.png", 3000}} {
		parts := []codexapi.ContentPart{codexapi.ImagePart(tt.url)}
		for _, it := range []codexapi.Item{{Type: "message", Role: "user", Content: parts}, {Type: "function_call_output", OutputParts: parts}} {
			if got := Item(it) - itemShell; got != tt.want {
				t.Errorf("a picture of %d bytes in a %s: %d tokens, want %d", len(tt.url), it.Type, got, tt.want)
			}
		}
	}
}

// TestItemReasoning: encrypted reasoning, by its length, against the replies
// it came in. Two in one row are of one reply.
func TestItemReasoning(t *testing.T) {
	var got, want int64
	for _, tt := range []struct {
		bytes  []int
		tokens int64
	}{
		{[]int{3532}, 58}, {[]int{3128}, 8}, {[]int{7736}, 337}, {[]int{3940}, 12}, {[]int{3684}, 11}, {[]int{3704}, 9},
		{[]int{7564}, 345}, {[]int{9292}, 503}, {[]int{5580}, 150}, {[]int{10468, 9572}, 962},
		// Of another session, after the rule was made.
		{[]int{3704}, 75}, {[]int{8588}, 383}, {[]int{4428}, 78}, {[]int{3788}, 8}, {[]int{6988}, 324}, {[]int{5816}, 179}, {[]int{10404, 7204}, 802},
	} {
		var n int64
		for _, b := range tt.bytes {
			n += Item(codexapi.Item{Type: "reasoning", EncryptedContent: strings.Repeat("g", b)}) - itemShell
		}
		if d := n - tt.tokens; d < -50 || d > 150 {
			t.Errorf("%d bytes: %d tokens, the reply said %d", tt.bytes, n, tt.tokens)
		}
		got, want = got+n, want+tt.tokens
	}
	near(t, "all of it", got, want, 0.1)
}

// TestTools: tables of tools, against the server: the 20 were counted both in
// the tools field and in the input; the other two are what kcodex exec gives,
// without the tools that change things, and with them (-yolo).
func TestTools(t *testing.T) {
	for _, tt := range []struct {
		file    string
		servers int64
	}{{"tools.json", 1063}, {"tools.json", 1145}, {"tools-ro.json", 276}, {"tools-yolo.json", 887}} {
		raw := json.RawMessage(read(t, tt.file))
		near(t, tt.file, table(raw), tt.servers, 0.12)
		for _, kind := range []string{"additional_tools", "tool_search_output"} {
			if got := Item(codexapi.Item{Type: kind, Tools: raw}); got != table(raw)+itemShell {
				t.Errorf("%s in the input, in %s, is %d tokens", tt.file, kind, got)
			}
		}
	}
	var ts []codexapi.Tool
	if err := json.Unmarshal([]byte(read(t, "tools.json")), &ts); err != nil {
		t.Fatal(err)
	}
	near(t, "the tools, not yet written", Tools(ts), 1063, 0.12)
	if got := Tools(nil) + table(json.RawMessage("[]")); got != 0 {
		t.Errorf("no tools are %d tokens", got)
	}
	if got := Tools([]codexapi.Tool{{Type: codexapi.WebSearchTool}}); got != webSearch+tableShell { // the server: 4,436
		t.Errorf("web_search is %d tokens", got)
	}
}

// TestItemSealed: what the server made of a conversation, by its length, against the
// replies it came in: seven of conversations of 300 to 12,500 tokens, two of one that
// had been made short once and twice before. Lesson 102.
func TestItemSealed(t *testing.T) {
	var got, want int64
	for _, tt := range []struct{ chars, tokens int64 }{
		{21_796, 1370}, {24_184, 1493}, {20_472, 1209}, {22_500, 1367}, {19_300, 1030}, {3724, 104}, {3492, 92}, {10_660, 549}, {11_428, 568},
	} {
		for _, kind := range []string{"compaction", "context_compaction"} {
			n := Item(codexapi.Item{Type: kind, EncryptedContent: strings.Repeat("g", int(tt.chars))})
			near(t, kind, n, tt.tokens, 0.13)
			got, want = got+n, want+tt.tokens
		}
	}
	near(t, "all of it", got, want, 0.03)
	if n := Item(codexapi.Item{Type: "compaction"}); n != itemShell {
		t.Errorf("an empty one: %d", n)
	}
}
