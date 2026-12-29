package worldstate_test

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/environment"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/toolsearch"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// place is the world of these tests: all there was to tell before Lesson 83,
// and the instructions, which may be others by now, and where there are tools
// to look for (Lesson 84).
type place struct {
	Prompt, User, Rules, Admin string
	Tools                      string // the names of the sources, sorted
	Env                        environment.Context
}

func (p place) sections(items []codexapi.Item) []worldstate.Section {
	return []worldstate.Section{
		worldstate.Instructions(items, fragment.ForModel(p.Prompt)),
		worldstate.Over(fragment.ModelInstructions, fragment.DeveloperInstructions, fragment.ForUser(p.User)),
		from(p.Tools),
		agentsmd.Rules{Dir: p.Env.Cwd, Text: p.Rules},
		p.Env,
		worldstate.Over(fragment.ModelInstructions, fragment.ManagedInstructions, fragment.ForAdmin(p.Admin)),
	}
}

func from(names string) (s toolsearch.Sources) {
	for name := range strings.FieldsSeq(names) {
		s = append(s, codexapi.NamespaceTool(name, "About "+name+"."))
	}
	return s
}

// believed is the world as somebody has it who reads items from the first to
// the last, and knows nothing of how they came to be: a line takes the place
// of the line of the same name, a text of the text before. New instructions go
// over what others added to the ones before, till those say it again.
func believed(items []codexapi.Item) place {
	var p place
	env := map[string]string{}
	for i, it := range items {
		text := it.Content[0].Text
		if i == 0 && it.Role == "developer" && !strings.HasPrefix(text, "<") {
			p.Prompt = text // the first message, without marks
		}
		body := func(open, end string) (string, bool) {
			s, ok := strings.CutPrefix(text, open)
			return strings.TrimSpace(strings.TrimSuffix(s, end)), ok && it.Role != "assistant"
		}
		newest := func(s string) string {
			first, rest, more := strings.Cut(s, "\n\n")
			switch {
			case strings.Contains(first, "no longer apply"):
				return ""
			case more && (strings.Contains(first, "replace all previously") || strings.Contains(first, "replace the previous")):
				return rest
			}
			return s
		}
		if s, ok := body("<model_instructions>", "</model_instructions>"); ok {
			p.Prompt, p.User, p.Admin = newest(s), "", ""
		} else if s, ok := body("<developer_instructions>", "</developer_instructions>"); ok {
			p.User = newest(s)
		} else if s, ok := body("<tools>", "</tools>"); ok {
			p.Tools = "" // a list is all there is
			for line := range strings.Lines(s) {
				if name, ok := strings.CutPrefix(line, "- "); ok {
					name, _, _ = strings.Cut(name, ":")
					p.Tools = strings.TrimSpace(p.Tools + " " + name)
				}
			}
		} else if s, ok := body("<managed_developer_instructions>", "</managed_developer_instructions>"); ok {
			p.Admin = newest(s)
		} else if s, ok := body("# AGENTS.md instructions", "</INSTRUCTIONS>"); ok {
			_, s, _ = strings.Cut(s, "<INSTRUCTIONS>\n")
			p.Rules = newest(s)
		} else if s, ok := body("<environment_context>", "</environment_context>"); ok {
			for line := range strings.Lines(s) {
				name, value, _ := strings.Cut(strings.Trim(strings.TrimSpace(line), "<>"), ">")
				if gone, ok := strings.CutSuffix(name, ` status="unavailable" /`); ok {
					delete(env, gone)
				} else {
					env[name], _, _ = strings.Cut(value, "</")
				}
			}
		}
	}
	p.Env = environment.Context{Cwd: env["cwd"], Shell: env["shell"], OS: env["os"], Date: env["current_date"], Timezone: env["timezone"]}
	return p
}

func pick(r *rand.Rand, of ...string) string { return of[r.IntN(len(of))] }

// change is p with some of it as it was not, or was before.
func (p place) change(r *rand.Rand) place {
	for range r.IntN(4) {
		switch r.IntN(8) {
		case 0:
			p.User = pick(r, "", "写短一点", "写长一点")
		case 1:
			p.Rules = pick(r, "", "用 make 跑测试\n\n别碰 gen/", "用 go test 跑测试")
		case 2:
			p.Admin = pick(r, "", "不连生产库", "只读生产库")
		case 3:
			p.Env.Cwd = pick(r, "/work/shop", "/work/blog")
		case 4:
			p.Env.Date = pick(r, "2031-05-06", "2031-05-07", "")
		case 5:
			p.Env.Timezone = pick(r, "Asia/Tokyo", "UTC", "")
		case 6:
			p.Prompt = pick(r, "", "你是白班。\n\n先问再改", "你是夜班。")
		case 7:
			p.Tools = pick(r, "", "billing", "billing parcels", "parcels")
		}
	}
	return p
}

// TestWorldWalk: whatever happens to the history, once the model is told, who
// reads it knows the world as it is; and nothing is told that they knew.
func TestWorldWalk(t *testing.T) {
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 83))
		world := place{Prompt: "你是白班。\n\n先问再改", Rules: "用 make 跑测试", Env: environment.Context{Cwd: "/work/shop", Shell: "zsh", OS: "macOS", Date: "2031-05-06"}}
		items := []codexapi.Item{fragment.New(fragment.Instructions, world.Prompt)}
		var did []string
		for step := range 30 {
			switch before := world; r.IntN(8) {
			case 0: // taken back to an earlier point
				items = slices.Clone(items[:r.IntN(len(items)+1)])
				did = append(did, fmt.Sprintf("back to %d", len(items)))
			case 1: // the start cut off, and said in short
				from := r.IntN(len(items) + 1)
				items = append([]codexapi.Item{codexapi.UserMessage("前面聊到了哪：在改运费。")}, items[from:]...)
				did = append(did, fmt.Sprintf("cut before %d", from))
			default:
				world = world.change(r)
				did = append(did, fmt.Sprintf("%+v", world))
				if now := worldstate.Tell(items, world.sections(items)...); step > 0 && world == before && len(now) > 0 {
					t.Fatalf("seed %d, step %d: nothing changed, and is told %q\n%s", seed, step, texts(now), strings.Join(did, "\n"))
				}
			}
			items = append(items, worldstate.Tell(items, world.sections(items)...)...)
			if got := believed(items); !reflect.DeepEqual(got, world) {
				t.Fatalf("seed %d, step %d: who reads the history takes the world for\n%+v\nit is\n%+v\n%s", seed, step, got, world, strings.Join(did, "\n"))
			}
			if again := worldstate.Tell(items, world.sections(items)...); len(again) > 0 {
				t.Fatalf("seed %d, step %d: told again %q", seed, step, texts(again))
			}
			items = append(items, codexapi.UserMessage("接着来"))
		}
	}
}

// TestWorldPasts: the three things there are to know of what was told before:
// nothing was, it is known what, or something was and cannot be made out: a
// kcodex of another version put it otherwise. The last counts as told: what is
// said now has to take the place of whatever that was.
func TestWorldPasts(t *testing.T) {
	odd := map[fragment.Kind]string{ // what no kcodex of today says
		fragment.DeveloperInstructions: "v0：写短一点",
		fragment.AgentsMD:              " @ /work/shop\n\n<INSTRUCTIONS>\nv0：用 make 跑测试\n",
		fragment.EnvironmentContext:    "\n  <where>/work/shop</where>\n",
		fragment.ManagedInstructions:   "v0：不连生产库",
		fragment.ModelInstructions:     "v0：你是夜班。",
		fragment.Tools:                 "\nTools: billing\n",
	}
	now := place{Prompt: "你是夜班。", User: "写短一点", Tools: "billing", Rules: "用 make 跑测试", Admin: "不连生产库", Env: environment.Context{Cwd: "/work/shop"}}
	none := place{}
	for i, s := range now.sections(nil) {
		k := s.Kind()
		gone := none.sections(nil)[i]
		items := func(told ...string) (out []codexapi.Item) {
			for _, body := range told {
				out = append(out, fragment.New(k, body))
			}
			return out
		}
		first, _ := fragment.Body(k, worldstate.Tell(nil, s)[0].Content[0].Text)

		if out := worldstate.Tell(nil, gone); len(out) > 0 {
			t.Errorf("%s: there is none and never was, and is told %q", k, texts(out))
		}
		if out := worldstate.Tell(items(first), s); len(out) > 0 {
			t.Errorf("%s: known, and is told again %q", k, texts(out))
		}
		out := worldstate.Tell(items(first), gone)
		if len(out) != 1 || !strings.Contains(out[0].Content[0].Text, "no longer appl") && !strings.Contains(out[0].Content[0].Text, "unavailable") && !strings.Contains(out[0].Content[0].Text, "\nNone.\n") {
			t.Errorf("%s: there was one, there is none any more: told %q", k, texts(out))
		}

		out = worldstate.Tell(items(odd[k]), s)
		if len(out) != 1 {
			t.Fatalf("%s: told %q after something that cannot be made out", k, texts(out))
		}
		body, _ := fragment.Body(k, out[0].Content[0].Text)
		if k != fragment.EnvironmentContext && !strings.Contains(body, "replace all previously provided") && !strings.Contains(body, "replace the previous") && !strings.Contains(body, "supersedes earlier") {
			t.Errorf("%s: told %q, which does not say that it takes the place of what was told before", k, body)
		}
		if again := worldstate.Tell(items(odd[k], body), s); len(again) > 0 {
			t.Errorf("%s: told again %q", k, texts(again))
		}
		if out := worldstate.Tell(items(odd[k]), gone); k != fragment.EnvironmentContext && len(out) != 1 {
			t.Errorf("%s: something was told that cannot be made out, and there is none now: told %q", k, texts(out))
		}
	}
}
