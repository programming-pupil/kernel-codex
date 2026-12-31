package promptcache

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

func usage(in, read, written int) *codexapi.Usage {
	u := &codexapi.Usage{InputTokens: in}
	u.InputTokensDetails.CachedTokens, u.InputTokensDetails.CacheWriteTokens = read, written
	return u
}

func msg(role, text string) codexapi.Item {
	if role == "assistant" {
		return codexapi.Item{Type: "message", Role: role, Content: []codexapi.ContentPart{{Type: "output_text", Text: text}}}
	}
	return say(role, text)
}

// TestBreakpoint: where what is kept of a request ends.
func TestBreakpoint(t *testing.T) {
	dev, user, model := say("developer", "说明"), say("user", "问"), msg("assistant", "答")
	tools := codexapi.Item{Type: "additional_tools", Role: "developer"}
	update := codexapi.ConfigurationUpdate("high")
	for _, tt := range []struct {
		name  string
		input []codexapi.Item
		want  int
	}{
		{"nothing", nil, 0},
		{"the opening alone", []codexapi.Item{tools, dev}, 2},
		{"the first message", []codexapi.Item{tools, dev, user}, 3},
		{"the model's answer is no place", []codexapi.Item{dev, user, model}, 2},
		{"after the last of two outputs", []codexapi.Item{dev, user, call("1"), call("2"), output("1", "a"), output("2", "b")}, 6},
		{"a developer's message later on is no place", []codexapi.Item{dev, user, call("1"), output("1", "a"), dev}, 4},
		{"nor is a change of effort", []codexapi.Item{dev, user, update}, 2},
		{"a custom tool's output", []codexapi.Item{dev, user, {Type: "custom_tool_call"}, {Type: "custom_tool_call_output"}}, 4},
	} {
		if got := Breakpoint(tt.input); got != tt.want {
			t.Errorf("%s: %d, want %d", tt.name, got, tt.want)
		}
	}
}

// TestTrailAsMeasured: the requests Lesson 77 sent, and what the server
// said it read of each: the Trail says so before.
func TestTrailAsMeasured(t *testing.T) {
	tools := codexapi.Item{Type: "additional_tools", Role: "developer"}
	opening := []codexapi.Item{tools, say("developer", "你是跑堂。")}
	r1 := append(slices.Clip(opening), say("user", "今天有什么？"))
	r2 := append(slices.Clip(r1), msg("assistant", "有鱼。"), say("user", "查一下库存"))
	r3 := append(slices.Clip(r2), call("1"), output("1", "3 条"))
	middle := slices.Clone(r3)
	middle[3] = msg("assistant", "有虾。")
	longer := slices.Clone(r3)
	longer[6] = output("1", "3 条\n完")

	key := func(k string, input []codexapi.Item) codexapi.ResponsesRequest {
		r := request(input...)
		r.Tools, r.PromptCacheKey = nil, k
		return r
	}
	for _, tt := range []struct {
		name        string
		req         codexapi.ResponsesRequest
		u           *codexapi.Usage
		from, items int
		broke       bool
	}{
		{"R1", key("a", r1), usage(2178, 0, 2175), 0, 0, false},
		{"R2", key("a", r2), usage(2865, 2175, 687), 1, 3, false},
		{"R3", key("a", r3), usage(3317, 2862, 452), 2, 5, false},
		{"a word in the middle", key("a", middle), usage(3317, 2175, 1139), 1, 3, true},
		{"the last output longer", key("a", longer), usage(3326, 2862, 461), 2, 5, true},
		{"R3 again", key("a", r3), usage(3317, 3314, 0), 3, 7, true},
		{"another key", key("b", r3), usage(3317, 0, 3314), 0, 0, true},
	} {
		// Each is held against R1, R2 and R3, as far as they were sent.
		var tr Trail
		for i, past := range []struct {
			input []codexapi.Item
			in    int
		}{{r1, 2178}, {r2, 2865}, {r3, 3317}} {
			if tt.name == []string{"R1", "R2", "R3"}[i] {
				break
			}
			tr.Replied(key("a", past.input), usage(past.in, 0, 0))
		}
		if tt.name == "R3 again" { // after the one with the longer output: back to what it was
			tr.Replied(key("a", longer), usage(3326, 0, 0))
		}
		s := tr.Next(tt.req)
		if s.From != tt.from || s.Items != tt.items || s.Broke != tt.broke {
			t.Errorf("%s: from request %d, %d items, broke %t; want %d, %d, %t", tt.name, s.From, s.Items, s.Broke, tt.from, tt.items, tt.broke)
		}
		if v := s.Judge(tt.u); v != Expected {
			t.Errorf("%s: %d tokens read, %d to %d expected: verdict %d", tt.name, tt.u.InputTokensDetails.CachedTokens, s.Least, s.Most, v)
		}
	}
}

// TestReached: whichever item of a long conversation is another than it was, the
// next one is read from the cache up to where a Trail says that it is. Lesson 101.
func TestReached(t *testing.T) {
	var tr Trail
	r := request(say("developer", "说明"), say("user", "看一下"))
	for i := range 30 {
		tr.Replied(r, usage(2_000+100*i, 0, 0))
		id := string(rune('a' + i))
		r.Input = append(slices.Clip(r.Input), call(id), output(id, "有"))
		if i%7 == 3 {
			tr.Replied(r, usage(2_050+100*i, 0, 0))
			r.Input = append(r.Input, msg("assistant", "看完了。"), say("user", "再看"))
		}
	}
	far, near := 0, 0
	for i := 1; i < len(r.Input)-1; i++ { // the last one is new
		next := r
		next.Input = slices.Clone(r.Input)
		next.Input[i] = say("assistant", "改了")
		if isOutput(r.Input[i]) {
			next.Input[i] = output(r.Input[i].CallID, "没了")
		} else if r.Input[i].Role == "user" {
			next.Input[i] = say("user", "别看")
		}
		got, want := Reached(next.Input, i), tr.Next(next).Items
		if got != want {
			t.Errorf("item %d: up to %d, want %d", i, got, want)
		}
		if want == 1 {
			far++
		} else {
			near++
		}
	}
	if far < 10 || near < 10 {
		t.Errorf("%d too far back, %d not: the test tells little", far, near)
	}
}

// TestTrailOpening: two sessions that start alike and ask different things.
// The second may have the opening from the first; if it does not, the trail
// says the server had less.
func TestTrailOpening(t *testing.T) {
	var tr Trail
	tr.Replied(request(say("developer", "说明"), say("user", "甲")), usage(2002, 0, 1999))
	s := tr.Next(request(say("developer", "说明"), say("user", "乙")))
	if s.From != 1 || s.Items != 1 || s.Most != 0 || !s.Broke {
		t.Errorf("%+v: want the opening of request 1, and no word of how long it is", s)
	}
	if v := s.Judge(usage(1994, 1728, 263)); v != Expected {
		t.Errorf("1,728 read: %d", v)
	}
	if v := s.Judge(usage(2005, 0, 2002)); v != Less {
		t.Errorf("nothing read: %d", v)
	}
}

// TestTrailBounds: what is known of how long a beginning is, when the
// request it comes from had a developer's message after its breakpoint;
// that nothing short is kept; that a request is not looked up far back; that
// a setting that does no harm does none.
func TestTrailBounds(t *testing.T) {
	first := []codexapi.Item{say("developer", "说明"), say("user", "问")}
	timed := append(slices.Clip(first), say("developer", "现在 10:30"))
	next := append(slices.Clip(timed), msg("assistant", "答"), say("user", "再问"))

	var tr Trail
	tr.Replied(request(timed...), usage(2000, 0, 1960))
	s := tr.Next(request(next...))
	if s.Items != 2 || s.Most != 2000 || s.Least > 1960 || s.Least < 1800 {
		t.Errorf("%+v: want 2 items, 1,960 tokens within bounds", s)
	}
	for read, want := range map[int]Verdict{1960: Expected, 0: Less, 1024: Less, 2300: More} {
		if v := s.Judge(usage(2100, read, 0)); v != want {
			t.Errorf("%d read: verdict %d, want %d", read, v, want)
		}
	}

	tr = Trail{}
	tr.Replied(request(first...), usage(800, 0, 0))
	if s := tr.Next(request(next...)); !s.Short || s.Judge(usage(900, 0, 0)) != Expected {
		t.Errorf("%+v: 800 tokens are not kept", s)
	}

	tr = Trail{}
	tr.Replied(request(first...), usage(2000, 0, 1997))
	many := slices.Clone(first)
	for range lookBack {
		many = append(many, say("user", "还有"))
	}
	if s := tr.Next(request(many...)); s.Items != 2 {
		t.Errorf("%d messages on: %+v, want them all", lookBack, s)
	}
	if s := tr.Next(request(append(many, say("user", "还有"))...)); s.Items != 1 || !s.Broke {
		t.Errorf("%d messages on: %+v, want the opening only", lookBack+1, s)
	}

	// One output more, right after the last: the place between the two is
	// no longer the end of a message, as when a word is added to one.
	tr = Trail{}
	run := append(slices.Clip(first), call("1"), call("2"), output("1", "a"))
	tr.Replied(request(run...), usage(2000, 0, 1997))
	if s := tr.Next(request(append(run, output("2", "b"))...)); s.Items != 1 || !s.Broke {
		t.Errorf("an output added to a run of them: %+v, want the opening only", s)
	}

	tr = Trail{}
	tr.Replied(request(first...), usage(2000, 0, 1997))
	none := request(next...)
	none.ToolChoice = &codexapi.ToolChoice{Mode: "none"}
	if s := tr.Next(none); s.Items != 2 || s.Broke || len(s.Diff.Settings) != 1 {
		t.Errorf("with tool_choice none: %+v, want the same as without", s)
	}
	other := request(next...)
	other.Reasoning = &codexapi.Reasoning{Effort: "high"}
	if s := tr.Next(other); s.Items != 0 || !s.Broke {
		t.Errorf("with another effort: %+v, want nothing", s)
	}
}

// TestBreaks: what another value of each field of the request does to the
// cache. A field a later lesson adds is not here: try it, and say.
func TestBreaks(t *testing.T) {
	breaks := map[string]bool{
		"model": true, "tools": true, "parallel_tool_calls": true, "reasoning": true, "text": true,
		"service_tier": true, "prompt_cache_key": true, "responses_lite": true,
		"tool_choice": false, "prompt_cache_options": false, "stream": false, "store": false, "previous_response_id": false,
	}
	for _, name := range []string{"input", "client_metadata", "access_programs"} { // no setting: Compare leaves them out
		if !slices.Contains(notCompared, name) {
			t.Errorf("%s is compared", name)
		}
	}
	typ := reflect.TypeFor[codexapi.ResponsesRequest]()
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if name == "-" || slices.Contains([]string{"input", "client_metadata", "access_programs"}, name) {
			continue
		}
		if slices.Contains(notCompared, name) {
			t.Errorf("%s is not compared", name)
		}
		want, ok := breaks[name]
		if !ok {
			t.Errorf("does another %s break the cache?", name)
		} else if Breaks(name) != want {
			t.Errorf("Breaks(%q) = %t", name, !want)
		}
	}
}

// TestBilled: the sums of the guide, and of the lesson.
func TestBilled(t *testing.T) {
	for _, tt := range []struct {
		model, ttl string
		u          *codexapi.Usage
		want       float64
	}{
		{"gpt-6-luna", "", usage(3317, 2862, 452), 3 + 286.2 + 565},
		{"gpt-6-luna", TTL12h, usage(1731, 0, 1728), 3 + 4320},
		{"gpt-6.2-sol", "", usage(1003, 1000, 0), 3 + 50},
		{"gpt-5.5", "", usage(1000, 0, 0), 1000},
	} {
		if got := RatesOf(tt.model, tt.ttl).Billed(tt.u); got < tt.want-0.001 || got > tt.want+0.001 {
			t.Errorf("%s %s: %v, want %v", tt.model, tt.ttl, got, tt.want)
		}
	}
}
