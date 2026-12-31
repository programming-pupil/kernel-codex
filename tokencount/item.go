package tokencount

import (
	"encoding/json"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/images"
)

// What the server puts around things, measured with the same counter as the
// texts of testdata (gpt-6-luna, 2026-12-30).
const (
	// itemShell is what an item takes besides what is in it: who says it,
	// where it begins and ends. A message was seen to take 3, a call and its
	// output 10 each, a user's message right after an answer up to 11.
	itemShell = 8

	// toolShell and paramShell are what a tool takes, and each of its
	// parameters, besides their names and descriptions; tableShell, a table of
	// tools that has any.
	toolShell, paramShell, tableShell = 8, 4, 80

	// webSearch is what the web_search tool takes, the one the server runs
	// (Lesson 63). A request has only its name in it; the server writes what
	// the model reads of it. Nothing of that can be seen in the request.
	webSearch = 4_400

	// sealShell is how many bytes of a reasoning item are there even if the
	// model hardly thought, and sealBytes how many more each token of its
	// reasoning takes. What is in it only the server can read: this goes by
	// eleven items, of 8 to 962 tokens, whose replies said how many they were.
	// Codex takes three quarters of the bytes, less 650, for text of 4 bytes a
	// token (estimate_reasoning_length in core/src/context_manager/history.rs):
	// for these eleven that is 11,004 tokens, where the server counts 2,395.
	sealShell, sealBytes = 3_400, 12

	// madeShell and madeBytes are the same for what the server makes of a conversation
	// (Lesson 102). By nine of them, 3,492 to 24,184 characters long, whose replies said
	// 92 to 1,493 tokens; in the next request one of 1,370 took 1,372. Codex takes 12
	// characters for a token, and nothing for the shell (estimate_compaction_content_length
	// in protocol/src/protocol.rs), and says of itself that it does not count exactly: for
	// these nine that is 11,467 tokens, where the server counts 7,782.
	madeShell, madeBytes = 2_200, 15
)

// Item is about how many tokens it takes in the input of a request: what the
// model gets to see of it. Its id, its kind, a call's id and the notes of who
// wrote what (Lesson 87) are not among that. Lesson 88.
//
// Codex goes by the kinds too (estimate_response_item_model_visible_bytes,
// core/src/context_manager/history.rs). It did not always: when it counted the
// bytes of the JSON, a picture's base64 made a session look full.
func Item(it codexapi.Item) int64 {
	switch it.Type {
	case "configuration_update": // Lesson 24: counted, and it is nothing
		return 0
	case "additional_tools", "tool_search_output": // Lessons 25 and 65
		return itemShell + table(it.Tools)
	case "reasoning":
		if it.EncryptedContent != "" {
			// The summary is for the user: the model does not read it again.
			return itemShell + int64(max(len(it.EncryptedContent)-sealShell, 0)/sealBytes)
		}
	case "compaction", "context_compaction": // Lesson 102
		return itemShell + int64(max(len(it.EncryptedContent)-madeShell, 0)/madeBytes)
	}
	n := itemShell + Text(it.Namespace) + Text(it.Name) + Text(it.Arguments) + Text(it.Input) + Text(it.Output) + Text(string(it.Action))
	for _, parts := range [][]codexapi.ContentPart{it.Content, it.OutputParts} {
		for _, p := range parts {
			n += Text(p.Text)
			if p.Type == "input_image" {
				n += picture(p.ImageURL)
			}
		}
	}
	return n
}

// Items is Item of each of items, in all.
func Items(items []codexapi.Item) int64 {
	var n int64
	for _, it := range items {
		n += Item(it)
	}
	return n
}

// picture is what a picture takes. It is not counted by the byte: a screenshot
// of 1 MB would be over 300,000 tokens, where the server counts by its size in
// pixels (images.Tokens), 3,000 at the most for most models. One whose size
// cannot be told counts for that much. Lesson 59.
func picture(url string) int64 {
	if w, h, ok := images.Size(url); ok {
		return images.Tokens(w, h)
	}
	return int64(images.High.MaxPatches) * 6 / 5
}

// Tools is about how many tokens the tools ts take, whether a request has them
// in its tools field or in its input.
//
// The schema is not sent to the model as it is: the server writes it another
// way, and the braces and most of the keys are gone. Counted by the byte, 20
// tools of 7,740 bytes would be 1,935 tokens; they are 1,063. So this counts
// the words in it, and a little for each tool and each parameter.
func Tools(ts []codexapi.Tool) int64 {
	if len(ts) == 0 {
		return 0
	}
	raw, err := json.Marshal(ts)
	if err != nil {
		return 0 // a schema that is no JSON, which a Registry does not take
	}
	return table(raw)
}

// table is Tools of a table of them as it is sent.
func table(raw json.RawMessage) int64 {
	var ts []any
	if json.Unmarshal(raw, &ts) != nil {
		return Text(string(raw))
	}
	if len(ts) == 0 {
		return 0
	}
	return tableShell + words(ts)
}

// words is what a piece of a table takes: what can be read in it, and the
// shells of the tools and the parameters.
func words(v any) int64 {
	var n int64
	switch v := v.(type) {
	case string:
		return Text(v)
	case []any:
		for _, e := range v {
			n += words(e)
		}
	case map[string]any:
		switch v["type"] {
		case codexapi.WebSearchTool:
			return webSearch
		case "function", "custom", "namespace", codexapi.ToolSearchTool:
			n += toolShell
		}
		for key, e := range v {
			switch key {
			case "type", "strict", "required", "additionalProperties", "defer_loading":
				// said in another way, or not at all
			case "properties":
				params, _ := e.(map[string]any)
				for name, p := range params {
					n += paramShell + Text(name) + words(p)
				}
			default:
				n += words(e)
			}
		}
	}
	return n
}
