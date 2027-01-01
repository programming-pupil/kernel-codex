//go:build unix

package kcodex_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/promptcache"
	"github.com/programming-pupil/kernel-codex/shorten"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 101: what tools returned long ago gives way to a few lines.

// pager returns a page of about 1,000 tokens, no two the same.
func pager() kcodex.Tool {
	return kcodex.NewTool(kcodex.ToolSpec{Type: "function", Name: "page", Description: "Reads a page.", Parameters: json.RawMessage(`{"type":"object","properties":{"of":{"type":"string"}}}`)},
		func(_ context.Context, a struct{ Of string }) (string, error) { return pageOf(a.Of), nil })
}

func pageOf(of string) string {
	return "page " + of + "\n" + strings.Repeat("2031-05-05 17:02:00 store=S02\n", 65) + "end of " + of
}

// pages has the model read a page a request, as many as the user says, and answer; and sum
// up when it is asked to.
func pages(n int, p model.Prompt) modeltest.Reply {
	if last := p.Input[len(p.Input)-1]; last.Role == "developer" && len(last.Content) > 0 && strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>") {
		return modeltest.Answer(summary)
	}
	times, done := 0, 0
	for _, it := range slices.Backward(p.Input) {
		if it.IsToolOutput() {
			done++
		}
		if userinput.ByUser(it) {
			times, _ = strconv.Atoi(it.Content[0].Text)
			break
		}
	}
	if done < times {
		return modeltest.Calls(modeltest.Call(fmt.Sprint("call_", n), "page", fmt.Sprintf(`{"of":"%d"}`, n)))
	}
	return modeltest.Answer("好了。")
}

// shorter is the config of a kcodex that makes old results short, in a home of its own.
func shorter(t *testing.T, m model.Model) (kcodex.Config, string) {
	home := t.TempDir()
	return kcodex.Config{Model: m, ModelName: "gpt-6-luna", Cwd: home, SessionsDir: filepath.Join(home, "sessions"), OutputsDir: filepath.Join(home, "outputs"),
		BypassApprovals: true, Tools: []kcodex.Tool{pager(), kcodex.ExecCommand(), kcodex.ViewImage(nil)}}, home
}

// isShort counts the results in items that are short, and those that are not. All of each
// short one has to be in the file it names.
func isShort(t *testing.T, items []codexapi.Item) (short, whole int) {
	t.Helper()
	for _, it := range items {
		if !it.IsToolOutput() {
			continue
		}
		text := it.Result().String()
		if !shorten.Done(text) {
			whole++
			continue
		}
		short++
		if said := spill.Notes(text); len(said) != 1 {
			t.Errorf("it names %d files: %q", len(said), text)
		} else if b, err := os.ReadFile(said[0].Path); err != nil || !strings.HasPrefix(string(b), "page ") || strings.Count(string(b), "\n")+1 != said[0].Lines {
			t.Errorf("%s has %.40q, %v", said[0].Path, b, err)
		}
	}
	return short, whole
}

// TestShortenedWebSocket: over a WebSocket a request carries only what is new (Lesson 32).
// The one after old results were made short goes whole, for the server would else go on from
// the long ones and nobody would notice; those after it go on from that.
func TestShortenedWebSocket(t *testing.T) {
	srv := apitest.NewFunc(t, pages)
	sock := &model.WebSocket{Client: &codexapi.Client{BaseURL: srv.URL(), APIKey: "test", IdleTimeout: 5 * time.Second}}
	defer sock.Close()
	cfg, _ := shorter(t, sock)
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	closedAtEnd(t, a)
	s := a.Start(t.Context())
	told := map[int]bool{} // before which request
	n := 0
	if _, err := s.Run(t.Context(), "20", func(ev kcodex.Event) {
		switch ev.(type) {
		case kcodex.RequestSent:
			n++
		case kcodex.Shortened:
			told[n+1] = true
		}
	}); err != nil {
		t.Fatal(err)
	}
	n = 0
	for _, r := range srv.Requests() {
		if r.Handshake {
			continue
		}
		n++
		if whole := r.PreviousResponseID == ""; whole != (n == 1 || told[n]) || !whole && len(r.Input) != 1 {
			t.Errorf("request %d: whole %v, %d items; made short before it: %v", n, whole, len(r.Input), told[n])
		}
	}
	if len(told) == 0 || n != 21 {
		t.Errorf("made short before %v of %d requests", told, n)
	}
}

// TestShortenedGoesAlong: a session resumed has what the last one had, to the byte, and so
// has a fork; one taken back to before has all of it again, for the file has it. Nothing is
// written in the old lines, and none is another's to delete.
func TestShortenedGoesAlong(t *testing.T) {
	m := &noting{Model: modeltest.NewFunc(t, pages)}
	cfg, _ := shorter(t, m)
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	closedAtEnd(t, a)
	s := opened(t)(a.Start(t.Context()), nil)
	say(t, s, "6")
	before := m.now()
	say(t, s, "10")
	after := m.now()
	was, _ := isShort(t, before)
	short, whole := isShort(t, after)
	if was != 0 || short < 8 || whole < 3 {
		t.Fatalf("%d are short before, %d after, %d whole", was, short, whole)
	}
	starts := func(what string, items []codexapi.Item) {
		t.Helper()
		if now := m.now(); len(now) < len(items) || !slices.EqualFunc(items, now[:len(items)], promptcache.SameItem) {
			t.Errorf("%s does not go on from what was sent", what)
		}
		isShort(t, m.now())
	}
	id := s.ID()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = opened(t)(a.ResumeID(t.Context(), id))
	say(t, s, "0")
	starts("the session resumed", after)
	fork := opened(t)(a.Fork(t.Context(), id, kcodex.ForkParams{}))
	say(t, fork, "0")
	starts("the fork", after)
	back := opened(t)(a.Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 2}))
	say(t, back, "0")
	starts("the session taken back", before)
	if short, whole := isShort(t, m.now()); short != 0 || whole != 6 {
		t.Errorf("taken back, %d are short, %d whole", short, whole)
	}
}

// TestShortenedThenSummed: when the conversation gives way to a summary, those that were
// short name their files no more. They are told of with the rest (Lesson 100), but give way
// to those the model never had all of.
func TestShortenedThenSummed(t *testing.T) {
	m := &noting{Model: modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		if last := p.Input[len(p.Input)-1]; userinput.ByUser(last) && last.Content[0].Text == "all" {
			return modeltest.Calls(modeltest.Call("call_all", "exec_command", `{"cmd":"seq 1 30000"}`))
		} else if last.IsToolOutput() && last.CallID == "call_all" {
			return modeltest.Answer("好了。")
		}
		return pages(n, p)
	})}
	cfg, home := shorter(t, m)
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	closedAtEnd(t, a)
	s := opened(t)(a.Start(t.Context()), nil)
	say(t, s, "all")
	say(t, s, "20")
	short, _ := isShort(t, slices.DeleteFunc(slices.Clone(m.now()), func(it codexapi.Item) bool { return it.CallID == "call_all" }))
	compacts(t, s)
	say(t, s, "0")
	got := hadIn(t, m.now(), home)
	if len(got) != 6 || !strings.Contains(got[0], fmt.Sprint(short+1-5, " saved outputs from before these")) || !strings.HasPrefix(got[1], "all 30,000 lines of ") {
		t.Errorf("of %d short ones and one cut, told\n%s", short, strings.Join(got, "\n"))
	}
	for _, line := range got[2:] {
		if !strings.HasPrefix(line, "all 67 lines of page ") {
			t.Errorf("told %q", line)
		}
	}
}

// TestShortenedPictures: of old pictures a line stays, which says where they are. Before,
// a request with them comes near to more than a server takes, though they are few tokens.
func TestShortenedPictures(t *testing.T) {
	m := &noting{Model: modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		if userinput.ByUser(p.Input[len(p.Input)-1]) {
			return modeltest.Calls(modeltest.Call(fmt.Sprint("call_", n), "view_image", `{"path":"a.png"}`))
		}
		return modeltest.Answer("好了。")
	})}
	cfg, home := shorter(t, m)
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	closedAtEnd(t, a)
	if err := os.WriteFile(filepath.Join(home, "a.png"), noise(t, 1600, 1600), 0o600); err != nil {
		t.Fatal(err)
	}
	s := opened(t)(a.Start(t.Context()), nil)
	var told []kcodex.Shortened
	most := 0
	for range 9 {
		if _, err := s.Run(t.Context(), "看", func(ev kcodex.Event) {
			if e, ok := ev.(kcodex.Shortened); ok {
				told = append(told, e)
			}
		}); err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(m.now())
		if err != nil {
			t.Fatal(err)
		}
		most = max(most, len(b))
	}
	if len(told) == 0 || told[0].Why != shorten.Heavy || told[0].Pictures == 0 || told[0].Pictures != told[0].Outputs || told[0].Dir != "" {
		t.Fatalf("told %+v", told)
	}
	if most > 14<<20 {
		t.Errorf("a request has %d bytes", most)
	}
	for _, it := range m.now() {
		if text := it.Result().String(); it.IsToolOutput() && shorten.Done(text) && shorten.PictureIn(text) != "a.png" {
			t.Errorf("it says %q", text)
		}
	}
}

// noise is a picture that no format makes small.
func noise(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(1, 101))
	for i := range img.Pix {
		img.Pix[i] = byte(r.Uint32())
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
