package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// cannedAnswer is what the capture server says to every request.
const cannedAnswer = "（kcodex debug capture 的固定回答）"

// runDebugCapture starts a local stand-in for the Responses API. It prints
// every request it gets, field by field, and answers each one with a short
// canned reply. Point Codex or kcodex at it to see exactly what they send;
// nothing leaves your machine and no key is needed.
func runDebugCapture(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug capture", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", "127.0.0.1:18765", "address to listen on")
	dir := fs.String("o", "", "also save each request body as NN.json in this directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dir != "" {
		if err := os.MkdirAll(*dir, 0o755); err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
	}
	fmt.Fprintf(stdout, "kcodex debug capture: base URL http://%s/v1\n", *addr)
	if err := http.ListenAndServe(*addr, captureHandler(stdout, *dir)); err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	return 0
}

// captureHandler prints each request and answers POST …/responses.
func captureHandler(out io.Writer, dir string) http.Handler {
	var mu sync.Mutex
	n := 0
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		n++
		fmt.Fprintf(out, "→ %s %s  %d bytes\n", r.Method, r.URL.Path, len(body))
		printFields(out, body)
		if dir != "" && len(body) > 0 {
			_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("%02d.json", n)), body, 0o644)
		}
		mu.Unlock()

		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/responses") {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Stream bool `json:"stream"`
		}
		_ = json.Unmarshal(body, &req)
		writeCannedReply(w, req.Stream)
	})
}

// printFields lists the top-level fields of a JSON body in the order they
// were sent, with the size of each; input items and tools get one line each.
func printFields(out io.Writer, body []byte) {
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return
		}
		switch key {
		case "input":
			var items []struct {
				Type    string          `json:"type"`
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			}
			_ = json.Unmarshal(raw, &items)
			fmt.Fprintf(out, "  %-20s %d bytes, %d items\n", key, len(raw), len(items))
			var each []json.RawMessage
			_ = json.Unmarshal(raw, &each)
			for i, it := range items {
				fmt.Fprintf(out, "    [%d] %-7s %-9s %6d bytes  %s\n", i, it.Type, it.Role, len(each[i]), firstText(it.Content))
			}
		case "tools":
			var tools []struct {
				Type string `json:"type"`
				Name string `json:"name"`
			}
			_ = json.Unmarshal(raw, &tools)
			fmt.Fprintf(out, "  %-20s %d bytes, %d tools\n", key, len(raw), len(tools))
			var each []json.RawMessage
			_ = json.Unmarshal(raw, &each)
			for i, t := range tools {
				fmt.Fprintf(out, "    [%d] %-10s %-20s %6d bytes\n", i, t.Type, cmp.Or(t.Name, "-"), len(each[i]))
			}
		default:
			fmt.Fprintf(out, "  %-20s %s\n", key, clip(string(raw), 60))
		}
	}
}

// firstText returns the start of the first text in a message's content.
func firstText(content json.RawMessage) string {
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &parts) != nil || len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf("%q", clip(strings.Join(strings.Fields(parts[0].Text), " "), 48))
}

// clip shortens s to at most n runes.
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// writeCannedReply answers with one assistant message. A streamed request
// (Codex always streams) gets the three events Codex needs, as Server-Sent
// Events; the stream format is covered in the lesson on SSE.
func writeCannedReply(w http.ResponseWriter, stream bool) {
	msg := map[string]any{
		"type": "message", "id": "msg_capture", "role": "assistant", "status": "completed",
		"content": []map[string]any{{"type": "output_text", "text": cannedAnswer, "annotations": []any{}}},
	}
	resp := map[string]any{
		"id": "resp_capture", "object": "response", "status": "completed", "model": "capture",
		"output": []any{msg},
		"usage": map[string]any{
			"input_tokens": 0, "input_tokens_details": map[string]int{"cached_tokens": 0},
			"output_tokens": 0, "output_tokens_details": map[string]int{"reasoning_tokens": 0},
			"total_tokens": 0,
		},
	}
	if !stream {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, ev := range []map[string]any{
		{"type": "response.created", "response": map[string]any{"id": "resp_capture"}},
		{"type": "response.output_item.done", "output_index": 0, "item": msg},
		{"type": "response.completed", "response": resp},
	} {
		data, _ := json.Marshal(ev)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev["type"], data)
	}
}
