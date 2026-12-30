package session

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 97: the server finds a request of a turn too long, where kcodex did not.

// TestTurnRefused: kcodex takes the window for 272,000 tokens, and the server takes 20,000.
// The turn does not end with that: it is made short once, and goes on. From then on the
// session knows, and is never refused again; the user is told, once.
func TestTurnRefused(t *testing.T) {
	for _, tt := range []struct {
		name string
		told bool
		with func(*Config)
	}{
		{"by the catalog", false, window(272_000, 0)},
		{"nobody knows", false, func(*Config) {}},
		{"it says how much", true, window(272_000, 0)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := &strict{limit: 20_000, told: tt.told, reply: asksFor(1)}
			s, path := against(t, srv, 6_000, tt.with)
			var refused, told int
			for i := range 12 {
				evs := hears(t, s, "查一个")
				if done := ended(evs); done.Err != nil || done.Result.LastMessage != "好了。" {
					t.Fatalf("turn %d: %+v, after %q", i, done, srv.got)
				}
				for _, c := range of[engine.Compacting](evs) {
					if c.Refused != nil {
						refused++
					}
				}
				for _, w := range warnings(evs) {
					if strings.Contains(w, "model_context_window = ") {
						told++
					}
				}
			}
			n := 0
			for _, g := range srv.got {
				if strings.HasSuffix(g, "refused") {
					n++
				}
			}
			if refused != 1 || told != 1 || n > 2 {
				t.Errorf("made short for a refusal %d times, told %d times, refused %d times: %q", refused, told, n, srv.got)
			}
			if w := s.Model().ResolvedContextWindow(); tt.told && (w < 19_000 || w > 20_000) || w > 26_000 || w < 15_000 {
				t.Errorf("the window is taken for %d", w)
			}
			if _, saved := fromFile(t, path); saved != now(t, s) {
				t.Error("the file has something else")
			}
		})
	}
}

// TestFirstRefused: the first request of a turn is refused. What the user said is not
// summed up: it comes after the summary, word for word, and once.
func TestFirstRefused(t *testing.T) {
	t.Run("alone", func(t *testing.T) { firstRefused(t, func(*Config) {}) })
	// What came in after it, before the model was asked, stays too: here, the time.
	t.Run("with more after it", func(t *testing.T) {
		firstRefused(t, func(c *Config) {
			c.TimeReminder, c.Clock = time.Nanosecond, &ticking{at: time.Date(2031, 5, 6, 7, 0, 0, 0, time.UTC)}
		})
	})
}

// ticking is a clock on which a minute goes by each time that somebody looks at it.
type ticking struct {
	mu sync.Mutex
	at time.Time
}

func (c *ticking) Now() (time.Time, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(time.Minute)
	return c.at, nil
}

func (c *ticking) Sleep(ctx context.Context, _ time.Duration) error { return ctx.Err() }

func firstRefused(t *testing.T, change func(*Config)) {
	srv := &strict{reply: asksFor(1)}
	s, _ := against(t, srv, 6_000, window(272_000, 0), change)
	hears(t, s, "查一个")
	hears(t, s, "再查一个")
	srv.limit = 12_000
	evs := hears(t, s, "第三件：别动 legacy/")
	if done := ended(evs); done.Err != nil {
		t.Fatal(done.Err)
	}
	var got []string
	for _, e := range happened(evs) {
		if !strings.HasPrefix(e, "input ") {
			got = append(got, e)
		}
	}
	if want := []string{"request 1", "compacting pre_turn", "request 2", "compacted pre_turn", "warning", "request 3", "request 4", "complete"}; !slices.Equal(got, want) {
		t.Errorf("events %q, want %q", got, want)
	}
	for _, it := range srv.sums[0].Input {
		if strings.Contains(textOf(it), "第三件") {
			t.Error("what the user said just now is summed up")
		}
	}
	items := s.history.ForPrompt()
	at := fragment.Last(items, fragment.ConversationSummary)
	if textOf(items[at+1]) != "第三件：别动 legacy/" || at+2 < len(items) && strings.Count(now(t, s), "legacy") != 1 {
		t.Errorf("after the summary comes %q", textOf(items[at+1]))
	}
	if n := strings.Count(now(t, s), "第三件"); n != 1 {
		t.Errorf("it is there %d times", n)
	}
	asked := srv.refused.Input
	for i := len(asked) - 1; !userinput.ByUser(asked[i]); i-- {
		if !slices.ContainsFunc(items[at:], func(it codexapi.Item) bool { return textOf(it) == textOf(asked[i]) }) {
			t.Errorf("%q came after it, and is gone", textOf(asked[i]))
		}
	}
}

// TestRefusedForEver: a server that finds everything too long. A turn costs a few requests,
// not one for each item there is; nothing is lost; and once the server is well again, so is
// the session.
func TestRefusedForEver(t *testing.T) {
	srv := &strict{reply: asksFor(3)}
	s, path := against(t, srv, 2_000, window(272_000, 0))
	for range 4 {
		hears(t, s, "查三个")
	}
	srv.limit = 1
	for range 3 {
		before, n := s.history.ForPrompt(), len(srv.got)
		done := ended(hears(t, s, "接着查"))
		if done.Err == nil || !strings.Contains(done.Err.Error(), "context_length_exceeded") {
			t.Fatalf("the turn ends with %v", done.Err)
		}
		if sent := len(srv.got) - n; sent > 1+len(squeezes) || sent != done.Result.Requests {
			t.Errorf("%d requests, by its own count %d: %q", sent, done.Result.Requests, srv.got[n:])
		}
		if !isAnd(t, s.history.ForPrompt(), before, "接着查") {
			t.Error("the conversation is another")
		}
	}
	if _, saved := fromFile(t, path); saved != now(t, s) {
		t.Error("the file has something else")
	}
	srv.limit = 0
	evs := hears(t, s, "好了吗")
	if done := ended(evs); done.Err != nil || len(of[engine.Compacting](evs)) != 0 {
		t.Errorf("the server is well again: %+v, %q", done, happened(evs))
	}
}

// TestTurnsRefusedOnly: the server takes the request for the summary, and no other. That
// ends too.
func TestTurnsRefusedOnly(t *testing.T) {
	srv := &strict{reply: asksFor(1)}
	refuse := false
	inner := srv.answer
	cfg := config(modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		if refuse && !asksToSum(p) {
			srv.got = append(srv.got, "turn refused")
			return modeltest.Fail(&codexapi.StreamError{Event: "error", Code: "context_length_exceeded"})
		}
		return inner(n, p)
	}))
	cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return lines(2_000) }
	window(272_000, 0)(&cfg)
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	hears(t, s, "查一个")
	refuse = true
	n := len(srv.got)
	done := ended(hears(t, s, "再查一个"))
	if want := []string{"turn refused", "summary", "turn refused"}; done.Err == nil || !slices.Equal(srv.got[n:], want) {
		t.Errorf("%q, then %v; want %q", srv.got[n:], done.Err, want)
	}
	if !strings.Contains(done.Err.Error(), "does not help. What takes the room, about: ") {
		t.Errorf("it says %v", done.Err)
	}
}

// TestRefusedAgain: a turn is helped out as often as it takes, if the server took a request
// in between: the turn gets on.
func TestRefusedAgain(t *testing.T) {
	var got []string
	turns := 0
	m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		if asksToSum(p) {
			got = append(got, "summary")
			return weighed(p, sums(0))
		}
		if turns++; turns%2 == 0 && turns < 7 { // it is the bytes: no window is learned from that
			got = append(got, "refused")
			return modeltest.Fail(&codexapi.APIError{StatusCode: 413, Message: "Request Entity Too Large"})
		}
		got = append(got, "turn")
		if turns < 7 {
			return weighed(p, modeltest.Calls(modeltest.Call(fmt.Sprintf("call_%d", n), "lookup", `{"q":"a"}`)))
		}
		return weighed(p, modeltest.Answer("好了。"))
	})
	cfg := config(m)
	cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return lines(6_000) }
	window(272_000, 0)(&cfg)
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	done := ended(hears(t, s, "查一个"))
	if want := strings.Fields("turn refused summary turn refused summary turn refused summary turn"); done.Err != nil || !slices.Equal(got, want) {
		t.Errorf("%v, after %q", done.Err, got)
	}
}

// TestRefusedOff: with auto_compaction off nothing is made short unasked. It says what to
// do, and that works.
func TestRefusedOff(t *testing.T) {
	srv := &strict{reply: asksFor(1)}
	s, _ := against(t, srv, 6_000, window(272_000, 0), func(c *Config) { c.AutoCompact.Off = true })
	for range 3 {
		hears(t, s, "查一个")
	}
	srv.limit = 15_000
	n := len(srv.got)
	done := ended(hears(t, s, "再查一个"))
	if done.Err == nil || !strings.Contains(done.Err.Error(), "make the conversation short") || len(srv.got) != n+1 {
		t.Errorf("%v, after %q", done.Err, srv.got[n:])
	}
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Fatal(done.Err)
	}
	if done := ended(hears(t, s, "再查一个")); done.Err != nil {
		t.Error(done.Err)
	}
}

// TestRefusedSteered: the user says something while a tool runs, and the request that has
// it is refused. It is still there afterwards, word for word.
func TestRefusedSteered(t *testing.T) {
	srv := &strict{limit: 8_000, reply: asksFor(1)}
	running, said := make(chan struct{}), make(chan struct{})
	s, path := against(t, srv, 0, window(272_000, 0), func(c *Config) {
		first := true
		c.Engine.RunTool = func(context.Context, codexapi.Item) string {
			if !first { // asked again, for what the user said
				return "ok"
			}
			first = false
			close(running)
			<-said
			return lines(9_000)
		}
	})
	r, err := s.StartTurn(t.Context(), "查一个")
	if err != nil {
		t.Fatal(err)
	}
	<-running
	if _, err := s.Steer(t.Context(), "等等，端口用 8081", r.TurnID); err != nil {
		t.Fatal(err)
	}
	close(said)
	evs := toEnd(t, s, r.TurnID)
	if done := ended(evs); done.Err != nil || !slices.Contains(srv.got, "turn refused") {
		t.Fatalf("%v: %q, after %q", done.Err, happened(evs), srv.got)
	}
	if n := strings.Count(now(t, s), "端口用 8081"); n != 1 {
		t.Errorf("it is there %d times", n)
	}
	if _, saved := fromFile(t, path); saved != now(t, s) {
		t.Error("the file has something else")
	}
}

// TestRefusedPictures: a proxy takes so many bytes, whatever the window is. The request for
// the summary goes without the pictures, and so does what comes after it.
func TestRefusedPictures(t *testing.T) {
	const most = 200_000
	inPictures := func(p model.Prompt) (n int) {
		for _, it := range p.Input {
			for _, c := range slices.Concat(it.Content, it.OutputParts) {
				n += len(c.ImageURL)
			}
		}
		return n
	}
	var got []string
	var sum model.Prompt
	gray := image.NewGray(image.Rect(0, 0, 200, 200)) // nothing in it to make smaller: 40 KB
	r := rand.New(rand.NewPCG(1, 2))
	for i := range gray.Pix {
		gray.Pix[i] = byte(r.Uint32())
	}
	var file bytes.Buffer
	if err := png.Encode(&file, gray); err != nil {
		t.Fatal(err)
	}
	picture := codexapi.ContentPart{Type: "input_image", ImageURL: images.DataURL("image/png", file.Bytes())}
	m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		switch {
		case inPictures(p) > most:
			got = append(got, "413")
			return modeltest.Fail(&codexapi.APIError{StatusCode: 413, Message: "Request Entity Too Large"})
		case asksToSum(p):
			got, sum = append(got, "summary"), p
			return weighed(p, sums(0))
		}
		got = append(got, "turn")
		return weighed(p, asksFor(1)(n, p))
	})
	cfg := config(m)
	cfg.Engine.RunTool = nil
	cfg.Engine.RunOutput = func(context.Context, codexapi.Item) (codexapi.Result, bool) {
		return codexapi.Result{Parts: []codexapi.ContentPart{codexapi.TextPart("shot.png"), picture}}, true
	}
	cfg.Lookup = func(name string) models.Info {
		return models.Info{Slug: name, ContextWindow: 272_000, EffectiveContextWindowPercent: 95, InputModalities: []string{"text", "image"}}
	}
	s := Start(t.Context(), cfg)
	defer func() { _ = s.ShutdownAndWait(context.Background()) }()
	for i := range 6 {
		if done := ended(hears(t, s, "截一张图")); done.Err != nil {
			t.Fatalf("turn %d: %v, after %q", i, done.Err, got)
		}
	}
	at := slices.Index(got, "413")
	if at < 0 || got[at+1] != "summary" {
		t.Fatalf("the server got %q", got)
	}
	if last := textOf(sum.Input[len(sum.Input)-1]); inPictures(sum) != 0 || !strings.Contains(last, "left out is ") || !strings.Contains(last, " pictures. ") {
		t.Errorf("the summary was asked for with %d bytes of pictures: %q", inPictures(sum), last[len(last)-600:])
	}
	if w := s.Model().ResolvedContextWindow(); w != 272_000 {
		t.Errorf("the window is taken for %d: that has nothing to do with bytes", w)
	}
}

// TestRefusedPaste: what the user pasted is by itself more than the server takes, which
// kcodex does not know. That turn cannot go on. The next can: the paste is made short then.
func TestRefusedPaste(t *testing.T) {
	for _, limit := range []int64{25_000, 10_000, 6_000} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			// Less than a quarter of what it got: that is found only if it says so.
			srv := &strict{limit: limit, told: limit < 35_000/4, reply: asksFor(1)}
			s, _ := against(t, srv, 500, window(272_000, 0))
			done := ended(hears(t, s, lines(30_000)))
			if done.Err == nil || !strings.Contains(done.Err.Error(), PartUser) || !slices.Equal(srv.got, []string{"turn refused"}) {
				t.Fatalf("%v, after %q", done.Err, srv.got)
			}
			if done := ended(hears(t, s, "只看第一行")); done.Err != nil {
				t.Errorf("%v, after %q %d", done.Err, srv.got, srv.sizes)
			}
			if n := strings.Count(now(t, s), "只看第一行"); n != 1 {
				t.Errorf("it is there %d times", n)
			}
		})
	}
}
