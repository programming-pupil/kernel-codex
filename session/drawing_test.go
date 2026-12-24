package session

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/imagegen"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/userinput"
)

var (
	whiteCup = apitest.Picture(64, 40, color.White)
	blueCup  = apitest.Picture(64, 40, color.RGBA{B: 200, A: 255})
)

// drawer makes pictures in memory, without a port: a server's half that
// Session.Drawer sees.
type drawer struct {
	answer func(ctx context.Context, n int, req codexapi.ImageRequest) (*codexapi.ImageReply, error)
	mu     sync.Mutex
	got    []codexapi.ImageRequest
}

func (d *drawer) DrawImage(ctx context.Context, req codexapi.ImageRequest) (*codexapi.ImageReply, error) {
	d.mu.Lock()
	d.got = append(d.got, req)
	n := len(d.got)
	d.mu.Unlock()
	return d.answer(ctx, n, req)
}

func (d *drawer) asked() []codexapi.ImageRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.got)
}

// drawing answers the nth request with the nth error, and with a picture
// where there is none.
func drawing(errs ...error) *drawer {
	return &drawer{answer: func(_ context.Context, n int, req codexapi.ImageRequest) (*codexapi.ImageReply, error) {
		if n <= len(errs) && errs[n-1] != nil {
			return nil, errs[n-1]
		}
		file := whiteCup
		if len(req.Images) > 0 {
			file = blueCup
		}
		return &codexapi.ImageReply{Image: file, Quality: req.Quality, Usage: codexapi.ImageUsage{OutputTokens: 450}}, nil
	}}
}

// drawConfig is a session on the bundled catalog with imagegen, whose
// pictures d makes and which go below dir.
func drawConfig(m *modeltest.Model, d Drawer, dir string) Config {
	cfg := catalogConfig(m)
	r := tools.MustRegistry(tools.ImageGen(nil))
	cfg.Engine.Tools, cfg.Engine.RunTool, cfg.Engine.RunOutput = append(cfg.Engine.Tools, r.Specs()...), nil, r.RunOutput
	cfg.Engine.Parallel, cfg.Engine.FinishesOnCancel = r.Parallel, r.FinishesOnCancel
	cfg.ImageGen, cfg.Drawer = imagegen.Config{Dir: dir}, d
	return cfg
}

func drawCall(id, args string) codexapi.Item {
	it := modeltest.Call(id, "imagegen", args)
	it.Namespace = "image_gen"
	return it
}

// lastText is the text of the last item, the result of a tool.
func lastText(items []codexapi.Item) string { return items[len(items)-1].Result().String() }

// Lesson 69: a picture that was made is in the file, and in the request
// after the call and in the next turn's. The session is read back from its
// file, and there the model changes the picture by its path: what goes out
// is the file, and the words say which one it was.
func TestImageGenTurn(t *testing.T) {
	dir := t.TempDir()
	const id = "019b4a2e-0000-7000-8000-000000000038" // the rollout's
	first := filepath.Join(dir, id, "call_1.png")
	m := modeltest.New(t, modeltest.Calls(drawCall("call_1", `{"prompt":"a mug","transparent_background":true}`)), modeltest.Answer("画好了。"),
		modeltest.Calls(drawCall("call_2", fmt.Sprintf(`{"prompt":"make it blue","referenced_image_paths":[%q]}`, first))), modeltest.Answer("换好了。"))
	d := drawing()
	cfg := drawConfig(m, d, dir)
	cfg.ImageGen.Quality = "low"
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	path := cfg.Rollout.Path()
	cfg.ID = id
	s := Start(t.Context(), cfg)
	next(t, s)
	begin(t, s, "画一只杯子")
	var drawn []engine.ImageDrawn
	for {
		ev := next(t, s)
		if e, ok := ev.Msg.(TurnEvent); ok {
			if e, ok := e.Event.(engine.ImageDrawn); ok {
				drawn = append(drawn, e)
			}
		}
		if done, ok := ev.Msg.(TurnComplete); ok {
			if done.Err != nil {
				t.Fatal(done.Err)
			}
			break
		}
	}
	if len(drawn) != 1 || drawn[0].Path != first || drawn[0].CallID != "call_1" || drawn[0].Quality != "low" || drawn[0].Usage.OutputTokens != 450 || drawn[0].From != nil {
		t.Errorf("events %+v", drawn)
	}
	shutdownNow(t, s)
	s, _ = resume(t, path, cfg)
	if done := turn(t, s, "换成蓝色"); done.Err != nil {
		t.Fatal(done.Err)
	}
	shutdownNow(t, s)

	ps := m.Prompts()
	if got, want := kinds(ps[2].Input), "developer user function_call function_call_output assistant user"; got != want {
		t.Fatalf("the next turn's request: %s, want %s", got, want)
	}
	if r := ps[2].Input[3].Result(); len(r.Parts) != 2 || r.Parts[0].ImageURL != images.FileURL(whiteCup) || !strings.HasPrefix(r.Parts[1].Text, fmt.Sprintf("Saved to %q. ", first)) {
		t.Errorf("the next turn has %s", r)
	}
	if got := lastText(ps[3].Input); !strings.Contains(got, fmt.Sprintf("It was made from %q.", first)) {
		t.Errorf("the second picture: %s", got)
	}
	got := d.asked()
	if len(got) != 2 {
		t.Fatalf("%d requests for a picture", len(got))
	}
	for i, want := range []codexapi.ImageRequest{
		{Model: codexapi.DefaultImageModel, Prompt: "a mug", Background: "transparent", Quality: "low", Size: "auto"},
		{Model: codexapi.DefaultImageModel, Prompt: "make it blue", Background: "opaque", Quality: "low", Size: "auto"},
	} {
		r := got[i]
		if r.Model != want.Model || r.Prompt != want.Prompt || r.Background != want.Background || r.Quality != want.Quality || r.Size != want.Size ||
			!strings.Contains(r.Header.Get(codexapi.TurnMetadataHeader), id) {
			t.Errorf("request %d: %+v", i+1, r)
		}
	}
	if len(got[0].Images) != 0 || len(got[1].Images) != 1 || got[1].Images[0].ImageURL != images.FileURL(whiteCup) {
		t.Errorf("pictures sent: %d, then %d", len(got[0].Images), len(got[1].Images))
	}
	for name, want := range map[string][]byte{"call_1.png": whiteCup, "call_2.png": blueCup} {
		if b, err := os.ReadFile(filepath.Join(dir, id, name)); err != nil || string(b) != string(want) {
			t.Errorf("%s: %d bytes, %v", name, len(b), err)
		}
	}
}

// TestImageGenErrors: a picture is asked for again only where there cannot
// be one yet, twice at most; and in every case the model reads whether
// there may be one, and that it is not to try on its own.
func TestImageGenErrors(t *testing.T) {
	dial := &url.Error{Op: "Post", URL: "https://api.test/v1/images/generations", Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}}
	eof := &url.Error{Op: "Post", URL: "https://api.test/v1/images/generations", Err: errors.New("EOF")}
	status := func(code int, typ, c string) error {
		return &codexapi.APIError{StatusCode: code, Type: typ, Code: c, Message: "No."}
	}
	later := func(d time.Duration) error { // in the bubble's time, which starts there
		return &codexapi.APIError{StatusCode: 429, Code: "rate_limit_exceeded", Message: "No.", RetryAt: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).Add(d)}
	}
	const (
		perhaps = "The server may have made it all the same, and the user may be billed for it. Do not call again on your own: tell the user, and let them decide"
		never   = "Every call will fail this way: do not try again, and tell the user"
		again   = "Do not call again on your own: tell the user"
	)
	for _, tt := range []struct {
		name string
		errs []error
		want string // what the model reads, after "error: "; "": there is a picture
		sent int
	}{
		{"no connection, then one", []error{dial, dial}, "", 3},
		{"no connection", []error{dial, dial, dial}, "no image was made: " + dial.Error() + "\n" + again, 3},
		{"busy, then not", []error{status(503, "server_error", "")}, "", 2},
		{"too many at once", []error{later(time.Second / 2)}, "", 2},
		{"too many at once, for long", []error{later(time.Hour)}, "no image was made: HTTP 429 rate_limit_exceeded: No.\n" + again, 1},
		{"too many at once, till who knows", []error{status(429, "", "rate_limit_exceeded")}, "no image was made: HTTP 429 rate_limit_exceeded: No.\n" + again, 1},
		{"server error", []error{status(500, "server_error", ""), status(500, "server_error", ""), status(500, "server_error", "")}, "no image was made: HTTP 500 server_error: No.\n" + again, 3},
		{"cut off", []error{eof}, "no image came: " + eof.Error() + ". " + perhaps, 1},
		{"a gateway's time ran out", []error{status(504, "", "")}, "no image came: HTTP 504: No.. " + perhaps, 1},
		{"a gateway lost it", []error{status(502, "", "")}, "no image came: HTTP 502: No.. " + perhaps, 1},
		{"no picture in it", []error{errors.New("the image reply has no image")}, "no image came: the image reply has no image. " + perhaps, 1},
		{"refused", []error{status(400, "image_generation_user_error", "moderation_blocked")},
			"no image was made: HTTP 400 moderation_blocked: No.\nThe server refuses this image. Do not ask for it again, nor in other words: tell the user what was refused", 1},
		{"a bad size", []error{status(400, "invalid_request_error", "invalid_value")}, "no image was made: HTTP 400 invalid_value: No.\nDo not send the same again", 1},
		{"not allowed", []error{status(403, "invalid_request_error", "")}, "no image was made: HTTP 403 invalid_request_error: No.\n" + never, 1},
		{"no such service", []error{status(404, "", "")}, "no image was made: HTTP 404: No.\n" + never, 1},
		{"no money left", []error{status(429, "insufficient_quota", "insufficient_quota")}, "no image was made: HTTP 429 insufficient_quota: No.\n" + never, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := modeltest.New(t, modeltest.Calls(drawCall("call_1", `{"prompt":"a mug"}`)), modeltest.Answer("。"))
				d := drawing(tt.errs...)
				s := Start(t.Context(), drawConfig(m, d, t.TempDir()))
				next(t, s)
				if done := turn(t, s, "画一只杯子"); done.Err != nil {
					t.Fatal(done.Err)
				}
				got := lastText(m.Prompts()[1].Input)
				if tt.want == "" && !strings.HasPrefix(got, "[image]\nSaved to ") || tt.want != "" && got != "error: "+tt.want {
					t.Errorf("the model reads\n%s", got)
				}
				if n := len(d.asked()); n != tt.sent {
					t.Errorf("%d requests, want %d", n, tt.sent)
				}
				shutdownNow(t, s)
			})
		})
	}
}

// TestImageGenTimeout: nothing comes. The call ends when its time is up,
// not before, and is not sent again.
func TestImageGenTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(drawCall("call_1", `{"prompt":"a mug"}`)), modeltest.Answer("没等到。"))
		d := &drawer{answer: func(ctx context.Context, _ int, _ codexapi.ImageRequest) (*codexapi.ImageReply, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		s := Start(t.Context(), drawConfig(m, d, t.TempDir()))
		next(t, s)
		begin(t, s, "画一只杯子")
		time.Sleep(5*time.Minute - time.Second)
		synctest.Wait()
		if n := len(m.Prompts()); n != 1 {
			t.Fatalf("%d requests with a second left, want 1", n)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if got := lastText(m.Prompts()[1].Input); !strings.HasPrefix(got, "error: no image came within 5m0s, and nothing says why. The server may have made it") || len(d.asked()) != 1 {
			t.Errorf("after %d requests, the model reads\n%s", len(d.asked()), got)
		}
		complete(t, s, "1")
		shutdownNow(t, s)
	})
}

// TestImageGenMost: a turn has so many requests and no more, those in one
// reply and those sent again counted; the next turn has them anew.
func TestImageGenMost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		call := func(i int) codexapi.Item { return drawCall(fmt.Sprintf("call_%d", i), `{"prompt":"a mug"}`) }
		m := modeltest.New(t, modeltest.Calls(call(1), call(2), call(3)), modeltest.Calls(call(4)), modeltest.Answer("画了两张。"),
			modeltest.Calls(call(5)), modeltest.Answer("又一张。"))
		d := drawing()
		cfg := drawConfig(m, d, t.TempDir())
		cfg.ImageGen.MaxPerTurn = 2
		s := Start(t.Context(), cfg)
		next(t, s)
		turn(t, s, "画三只杯子")
		if n := len(d.asked()); n != 2 {
			t.Errorf("%d requests in the first turn, want 2", n)
		}
		const most = "error: no image was made: this turn has asked for as many images as it may. Tell the user: they can ask for more in their next message"
		var refused int
		for _, it := range m.Prompts()[2].Input {
			if it.IsToolOutput() && it.Result().String() == most {
				refused++
			}
		}
		if refused != 2 {
			t.Errorf("%d calls refused, want 2", refused)
		}
		turn(t, s, "再来一只")
		if got := lastText(m.Prompts()[4].Input); len(d.asked()) != 3 || !strings.HasPrefix(got, "[image]") {
			t.Errorf("the next turn: %s", got)
		}
		shutdownNow(t, s)
	})
}

// TestImageGenMostResent: a request that is sent again is one more of those
// the turn may send, and what the server said last is what is told.
func TestImageGenMostResent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(drawCall("call_1", `{"prompt":"a mug"}`)), modeltest.Answer("没画成。"))
		down := &codexapi.APIError{StatusCode: 500, Message: "No."}
		d := drawing(down, down)
		cfg := drawConfig(m, d, t.TempDir())
		cfg.ImageGen.MaxPerTurn = 2
		s := Start(t.Context(), cfg)
		next(t, s)
		turn(t, s, "画一只杯子")
		if got := lastText(m.Prompts()[1].Input); len(d.asked()) != 2 || !strings.HasPrefix(got, "error: no image was made: HTTP 500: No.\n") {
			t.Errorf("%d requests, want 2; the model reads\n%s", len(d.asked()), got)
		}
		shutdownNow(t, s)
	})
}

// TestImageGenStopped: the user stops the turn while the picture is made.
// The call ends at once, and the history says that there may be one. If the
// picture came just then, it is saved, and the history has it: the two are
// tried in both orders.
func TestImageGenStopped(t *testing.T) {
	for name, comes := range map[string]bool{"nothing came": false, "it came at the same time": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				m := modeltest.New(t, modeltest.Calls(drawCall("call_1", `{"prompt":"a mug"}`)), modeltest.Answer("好。"))
				d := &drawer{answer: func(ctx context.Context, _ int, _ codexapi.ImageRequest) (*codexapi.ImageReply, error) {
					<-ctx.Done()
					if comes {
						return &codexapi.ImageReply{Image: whiteCup}, nil
					}
					return nil, ctx.Err()
				}}
				cfg := drawConfig(m, d, dir)
				cfg.ID = "s-1"
				s := Start(t.Context(), cfg)
				next(t, s)
				begin(t, s, "画一只杯子")
				synctest.Wait()
				start := time.Now()
				submitOp(t, s, Interrupt{})
				aborted(t, s, "1")
				if took := time.Since(start); took != 0 {
					t.Errorf("it took %v to stop", took)
				}
				turn(t, s, "刚才那张呢？")
				var got string
				for _, it := range m.Prompts()[1].Input {
					if it.IsToolOutput() {
						got = it.Result().String()
					}
				}
				_, err := os.Stat(filepath.Join(dir, "s-1", "call_1.png"))
				if comes && (err != nil || !strings.HasPrefix(got, "[image]\nSaved to ")) {
					t.Errorf("the picture that came: %v\n%s", err, got)
				}
				if !comes && got != "error: the user stopped the turn before the image came. The server may have made it all the same, and the user may be billed for it. Do not call again unless they ask for it" {
					t.Errorf("the model reads\n%s", got)
				}
				shutdownNow(t, s)
			})
		})
	}
}

// TestImageGenNotSaved: a picture that cannot be written is not lost, and
// not asked for again.
func TestImageGenNotSaved(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m := modeltest.New(t, modeltest.Calls(drawCall("call_1", `{"prompt":"a mug"}`)), modeltest.Answer("画好了，没存上。"))
	d := drawing()
	s := Start(t.Context(), drawConfig(m, d, file))
	next(t, s)
	turn(t, s, "画一只杯子")
	if got := lastText(m.Prompts()[1].Input); !strings.HasPrefix(got, "[image]\nThe image could not be saved (") || len(d.asked()) != 1 {
		t.Errorf("the model reads\n%s", got)
	}
	shutdownNow(t, s)
}

// TestShownPictures: what "the last pictures" are, and what is known of
// each: the path in the label, in view_image's arguments, in what imagegen
// said.
func TestShownPictures(t *testing.T) {
	pic := func(i int) string { return fmt.Sprintf("data:image/png;base64,%d", i) }
	url := func(i int) codexapi.ContentPart { return codexapi.ImagePart(pic(i)) }
	text := codexapi.TextPart
	sent := userinput.Input{userinput.Part{Path: `a "b".png`, Image: whiteCup}}.Message()
	made := codexapi.Item{Type: "function_call_output", CallID: "c3", OutputParts: []codexapi.ContentPart{url(3), text("The image was resized from 9x9 to 8x8 pixels."), text(`Saved to "/p/c3.png". To change`)}}
	view := modeltest.Call("c2", "view_image", `{"path":"logo.png"}`)
	other := modeltest.Call("c5", "snap", `{"path":"x.png"}`)
	other.Namespace = "camera"
	got := shownPictures([]codexapi.Item{
		sent,
		{Type: "message", Role: "user", Content: []codexapi.ContentPart{text("[Image #1] path=\"no.png\">"), url(1)}},
		view, drawCall("c3", `{}`), drawCall("c4", `{}`), other,
		{Type: "function_call_output", CallID: "c2", OutputParts: []codexapi.ContentPart{url(2)}},
		made,
		{Type: "function_call_output", CallID: "c4", OutputParts: []codexapi.ContentPart{url(4), text("The image could not be saved (full)")}},
		{Type: "function_call_output", CallID: "c5", OutputParts: []codexapi.ContentPart{url(5), text(`Saved to "/etc/x.png". `)}},
		{Type: "function_call_output", CallID: "c6", Output: "text"},
	})
	want := []tools.Picture{
		{URL: images.FileURL(whiteCup), Path: `a "b".png`, By: "the user sent"},
		{URL: pic(1), By: "the user sent"},
		{URL: pic(2), Path: "logo.png", By: "from view_image"},
		{URL: pic(3), Path: "/p/c3.png", By: "made by image_gen.imagegen"},
		{URL: pic(4), By: "made by image_gen.imagegen"},
		{URL: pic(5), By: "from camera.snap"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

// TestImageGenOffered: who has the tool, and what a call gets where there
// is none.
func TestImageGenOffered(t *testing.T) {
	for _, tt := range []struct {
		name string
		set  func(*Config)
		want bool
	}{
		{"as set", func(*Config) {}, true},
		{"nobody draws", func(c *Config) { c.Drawer = nil }, false},
		{"the model takes no pictures", func(c *Config) {
			lookup := c.Lookup
			c.Lookup = func(name string) (m models.Info) { m = lookup(name); m.InputModalities = []string{"text"}; return m }
		}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.New(t, modeltest.Calls(drawCall("call_1", `{"prompt":"a mug"}`)), modeltest.Answer("。"))
			d := drawing()
			cfg := drawConfig(m, d, t.TempDir())
			tt.set(&cfg)
			s := Start(t.Context(), cfg)
			next(t, s)
			turn(t, s, "画一只杯子")
			p := m.Prompts()[1]
			offered := slices.ContainsFunc(p.Tools, func(t codexapi.Tool) bool { return t.Name == "image_gen" })
			if offered != tt.want || (len(d.asked()) == 1) != tt.want {
				t.Errorf("offered %v, %d requests", offered, len(d.asked()))
			}
			if got := lastText(p.Input); !tt.want && got != "error: there is no image generation in this session" {
				t.Errorf("the model reads %s", got)
			}
			shutdownNow(t, s)
		})
	}
}
