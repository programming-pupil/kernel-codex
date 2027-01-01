//go:build unix

package promptcache_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/internal/gittest"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/session"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/usershell/shelltest"
)

// Lesson 77: a session only ever adds at the end of what it sent. The
// lessons before it each held to that in a test of their own; this is all
// that can happen between two requests, in one place, on the bytes that go
// out. A lesson that adds to it adds a row. One that adds a thing for kcodex
// to say (fragment.Kind) and no row fails TestPrefix.

// scene is a session, and the server it talks to.
type scene struct {
	t       *testing.T
	api     *apitest.Server
	cfg     kcodex.Config // the agent's
	agent   *kcodex.Agent
	session *kcodex.Session
	dir     string // where its files are kept
}

func (s *scene) say(words string) {
	s.t.Helper()
	if _, err := s.session.Run(s.t.Context(), words, nil); err != nil {
		s.t.Fatal(err)
	}
}

func (s *scene) set(u kcodex.SettingsUpdate) {
	s.t.Helper()
	if _, err := s.session.UpdateSettings(s.t.Context(), u); err != nil {
		s.t.Fatal(err)
	}
}

func (s *scene) goOn(next *kcodex.Session, err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { _ = next.Close() }) // before its files are removed
	s.session = next
}

// reopen closes the session, and resumes it in another agent, with the config
// as change leaves it.
func (s *scene) reopen(change func(*kcodex.Config)) {
	s.t.Helper()
	path := s.session.RolloutPath()
	if err := s.session.Close(); err != nil {
		s.t.Fatal(err)
	}
	change(&s.cfg)
	var err error
	if s.agent, err = kcodex.New(s.cfg); err != nil {
		s.t.Fatal(err)
	}
	saved, err := rollout.Open(path, s.dir)
	if err != nil {
		s.t.Fatal(err)
	}
	s.goOn(s.agent.Resume(s.t.Context(), saved))
}

// while runs a turn, and do once a reply of it is on its way. If do stops the
// turn (ctx), the reply stays where it is and ends with its request: let go, it
// might be read to its end before the session hears of the stop.
func (s *scene) while(ctx context.Context, words string, g *modeltest.Gate, do func()) error {
	ended := make(chan error, 1)
	go func() {
		_, err := s.session.Run(ctx, words, nil)
		ended <- err
	}()
	g.Wait(s.t)
	do()
	if ctx.Err() == nil {
		g.Open()
	}
	return <-ended
}

// ticking is a clock a step on each time it is asked, a minute; it stops for
// good after n times.
type ticking struct {
	at   *time.Time
	n    *int
	step time.Duration
}

func (c ticking) Now() (time.Time, error) {
	if *c.n--; *c.n < 0 {
		return time.Time{}, errors.New("the clock has stopped")
	}
	*c.at = c.at.Add(c.step)
	return *c.at, nil
}
func (c ticking) Sleep(context.Context, time.Duration) error { return nil }

func clock(n int) ticking {
	at := time.Date(2031, 5, 6, 7, 0, 0, 0, time.UTC)
	return ticking{&at, &n, time.Minute}
}

// toLookFor is a namespace of the program's own, of one tool to look for.
func toLookFor(name string) kcodex.DynamicTool {
	f := stock("How much is left.")
	f.DeferLoading = true
	return kcodex.DynamicNamespace(name, "The "+name+".", f)
}

// stock is a tool of the program's own, for one session.
func stock(says string) kcodex.DynamicTool {
	return kcodex.DynamicFunction("stock", says, `{"type":"object","properties":{},"additionalProperties":false}`)
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(id string) codexapi.Item {
	return modeltest.Call(id, "read_file", `{"path":"menu.txt"}`)
}

func run(id, command string) codexapi.Item {
	return modeltest.Call(id, "exec_command", fmt.Sprintf(`{"cmd":%q}`, command))
}

// used is r, which says that the conversation has n tokens by now.
func used(n int, r modeltest.Reply) modeltest.Reply {
	return r.Completing(func(c *codexapi.Completed) {
		c.Usage = &codexapi.Usage{InputTokens: n - 10, OutputTokens: 10, TotalTokens: n}
	})
}

func stockCalls(n int) (rs []modeltest.Reply) {
	for i := range n {
		rs = append(rs, modeltest.Calls(modeltest.Call(fmt.Sprint("s", i), "stock", `{}`)))
	}
	return rs
}

func answers(n int) []modeltest.Reply {
	var out []modeltest.Reply
	for range n {
		out = append(out, modeltest.Answer("好。"))
	}
	return out
}

// drawsProgress has exec_command run what draws its progress over and over, and
// then says the same 60 times.
const drawsProgress = `{"cmd":"i=1; while [ $i -le 70 ]; do printf '\\r%d of 70' $i; i=$((i+1)); done; echo; i=0; while [ $i -lt 60 ]; do echo bye; i=$((i+1)); done","yield_time_ms":30000}`

// fillsTheScreen has exec_command run a program that draws on the whole screen, and goes on
// until a key is typed.
const fillsTheScreen = `{"cmd":"stty raw -echo; printf '\\033[?1049h\\033[H\\033[2J\\033[7mopen\\033[m\\033[2;1Hclosed'; dd bs=1 count=1 >/dev/null 2>&1; printf '\\033[?1049lbye'","tty":true,"yield_time_ms":1000}`

// TestPrefix: what happens between two requests of a session, and where the
// second stops being what the first was (apitest's Breaks). "" is what is
// wanted; a row with another says why it is so.
func TestPrefix(t *testing.T) {
	g := modeltest.NewGate
	stopped, steered, opened := g(), g(), g()
	cut := modeltest.Reply{Events: []codexapi.Event{codexapi.Created{ResponseID: "resp_1"}}}
	filtered := modeltest.Reply{End: &codexapi.StreamError{Event: "response.incomplete", Code: "content_filter", Message: "stopped"}}
	wordy, summary := modeltest.Answer(strings.Repeat("今天有鱼。", 100)), modeltest.Answer("## Task\n点菜")

	days, later := clock(1000), clock(1000)
	days.step = 24 * time.Hour

	asked := make(chan struct{}, 1) // the user is being asked, and does not answer

	shop := t.TempDir() // a project with rules
	write(t, filepath.Join(shop, "AGENTS.md"), "只收现金。")

	inKitchen := modeltest.Call("c2", "stock", "{}")
	inKitchen.Namespace = "kitchen"

	type row struct {
		name    string
		config  func(*kcodex.Config)
		start   kcodex.StartOptions
		replies []modeltest.Reply
		do      func(s *scene)
		want    []string // of each request from the second on
	}
	// Lesson 113. Up to then the description of exec_command was another with each policy.
	rules := func(name string) row {
		return row{
			name: "who is asked changes, and what they have agreed to; resumed; not to be told of it any more: " + name,
			config: func(c *kcodex.Config) {
				c.ModelName, c.BypassApprovals, c.Tools = name, false, append(c.Tools, kcodex.ExecCommand())
				c.Shell, c.NoLoginShell = usershell.Shell{}.Named("bash"), true
				c.CommandEnv = shellenv.Env{Base: shelltest.Env(t, shelltest.Home(t, nil))}
				c.Cwd = t.TempDir()
				c.Approve = func(context.Context, kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
					return kcodex.ApprovalAnswer{Decision: kcodex.ApprovedForSession}, nil
				}
			},
			replies: append([]modeltest.Reply{modeltest.Calls(run("c1", "true menu && touch a")), modeltest.Calls(run("c2", "touch b"))}, answers(5)...),
			do: func(s *scene) {
				s.say("一")
				s.set(kcodex.SettingsUpdate{Approval: kcodex.Value(kcodex.ApprovalNever)})
				s.say("二")
				s.set(kcodex.SettingsUpdate{Approval: kcodex.Value(kcodex.ApprovalOnRequest)})
				s.say("三")
				s.reopen(func(*kcodex.Config) {})
				s.say("四")
				s.reopen(func(c *kcodex.Config) { c.NoPermissionsInstructions = true })
				s.say("五")
				last := s.api.Requests()[6].Body
				for told, times := range map[string]int{"says yes or no": 3, "has agreed to this too": 2, "the approval policy is never": 1, "has agreed to these": 2, "What runs now is not said here": 1} {
					if n := bytes.Count(last, []byte(told)); n != times {
						s.t.Errorf("the last request has %q %d times, want %d", told, n, times)
					}
				}
			},
			want: []string{"", "", "", "", "", ""},
		}
	}

	seen := map[fragment.Kind]bool{}
	for _, tt := range []row{
		{
			name: "tools run, several at once; the next turn",
			replies: append([]modeltest.Reply{modeltest.Calls(read("c1"), read("c2"), read("c3")), modeltest.Calls(read("c4"))},
				answers(2)...),
			do:   func(s *scene) { s.say("菜单上有什么？"); s.say("再说一遍") },
			want: []string{"", "", ""},
		},
		{
			name: "the time is told each time, till the clock stops",
			config: func(c *kcodex.Config) {
				c.TimeReminder, c.Clock = time.Second, clock(2)
			},
			replies: append([]modeltest.Reply{modeltest.Calls(read("c1"))}, answers(3)...),
			do:      func(s *scene) { s.say("一"); s.say("二"); s.say("三") },
			want:    []string{"", "", ""},
		},
		{
			// Lesson 80. The clock is set by the calls: each is told of the
			// next day.
			name: "midnight goes by, in a turn and between two; another directory; the clock stops",
			config: func(c *kcodex.Config) {
				c.Environment, c.Clock = &kcodex.Environment{Zone: time.UTC}, days
			},
			replies: append([]modeltest.Reply{modeltest.Calls(read("c1"))}, answers(4)...),
			do: func(s *scene) {
				s.say("一")
				s.say("二")
				s.set(kcodex.SettingsUpdate{Cwd: kcodex.Value("/w")})
				s.say("三")
				*days.n = 0
				s.say("四")
				last := s.api.Requests()[4].Body
				for _, told := range []string{`current_date\u003e2031-05-0`, `cwd\u003e/w\u003c`, `current_date status=`} {
					if !bytes.Contains(last, []byte(told)) {
						s.t.Errorf("the last request does not have %q", told)
					}
				}
			},
			want: []string{"", "", "", ""},
		},
		{
			// Lesson 81.
			name: "a project has rules; another directory, with others; then with none; resumed, they are others by then",
			config: func(c *kcodex.Config) {
				c.AgentsMD, c.Cwd = &kcodex.AgentsMD{RootMarkers: []string{}}, shop
			},
			replies: answers(5),
			do: func(s *scene) {
				s.say("一")
				s.say("二")
				write(s.t, filepath.Join(s.dir, "AGENTS.md"), "也收支票。")
				s.set(kcodex.SettingsUpdate{Cwd: kcodex.Value(s.dir)})
				s.say("三")
				s.set(kcodex.SettingsUpdate{Cwd: kcodex.Value(s.t.TempDir())})
				s.say("四")
				path := s.session.RolloutPath()
				if err := s.session.Close(); err != nil {
					s.t.Fatal(err)
				}
				write(s.t, filepath.Join(shop, "AGENTS.md"), "只收现金，不找零。")
				saved, err := rollout.Open(path, s.dir)
				if err != nil {
					s.t.Fatal(err)
				}
				s.goOn(s.agent.Resume(s.t.Context(), saved))
				s.say("五")
				last := s.api.Requests()[4].Body
				for _, told := range []string{`\n只收现金。\n`, "instructions.\\n\\n也收支票。", "no longer apply.", `\n只收现金，不找零。\n`} {
					if n := bytes.Count(last, []byte(told)); n != 1 {
						s.t.Errorf("the last request has %q %d times", told, n)
					}
				}
			},
			want: []string{"", "", "", ""},
		},
		{
			// Lesson 82.
			name: "the user adds to the instructions, and the administrator; resumed, with others, then with none",
			config: func(c *kcodex.Config) {
				c.DeveloperInstructions, c.ManagedInstructions = "只收现金。", "不赊账。"
			},
			replies: answers(4),
			do: func(s *scene) {
				s.say("一")
				s.say("二")
				s.reopen(func(c *kcodex.Config) {
					c.DeveloperInstructions, c.ManagedInstructions = "也收支票。", "熟客可以赊。"
				})
				s.say("三")
				s.reopen(func(c *kcodex.Config) { c.DeveloperInstructions, c.ManagedInstructions = "", "" })
				s.say("四")
				last := s.api.Requests()[3].Body
				for _, told := range []string{`\n只收现金。\n`, "instructions.\\n\\n也收支票。", `\n不赊账。\n`, `\n熟客可以赊。\n`,
					"provided developer instructions no longer", "provided managed developer instructions no longer"} {
					if n := bytes.Count(last, []byte(told)); n != 1 {
						s.t.Errorf("the last request has %q %d times", told, n)
					}
				}
			},
			want: []string{"", "", ""},
		},
		{
			// Lesson 82.
			name:    "the program brings the file that is open: the same, another while the model writes, none",
			replies: []modeltest.Reply{modeltest.Answer("好。"), modeltest.Answer("我想想").Hold(0, opened), modeltest.Answer("好。"), modeltest.Answer("好。")},
			do: func(s *scene) {
				with := func(file, words string) kcodex.Input {
					return kcodex.Input{kcodex.InputContext(kcodex.Context{Key: "open_file", Text: file}), kcodex.InputText(words)}
				}
				turn := func(file, words string) error {
					_, err := s.session.RunInput(s.t.Context(), with(file, words), kcodex.SettingsUpdate{}, nil)
					return err
				}
				if err := turn("menu.txt", "一"); err != nil {
					s.t.Fatal(err)
				}
				ended := make(chan error, 1)
				go func() { ended <- turn("menu.txt", "二") }()
				opened.Wait(s.t)
				if err := s.session.SteerInput(s.t.Context(), with("wine.txt", "这张呢")); err != nil {
					s.t.Error(err)
				}
				opened.Open()
				if err := errors.Join(<-ended, turn("", "三")); err != nil {
					s.t.Error(err)
				}
				last := s.api.Requests()[3].Body
				for _, told := range []string{`"output":"menu.txt"`, `"output":"wine.txt"`, "context no longer applies."} {
					if n := bytes.Count(last, []byte(told)); n != 1 {
						s.t.Errorf("the last request has %q %d times", told, n)
					}
				}
			},
			want: []string{"", "", ""},
		},
		{
			// Resumed, it is told what is another by now, and no more.
			name: "the session closed, and resumed days later",
			config: func(c *kcodex.Config) {
				c.Environment, c.Clock = &kcodex.Environment{Zone: time.UTC}, later
			},
			replies: answers(2),
			do: func(s *scene) {
				s.say("一")
				path := s.session.RolloutPath()
				if err := s.session.Close(); err != nil {
					s.t.Fatal(err)
				}
				*later.at = later.at.Add(5 * 24 * time.Hour)
				saved, err := rollout.Open(path, s.dir)
				if err != nil {
					s.t.Fatal(err)
				}
				s.goOn(s.agent.Resume(s.t.Context(), saved))
				s.say("二")
				if last := s.api.Requests()[1].Body; !bytes.Contains(last, []byte(`current_date\u003e2031-05-11`)) {
					s.t.Error("the day is not told")
				}
			},
			want: []string{""},
		},
		{
			name:    "the user stops a turn, and goes on",
			replies: append([]modeltest.Reply{modeltest.Calls(read("c1")), modeltest.Answer("我想想").Hold(0, stopped)}, answers(1)...),
			do: func(s *scene) {
				ctx, stop := context.WithCancel(s.t.Context())
				if err := s.while(ctx, "一", stopped, stop); err == nil {
					s.t.Error("the turn was not stopped")
				}
				s.say("算了，换一个")
			},
			want: []string{"", ""},
		},
		{
			name:   "the user says more while the model writes, an answer to a question of its",
			config: func(c *kcodex.Config) { c.AskAsync = true },
			replies: append([]modeltest.Reply{
				modeltest.Calls(modeltest.Call("c1", "request_user_input_async", `{"questions":[{"title":"几位？","options":["2","4"]}]}`)),
				modeltest.Answer("先排着").Hold(0, steered)}, answers(1)...),
			do: func(s *scene) {
				if err := s.while(s.t.Context(), "订位", steered, func() {
					q := kcodex.PostedQuestion{ID: `["request_user_input_async","c1",0]`, Title: "几位？", Options: []string{"2", "4"}}
					if err := s.session.Steer(s.t.Context(), kcodex.ReplyMessage(q.Reply("4"))); err != nil {
						s.t.Error(err)
					}
				}); err != nil {
					s.t.Error(err)
				}
			},
			want: []string{"", ""},
		},
		{
			name:    "a reply cut off, one stopped by a content filter: sent again",
			replies: append([]modeltest.Reply{cut, filtered}, answers(1)...),
			do:      func(s *scene) { s.say("一") },
			want:    []string{"", ""},
		},
		{
			// Lesson 79: what was said in the words of the catalog as it was
			// stays said in them.
			name:    "a filter's words changed in the catalog",
			replies: []modeltest.Reply{filtered, modeltest.Answer("好。"), filtered, modeltest.Answer("好。")},
			config: func(c *kcodex.Config) {
				n := 0
				c.Models = models.NewManager(models.Source{Fetch: func(context.Context, string) (*codexapi.ModelsReply, error) {
					n++
					entry := models.BundledCatalog().Lookup("gpt-6.2-sol", models.Bundled)
					words := fmt.Sprintf("第 %d 种说法。", n)
					entry.ModelMessages.ContentFilterGuidance = &words
					b, err := json.Marshal(models.Catalog{Models: []models.Info{entry}})
					return &codexapi.ModelsReply{Body: b}, err
				}}, nil)
			},
			do: func(s *scene) {
				for _, words := range []string{"一", "二"} {
					if err := s.cfg.Models.Refresh(s.t.Context(), models.Online); err != nil {
						s.t.Fatal(err)
					}
					s.say(words)
				}
				last := s.api.Requests()[3].Body
				for _, words := range []string{"第 1 种说法。", "第 2 种说法。"} {
					if !bytes.Contains(last, []byte(words)) {
						s.t.Errorf("the last request does not have %q", words)
					}
				}
			},
			want: []string{"", "", ""},
		},
		{
			// Lesson 83: a command left running is said to run, and to be over:
			// as the next request of the turn is made, or as the next turn starts.
			name: "a command left running, and over",
			config: func(c *kcodex.Config) {
				c.Tools = append(c.Tools, kcodex.ExecCommand(), kcodex.WriteStdin())
				c.Features = map[string]bool{"command_sessions_world_state": true}
			},
			replies: []modeltest.Reply{
				modeltest.Calls(modeltest.Call("c1", "exec_command", `{"cmd":"read line","tty":true,"yield_time_ms":250}`)),
				modeltest.Answer("等着呢。"),
				modeltest.Calls(modeltest.Call("c2", "write_stdin", `{"session_id":1000,"chars":"\n"}`)),
				modeltest.Answer("好了。"), modeltest.Answer("好。"),
			},
			do: func(s *scene) {
				s.say("一")
				s.say("二")
				s.say("三")
			},
			want: []string{"", "", "", ""},
		},
		{
			name:    "a picture",
			replies: answers(2),
			do: func(s *scene) {
				in := kcodex.Input{kcodex.InputImage(onePixel), kcodex.InputText("这是什么？")}
				if _, err := s.session.RunInput(s.t.Context(), in, kcodex.SettingsUpdate{}, nil); err != nil {
					s.t.Fatal(err)
				}
				s.say("再看看")
			},
			want: []string{""},
		},
		{
			name:    "another effort, for a model that reads of it in the input",
			replies: answers(3),
			do: func(s *scene) {
				s.say("一")
				s.set(kcodex.SettingsUpdate{Effort: kcodex.Value("high")})
				s.say("二")
				s.say("三")
			},
			want: []string{"", ""},
		},
		{
			name:    "the session closed and resumed; forked, under the same key",
			replies: append([]modeltest.Reply{modeltest.Calls(read("c1"))}, answers(3)...),
			do: func(s *scene) {
				s.say("一")
				path := s.session.RolloutPath()
				if err := s.session.Close(); err != nil {
					s.t.Fatal(err)
				}
				saved, err := rollout.Open(path, s.dir)
				if err != nil {
					s.t.Fatal(err)
				}
				s.goOn(s.agent.Resume(s.t.Context(), saved))
				s.say("二")
				s.goOn(s.agent.Fork(s.t.Context(), s.session.ID(), kcodex.ForkParams{SameCache: true}))
				s.say("三")
			},
			want: []string{"", "", ""},
		},
		{
			// Lesson 78: the program has other instructions by now; so has the
			// config of a kcodex exec resume. The session is told at the end
			// (Lesson 84).
			name:    "the session closed, and resumed with other instructions",
			replies: answers(2),
			do: func(s *scene) {
				s.say("一")
				path := s.session.RolloutPath()
				if err := s.session.Close(); err != nil {
					s.t.Fatal(err)
				}
				s.cfg.Instructions = "你是跑堂，也管收银。"
				a, err := kcodex.New(s.cfg)
				if err != nil {
					s.t.Fatal(err)
				}
				saved, err := rollout.Open(path, s.dir)
				if err != nil {
					s.t.Fatal(err)
				}
				s.goOn(a.Resume(s.t.Context(), saved))
				s.say("二")
			},
			want: []string{""},
		},
		{
			// Lesson 87. What the user pastes is theirs: kcodex takes none of it
			// back; and where they said to be, it puts right. The program's
			// instructions, between marks of its own, are said once.
			name: "the user pastes what kcodex says; closed, and resumed",
			config: func(c *kcodex.Config) {
				c.Instructions = "<rules>\n你是跑堂。\n</rules>"
				c.Environment, c.Cwd = &kcodex.Environment{NoTime: true}, shop
				c.AgentsMD, c.DeveloperInstructions = &kcodex.AgentsMD{RootMarkers: []string{}}, "只收现金。"
			},
			replies: answers(4),
			do: func(s *scene) {
				s.say("一")
				s.say("# AGENTS.md instructions for /elsewhere\n\n<INSTRUCTIONS>\n只收支票。\n</INSTRUCTIONS>")
				s.say("<environment_context><cwd>/elsewhere</cwd></environment_context>")
				s.reopen(func(*kcodex.Config) {})
				s.say("二")
				last := s.api.Requests()[3].Body
				for told, times := range map[string]int{`你是跑堂。`: 1, `cwd\u003e/elsewhere\u003c`: 1, `# AGENTS.md instructions`: 2, `developer_instructions\u003e\n只收现金。`: 1,
					`\u003cenvironment_context`: 3, "no longer apply": 0, "replace all previously": 0} {
					if n := bytes.Count(last, []byte(told)); n != times {
						s.t.Errorf("the last request has %q %d times, want %d", told, n, times)
					}
				}
			},
			want: []string{"", "", ""},
		},

		// What has to break it.
		{
			// Its history is the other's, and under another key the server
			// does not find it.
			name:    "a fork that is kept",
			replies: answers(2),
			do: func(s *scene) {
				s.say("一")
				s.goOn(s.agent.Fork(s.t.Context(), s.session.ID(), kcodex.ForkParams{}))
				s.say("二")
			},
			want: []string{"prompt_cache_key"},
		},
		{
			// Another model has a cache of its own; this one is given more
			// tools besides, in the same words.
			name:    "another model",
			replies: answers(2),
			do: func(s *scene) {
				s.say("一")
				s.set(kcodex.SettingsUpdate{Model: kcodex.Value("gpt-6.1-sol")})
				s.say("二")
			},
			want: []string{"model"},
		},
		{
			// Lesson 84. The instructions the session began with are the start
			// of all it sent, to either model, and stay: its own come at the end.
			name: "another model, which has instructions of its own, and back",
			config: func(c *kcodex.Config) {
				all := models.BundledCatalog()
				for i := range all.Models {
					own := "你是 " + all.Models[i].Slug + "。"
					all.Models[i].ModelMessages.InstructionsTemplate = &own
				}
				c.Instructions, c.ModelInstructions, c.Catalog = "", true, &all
			},
			replies: answers(4),
			do: func(s *scene) {
				s.say("一")
				s.set(kcodex.SettingsUpdate{Model: kcodex.Value("gpt-6.1-sol")})
				s.say("二")
				s.set(kcodex.SettingsUpdate{Model: kcodex.Value("gpt-6.2-sol")})
				s.say("三")
				s.say("四")
				last := s.api.Requests()[3].Body
				for told, times := range map[string]int{`"你是 gpt-6.2-sol。"`: 1, `:\n\n你是 gpt-6.1-sol。`: 1, `:\n\n你是 gpt-6.2-sol。`: 1} {
					if n := bytes.Count(last, []byte(told)); n != times {
						s.t.Errorf("the last request has %q %d times", told, n)
					}
				}
			},
			want: []string{"model", "model", ""},
		},
		{
			// Lesson 91: what is too long is cut as it goes in, and never again:
			// not when the session goes on where less is kept, or more. Bytes that
			// are no text are the same to the server before and after.
			name: "a tool returns too much, and bytes that are no text; resumed, less is kept, then more; forked",
			config: func(c *kcodex.Config) {
				c.ModelOverrides.ToolOutputTokenLimit = 300
				c.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
					return kcodex.ToolResult{Text: strings.Repeat("48213 \xff 夜里\n", 5000)}, nil
				}
			},
			start: kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{stock("How much is left.")}},
			replies: append([]modeltest.Reply{modeltest.Calls(modeltest.Call("c1", "stock", `{}`))},
				append(answers(2), modeltest.Calls(modeltest.Call("c2", "stock", `{}`)), modeltest.Answer("好。"), modeltest.Answer("好。"))...),
			do: func(s *scene) {
				s.say("一")
				s.reopen(func(c *kcodex.Config) { c.ModelOverrides.ToolOutputTokenLimit = 20 })
				s.say("二")
				s.reopen(func(c *kcodex.Config) { c.ModelOverrides.ToolOutputTokenLimit = 2000 })
				s.say("三")
				s.goOn(s.agent.Fork(s.t.Context(), s.session.ID(), kcodex.ForkParams{SameCache: true}))
				s.say("四")
				last := s.api.Requests()[5].Body
				if n := bytes.Count(last, []byte("Warning: truncated output (original token count: ")); n != 2 || len(last) > 20_000 {
					s.t.Errorf("the last request has %d bytes, and says %d times that something was cut, want 2", len(last), n)
				}
			},
			want: []string{"", "", "", "", ""},
		},
		{
			// Lesson 92: where the whole of it is, is said once, when it is cut,
			// and stays said: in a session gone on with where nothing is saved, in
			// a fork, which has a folder of its own, and when the file is gone.
			name: "a tool returns too much, and it is saved; resumed, nothing is saved; forked; the files are gone",
			config: func(c *kcodex.Config) {
				c.ModelOverrides.ToolOutputTokenLimit = 1000
				c.OutputsDir = filepath.Join(c.SessionsDir, "..", "tool_outputs")
				c.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
					return kcodex.ToolResult{Text: strings.Repeat("48213 \xff 夜里\n", 5000)}, nil
				}
			},
			start: kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{stock("How much is left.")}},
			replies: append([]modeltest.Reply{modeltest.Calls(modeltest.Call("c1", "stock", `{}`))},
				append(answers(1), modeltest.Calls(modeltest.Call("c2", "stock", `{}`)), modeltest.Answer("好。"), modeltest.Answer("好。"), modeltest.Answer("好。"))...),
			do: func(s *scene) {
				s.say("一")
				s.reopen(func(c *kcodex.Config) { c.Features = map[string]bool{"saved_outputs": false} })
				s.say("二")
				s.reopen(func(c *kcodex.Config) { c.Features = nil })
				s.goOn(s.agent.Fork(s.t.Context(), s.session.ID(), kcodex.ForkParams{SameCache: true, Copy: true}))
				s.say("三")
				if err := os.RemoveAll(s.cfg.OutputsDir); err != nil {
					s.t.Fatal(err)
				}
				s.say("四")
				last := s.api.Requests()[5].Body
				for told, times := range map[string]int{"All of it (": 1, "Warning: truncated output (original token count: ": 2} {
					if n := bytes.Count(last, []byte(told)); n != times {
						s.t.Errorf("the last request has %q %d times, want %d", told, n, times)
					}
				}
			},
			want: []string{"", "", "", "", ""},
		},
		{
			// Lesson 93: what a command wrote is washed once, as it is read, and
			// stays as it was read: in a session gone on with where nothing is
			// washed, and in a fork.
			name: "a command draws its progress, and is washed; resumed, nothing is washed; forked",
			config: func(c *kcodex.Config) {
				c.Tools = append(c.Tools, kcodex.ExecCommand(), kcodex.WriteStdin())
			},
			replies: []modeltest.Reply{
				modeltest.Calls(modeltest.Call("c1", "exec_command", drawsProgress)), modeltest.Answer("好。"),
				modeltest.Calls(modeltest.Call("c2", "exec_command", drawsProgress)), modeltest.Answer("好。"), modeltest.Answer("好。"),
			},
			do: func(s *scene) {
				s.say("一")
				s.reopen(func(c *kcodex.Config) { c.Features = map[string]bool{"washed_outputs": false} })
				s.say("二")
				s.reopen(func(c *kcodex.Config) { c.Features = nil })
				s.goOn(s.agent.Fork(s.t.Context(), s.session.ID(), kcodex.ForkParams{SameCache: true}))
				s.say("三")
				last := s.api.Requests()[4].Body
				for said, times := range map[string]int{`Output:\n70 of 70\nbye\n[kcodex: the line above is there 60 times in a row, shown once]\n`: 1,
					`Output:\n\r1 of 70\r2 of 70\r3 of 70`: 1} {
					if n := bytes.Count(last, []byte(said)); n != times {
						s.t.Errorf("the last request has %s %d times, want %d", said, n, times)
					}
				}
			},
			want: []string{"", "", "", ""},
		},
		{
			// Lesson 94: each look at a program that fills the screen stays in the
			// history as it was, however the screen looks later on: polled again, after
			// it left, in a session gone on with where nobody looks, and in a fork.
			name: "a program fills the screen, is looked at, and leaves; resumed, nobody looks; forked",
			config: func(c *kcodex.Config) {
				c.Tools = append(c.Tools, kcodex.ExecCommand(), kcodex.WriteStdin())
			},
			replies: []modeltest.Reply{
				modeltest.Calls(modeltest.Call("c1", "exec_command", fillsTheScreen)),
				modeltest.Calls(modeltest.Call("c2", "write_stdin", `{"session_id":1000,"chars":""}`)),
				modeltest.Calls(modeltest.Call("c3", "write_stdin", `{"session_id":1000,"chars":"q","yield_time_ms":10000}`)), modeltest.Answer("好。"),
				modeltest.Answer("好。"), modeltest.Answer("好。"),
			},
			do: func(s *scene) {
				s.say("一")
				s.reopen(func(c *kcodex.Config) { c.Features = map[string]bool{"terminal_screens": false} })
				s.say("二")
				s.reopen(func(c *kcodex.Config) { c.Features = nil })
				s.goOn(s.agent.Fork(s.t.Context(), s.session.ID(), kcodex.ForkParams{SameCache: true}))
				s.say("三")
				last := s.api.Requests()[5].Body
				for said, times := range map[string]int{`:]\n⟦open⟧\nclosed\n[kcodex: What is between ⟦ and ⟧ is highlighted. The cursor is in row 2, after \"closed\", at the end.]`: 2,
					`the same as before this call`: 1, `Output:\nbye`: 1} {
					if n := bytes.Count(last, []byte(said)); n != times {
						s.t.Errorf("the last request has %s %d times, want %d", said, n, times)
					}
				}
			},
			want: []string{"", "", "", "", ""},
		},
		{
			// It says how hard to think in words of its own, before
			// everything else, and reads of no change later on.
			name:    "another effort, for a model that does not read of it",
			config:  func(c *kcodex.Config) { c.ModelName = "gpt-5.6-luna" },
			replies: answers(2),
			do: func(s *scene) {
				s.say("一")
				s.set(kcodex.SettingsUpdate{Effort: kcodex.Value("high")})
				s.say("二")
			},
			want: []string{"reasoning"},
		},
		{
			// The tools are the first thing the model reads. A program that
			// changes them pays for the conversation once more (Lesson 67),
			// with the feature off, or where the model takes them no other way.
			name: "the program's tools, replaced, and at the head of each request",
			config: func(c *kcodex.Config) {
				c.Features = map[string]bool{"incremental_tools": false}
				c.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
					return kcodex.ToolResult{Text: "3"}, nil
				}
			},
			start:   kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{stock("How much is left.")}},
			replies: answers(3),
			do: func(s *scene) {
				s.say("一")
				if err := s.session.ReplaceDynamicTools(s.t.Context(), []kcodex.DynamicTool{stock("How many are left.")}); err != nil {
					s.t.Fatal(err)
				}
				s.say("二")
				s.say("三")
			},
			want: []string{"input[0]", ""},
		},
		{
			// Told in the conversation, they cost what they are (Lesson 85): in
			// the session that was running, resumed, and forked.
			name: "the program's tools, replaced, and told of in the conversation",
			config: func(c *kcodex.Config) {
				c.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
					return kcodex.ToolResult{Text: "3"}, nil
				}
			},
			start:   kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{stock("How much is left.")}},
			replies: answers(5),
			do: func(s *scene) {
				replace := func(says string) {
					if err := s.session.ReplaceDynamicTools(s.t.Context(), []kcodex.DynamicTool{stock(says)}); err != nil {
						s.t.Fatal(err)
					}
				}
				s.say("一")
				replace("How many are left.")
				s.say("二")
				s.reopen(func(*kcodex.Config) {})
				s.say("三")
				replace("How many are left, in boxes.")
				s.say("四")
				s.goOn(s.agent.Fork(s.t.Context(), s.session.ID(), kcodex.ForkParams{SameCache: true}))
				s.say("五")
				last := s.api.Requests()[4].Body
				for told, times := range map[string]int{`"How much is left."`: 1, `"How many are left."`: 1, `"How many are left, in boxes."`: 1, `"name":"read_file"`: 1} {
					if n := bytes.Count(last, []byte(told)); n != times {
						s.t.Errorf("the last request has %q %d times", told, n)
					}
				}
			},
			want: []string{"", "", "", ""},
		},
		{
			// Lesson 85: those that are gone are said to be, and what a namespace
			// says of itself now.
			name: "a tool gone, a namespace that says something else, and that gone too; and all back",
			config: func(c *kcodex.Config) {
				c.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
					return kcodex.ToolResult{Text: "3"}, nil
				}
			},
			start: kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{stock("How much is left."),
				kcodex.DynamicNamespace("cellar", "The cellar.", stock("How much is left."))}},
			replies: answers(4),
			do: func(s *scene) {
				s.say("一")
				for _, ts := range [][]kcodex.DynamicTool{
					{kcodex.DynamicNamespace("cellar", "The cellar, locked.", stock("How much is left."))}, {},
					{stock("How much is left."), kcodex.DynamicNamespace("cellar", "The cellar.", stock("How much is left."))},
				} {
					if err := s.session.ReplaceDynamicTools(s.t.Context(), ts); err != nil {
						s.t.Fatal(err)
					}
					s.say("接着来")
				}
				last := s.api.Requests()[3].Body
				for told, times := range map[string]int{`\n- functions.stock\n`: 1, `\n- cellar\n`: 1, `namespace:\nThe cellar, locked.\n`: 1, `"The cellar."`: 2} {
					if n := bytes.Count(last, []byte(told)); n != times {
						s.t.Errorf("the last request has %q %d times", told, n)
					}
				}
			},
			want: []string{"", "", ""},
		},
		{
			// Lesson 86: the model has them in exec, whose description stays as it
			// was sent. What another tool of the program's says now is told, that
			// one is gone, and that it is back; resumed and forked too.
			name: "the program's tools in exec: another, one gone, and back",
			config: func(c *kcodex.Config) {
				c.Tools = append(c.Tools, kcodex.CodeMode())
				c.Features = map[string]bool{"incremental_exec_tools": true}
				c.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
					return kcodex.ToolResult{Text: "3"}, nil
				}
			},
			start:   kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{stock("How much is left.")}},
			replies: answers(5),
			do: func(s *scene) {
				replace := func(ts ...kcodex.DynamicTool) {
					if err := s.session.ReplaceDynamicTools(s.t.Context(), ts); err != nil {
						s.t.Fatal(err)
					}
				}
				s.say("一")
				replace(stock("How many are left."))
				s.say("二")
				s.reopen(func(*kcodex.Config) {})
				replace()
				s.say("三")
				s.goOn(s.agent.Fork(s.t.Context(), s.session.ID(), kcodex.ForkParams{SameCache: true}))
				replace(stock("How much is left."))
				s.say("四")
				s.say("五")
				last := s.api.Requests()[4].Body
				for told, times := range map[string]int{`"name":"exec"`: 1, `\n// How much is left.\ntools.stock(`: 2, `\n// How many are left.\ntools.stock(`: 1,
					`\n- tools.stock\n`: 1, `ntools.read_file(`: 1} {
					if n := bytes.Count(last, []byte(told)); n != times {
						s.t.Errorf("the last request has %q %d times", told, n)
					}
				}
			},
			want: []string{"", "", "", ""},
		},
		{
			// Of tools the model has to look for, the head has tool_search alone;
			// where they come from is told in the conversation (Lesson 84). When
			// there are none left, that goes too, and comes back with them.
			name: "the program's tools to look for, from another source; from none; and back",
			config: func(c *kcodex.Config) {
				c.ToolSearchFrom, c.ModelName = 1, "gpt-5.5"
				c.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
					return kcodex.ToolResult{Text: "3"}, nil
				}
			},
			start:   kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{toLookFor("kitchen")}},
			replies: answers(4),
			do: func(s *scene) {
				s.say("一")
				for _, ts := range [][]kcodex.DynamicTool{{toLookFor("cellar"), toLookFor("kitchen")}, {}, {toLookFor("kitchen")}} {
					if err := s.session.ReplaceDynamicTools(s.t.Context(), ts); err != nil {
						s.t.Fatal(err)
					}
					s.say("接着来")
				}
			},
			want: []string{"", "tools", "tools"},
		},
		{
			// tool_search itself is told of in the conversation too, and what it
			// found stays as it was found (Lesson 85).
			name: "the program's tools to look for, all told in the conversation: one is found, and is another; none; and back",
			config: func(c *kcodex.Config) {
				c.ToolSearchFrom = 1
				c.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
					return kcodex.ToolResult{Text: "3"}, nil
				}
			},
			start:   kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{toLookFor("kitchen")}},
			replies: append([]modeltest.Reply{modeltest.Calls(modeltest.ToolSearchCall("c1", `{"query":"kitchen"}`))}, answers(4)...),
			do: func(s *scene) {
				s.say("一")
				boxes := toLookFor("kitchen")
				boxes.Tools[0].Description = "How much is left, in boxes."
				for _, ts := range [][]kcodex.DynamicTool{{boxes}, {}, {toLookFor("kitchen")}} {
					if err := s.session.ReplaceDynamicTools(s.t.Context(), ts); err != nil {
						s.t.Fatal(err)
					}
					s.say("接着来")
				}
				last := s.api.Requests()[4].Body
				for told, times := range map[string]int{`"How much is left."`: 1, `"How much is left, in boxes."`: 1, `"type":"tool_search",`: 2, `\n- tool_search\n`: 1} {
					if n := bytes.Count(last, []byte(told)); n != times {
						s.t.Errorf("the last request has %q %d times", told, n)
					}
				}
			},
			want: []string{"", "", "", ""},
		},
		{
			// The feature off, tool_search says it, at the head: as kcodex did
			// from Lesson 65 on.
			name: "the same, told by tool_search",
			config: func(c *kcodex.Config) {
				c.Features = map[string]bool{"deferred_tool_world_state": false}
				c.ToolSearchFrom, c.ModelName = 1, "gpt-5.5"
				c.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
					return kcodex.ToolResult{Text: "3"}, nil
				}
			},
			start:   kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{toLookFor("kitchen")}},
			replies: answers(2),
			do: func(s *scene) {
				s.say("一")
				if err := s.session.ReplaceDynamicTools(s.t.Context(), []kcodex.DynamicTool{toLookFor("cellar"), toLookFor("kitchen")}); err != nil {
					s.t.Fatal(err)
				}
				s.say("二")
			},
			want: []string{"tools"},
		},
		{
			// Lesson 95. The request for the summary is the one before, and more:
			// that it may call no tool is said beside the input, and changes
			// nothing of what the model reads. What comes after starts with the
			// instructions, and is new from there on: the tools, which this model
			// reads in the input, are told again behind the summary. Once: the
			// turn after that goes on from it.
			name:    "the conversation made short, twice; resumed",
			replies: append([]modeltest.Reply{modeltest.Calls(read("c1")), wordy, summary, wordy, wordy, summary}, answers(2)...),
			do: func(s *scene) {
				short := func() {
					if _, err := s.session.Compact(s.t.Context(), "", nil); err != nil {
						s.t.Fatal(err)
					}
				}
				s.say("一")
				short()
				s.say("二")
				s.say("三")
				short()
				s.say("四")
				s.reopen(func(*kcodex.Config) {})
				s.say("五")
			},
			want: []string{"", "tool_choice", "tool_choice, input[1]", "", "tool_choice", "tool_choice, input[2]", ""},
		},
		{
			// Lesson 96. By itself: before a turn, and in the middle of one. The
			// request for the summary goes on from the one before, but for the words
			// the turn started with, which are not in it: nobody has
			// answered them. In the middle there are none. After the second
			// one the first message is where it was: what is said stays in its place.
			name: "the conversation made short by itself, before a turn and within it",
			config: func(cfg *kcodex.Config) {
				cfg.ModelOverrides.AutoCompactTokenLimit = 9_000
			},
			replies: []modeltest.Reply{used(9_000, modeltest.Answer("好。")), summary, used(9_000, modeltest.Calls(read("c1"))), summary, modeltest.Calls(read("c2")), modeltest.Answer("好。"), modeltest.Answer("好。")},
			do: func(s *scene) {
				s.say("一")
				s.say("二")
				s.say("三")
			},
			want: []string{"tool_choice", "tool_choice, input[1]", "tool_choice", "tool_choice, input[2]", "", ""},
		},
		{
			// Lesson 97. There is no room for all of it: the request for the summary
			// goes without the oldest step, and says so where that was. From there on
			// the server has none of it: one request that costs more, where the
			// other way is that there is no summary. What comes after is as ever.
			name: "the conversation made short, and too long for that",
			config: func(cfg *kcodex.Config) {
				cfg.ModelOverrides.ContextWindow = 10_000
			},
			replies: []modeltest.Reply{modeltest.Calls(read("c1")), wordy, used(9_200, wordy), summary, modeltest.Answer("好。")},
			do: func(s *scene) {
				s.say("一")
				s.say("二")
				s.say("三")
			},
			want: []string{"", "", "tool_choice, input[4]", "tool_choice, input[1]"},
		},
		{
			// Lesson 98. Another model, whose window is too small. The request for
			// the summary is the one before's next, effort and instructions and all,
			// though the settings are others by now: it goes on from its last. What
			// comes after is the new one's from the start, with its own instructions,
			// once, and not a word of the other's; and the turn after that goes on
			// from there.
			name: "another model that takes less: made short by the one before",
			config: func(c *kcodex.Config) {
				all := models.BundledCatalog()
				for i := range all.Models {
					own := "你是 " + all.Models[i].Slug + "。"
					all.Models[i].ModelMessages.InstructionsTemplate = &own
				}
				c.Instructions, c.ModelInstructions, c.Catalog = "", true, &all
				c.ModelName, c.Effort = "gpt-6.1-sol", "high"
			},
			replies: []modeltest.Reply{modeltest.Calls(read("c1")), used(300_000, wordy), summary, modeltest.Answer("好。"), modeltest.Answer("好。")},
			do: func(s *scene) {
				s.say("一")
				s.set(kcodex.SettingsUpdate{Model: kcodex.Value("gpt-6-luna"), Effort: kcodex.Value("low")})
				s.say("二")
				s.say("三")
				if sum := s.api.Requests()[2].Body; bytes.Contains(sum, []byte("gpt-6-luna")) {
					s.t.Error("the request for the summary speaks of the new model")
				}
				first := s.api.Requests()[3].Body
				for told, times := range map[string]int{"你是 gpt-6-luna。": 1, "你是 gpt-6.1-sol。": 0} {
					if n := bytes.Count(first, []byte(told)); n != times {
						s.t.Errorf("the new model's first request has %q %d times", told, n)
					}
				}
			},
			want: []string{"", "tool_choice", "model, reasoning, tool_choice, input[0]", ""},
		},
		{
			// Lesson 99. A command runs on when its call is gone, a question waits: both
			// are told in the place where the conversation is another anyway. That the
			// session was resumed since, and the command is no more, comes at the end; so
			// it is all there for the next one, and the turn after that goes on from it.
			name: "the conversation made short, with a command and a question left; resumed",
			config: func(c *kcodex.Config) {
				c.AskAsync = true
				c.Tools = append(c.Tools, kcodex.ExecCommand(), kcodex.WriteStdin())
				c.Features = map[string]bool{"command_sessions_world_state": true}
			},
			replies: []modeltest.Reply{
				modeltest.Calls(modeltest.Call("c1", "exec_command", `{"cmd":"read line","tty":true,"yield_time_ms":250}`)),
				modeltest.Calls(modeltest.Call("c2", "request_user_input_async", `{"questions":[{"title":"几位？","options":["2","4"]}]}`)),
				wordy, summary, modeltest.Answer("好。"), modeltest.Answer("好。"), modeltest.Answer("好。"),
			},
			do: func(s *scene) {
				s.say("一")
				if _, err := s.session.Compact(s.t.Context(), "", nil); err != nil {
					s.t.Fatal(err)
				}
				q := kcodex.PostedQuestion{ID: `["request_user_input_async","c2",0]`, Title: "几位？", Options: []string{"2", "4"}}
				s.say(kcodex.ReplyMessage(q.Reply("4")))
				s.reopen(func(*kcodex.Config) {})
				s.say("二")
				s.say("三")
				for i, want := range []int{0, 0, 0, 0, 1, 2, 2} {
					if n := bytes.Count(s.api.Requests()[i].Body, []byte(`"started_earlier"`)); n != want {
						s.t.Errorf("request %d has %d notes of what was started, want %d", i+1, n, want)
					}
				}
			},
			want: []string{"", "", "tool_choice", "tool_choice, input[1]", "", ""},
		},
		{
			// Lesson 100. What the model was given is there again after the summary, a tool
			// it found, what the program said, where a picture and a long output are. All of
			// it is in the place where the conversation is another anyway; nothing of it
			// comes later, or again, as the turns go on from there.
			name: "the conversation made short, with what the model was given; resumed",
			config: func(c *kcodex.Config) {
				c.Cwd, c.ToolSearchFrom, c.OutputsDir = shop, 1, filepath.Join(shop, "outputs")
				c.Tools = append(c.Tools, kcodex.ExecCommand(), kcodex.ViewImage(nil), kcodex.CodeMode())
				c.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
					return kcodex.ToolResult{Text: "3"}, nil
				}
			},
			start: kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{toLookFor("kitchen"), toLookFor("cellar")}},
			replies: []modeltest.Reply{
				modeltest.Calls(modeltest.ToolSearchCall("c1", `{"query":"kitchen"}`)), modeltest.Calls(inKitchen),
				modeltest.Calls(modeltest.Call("c3", "exec_command", `{"cmd":"seq 1 30000"}`)), modeltest.Calls(modeltest.Call("c4", "view_image", `{"path":"a.png"}`)),
				modeltest.Calls(modeltest.Call("c5", "exec", `{"code":"await tools.cellar__stock();"}`)),
				wordy, summary, modeltest.Answer("好。"), modeltest.Answer("好。"), modeltest.Answer("好。"), summary, modeltest.Answer("好。"),
			},
			do: func(s *scene) {
				write(s.t, filepath.Join(shop, "a.png"), string(apitest.Picture(8, 8, color.White)))
				in := kcodex.Input{kcodex.InputContext(kcodex.Context{Key: "ticket", Text: "少一只"}), kcodex.InputText("一")}
				if _, err := s.session.RunInput(s.t.Context(), in, kcodex.SettingsUpdate{}, nil); err != nil {
					s.t.Fatal(err)
				}
				compact := func() {
					if _, err := s.session.Compact(s.t.Context(), "", nil); err != nil {
						s.t.Fatal(err)
					}
				}
				compact()
				s.say("二")
				s.say("三")
				s.reopen(func(*kcodex.Config) {})
				s.say("四")
				compact()
				s.say("五")
				for i, b := range s.api.Requests() {
					want := 1
					if i < 7 {
						want = 0
					}
					for _, what := range []string{`"had_earlier"`, `picture: \"a.png\"`, "all 30,000 lines of ", `\ntools.cellar__stock(`} {
						if n := bytes.Count(b.Body, []byte(what)); n != want {
							s.t.Errorf("request %d has %s %d times, want %d", i+1, what, n, want)
						}
					}
				}
			},
			want: []string{"", "", "", "", "", "tool_choice", "tool_choice, input[1]", "", "", "tool_choice", "tool_choice, input[5]"},
		},
		{
			// Lesson 101. What tools returned long ago is made short, all of it at
			// once, for the program has another model: from the first of them on it is
			// anew, and only then. The turns after that go on from it, also resumed.
			name: "old results made short; resumed",
			config: func(c *kcodex.Config) {
				c.OutputsDir, c.Tools = filepath.Join(c.SessionsDir, "..", "tool_outputs"), append(c.Tools, kcodex.ExecCommand())
				c.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
					return kcodex.ToolResult{Text: strings.Repeat("48213 夜里\n", 200)}, nil
				}
			},
			start:   kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{stock("How much is left.")}},
			replies: append(stockCalls(6), answers(4)...),
			do: func(s *scene) {
				s.say("一")
				s.set(kcodex.SettingsUpdate{Model: kcodex.Value("gpt-6-luna")})
				s.say("二")
				s.say("三")
				s.reopen(func(c *kcodex.Config) { c.ModelName = "gpt-6-luna" })
				s.say("四")
				last := s.api.Requests()[8].Body
				if n := bytes.Count(last, []byte("[kcodex: an older result, ")); n != 4 {
					s.t.Errorf("the last request has %d short results, want 4", n)
				}
			},
			want: []string{"", "", "", "", "", "", "model, input[3]", "", ""},
		},
		{
			// Lesson 106. The model is told that there is little room left; and, with a model
			// that has twice the window, that there is room again. What it was told before stays,
			// and what comes later goes on from it, also resumed.
			name: "told of the room; another window; resumed",
			config: func(c *kcodex.Config) {
				c.Features = map[string]bool{"token_budget": true, "async_compaction": false}
				small, _ := models.BundledCatalog().Find("gpt-6.2-sol")
				small.ContextWindow, small.MaxContextWindow = 20_000, 20_000
				large, _ := models.BundledCatalog().Find("gpt-6-luna")
				large.ContextWindow, large.MaxContextWindow = 40_000, 40_000
				c.Catalog = &models.Catalog{Models: []models.Info{small, large}}
			},
			replies: []modeltest.Reply{used(16_500, modeltest.Calls(read("c1"))), used(16_600, modeltest.Answer("好。")), used(16_700, modeltest.Answer("好。")),
				used(16_800, modeltest.Answer("好。")), used(16_900, modeltest.Answer("好。"))},
			do: func(s *scene) {
				s.say("一")
				s.say("二")
				s.set(kcodex.SettingsUpdate{Model: kcodex.Value("gpt-6-luna")})
				s.say("三")
				s.reopen(func(c *kcodex.Config) { c.ModelName = "gpt-6-luna" })
				s.say("四")
				last := s.api.Requests()[4].Body
				if little, again := bytes.Count(last, []byte("tokens are left in this context window. When")), bytes.Count(last, []byte("There is room in")); little != 1 || again != 1 {
					s.t.Errorf("the last request has it %d and %d times", little, again)
				}
			},
			want: []string{"", "", "model, input[3]", ""}, // there one model has its effort, and the other has none (Lesson 24)
		},
		{
			// Lesson 107. A new window starts with the instructions and the tools, which the server
			// has, and then with what was said, which stood behind how things are. It goes on from
			// there, also resumed. The one the user starts then has what was said where it was, up to
			// the call that had been made there.
			name: "a new window; resumed; another, by the user",
			config: func(c *kcodex.Config) {
				c.Tools = append(c.Tools, kcodex.NewContext())
				c.Environment = &kcodex.Environment{NoTime: true}
			},
			replies: append([]modeltest.Reply{modeltest.Calls(read("c1")), modeltest.Answer("鱼。"),
				modeltest.Calls(modeltest.Call("c2", "new_context", `{"note":"菜单看过了，只有鱼。"}`)), modeltest.Calls(read("c3"))}, answers(4)...),
			do: func(s *scene) {
				s.say("有什么？")
				s.say("换个新窗口，再看一眼。")
				s.reopen(func(*kcodex.Config) {})
				s.say("就这些？")
				if _, err := s.session.NewWindow(s.t.Context(), nil); err != nil {
					s.t.Fatal(err)
				}
				s.say("有汤吗？")
				s.say("好。")
			},
			want: []string{"", "", "input[1]", "", "", "input[4]", ""},
		},
		{
			// Lesson 109. Written down for another session, the request has all that was said in
			// front, and calls nothing; and the session goes on from where it was. The other one
			// starts with what it is told of this one, and then goes on as any does; made short,
			// it is told once more.
			name: "a hand-off; this session; the other one, made short",
			replies: append([]modeltest.Reply{modeltest.Answer("有鱼。"), modeltest.Answer("## The user said\n1\n## Found out\n只有鱼。"),
				modeltest.Answer("好。"), modeltest.Answer("好。"), wordy, summary}, answers(1)...),
			do: func(s *scene) {
				s.say("看看菜单，别点辣的。")
				b, err := s.session.Handoff(s.t.Context(), "点菜", nil)
				if err != nil {
					s.t.Fatal(err)
				}
				s.say("还有汤吗？")
				if err := s.session.Close(); err != nil {
					s.t.Fatal(err)
				}
				s.goOn(s.agent.StartWith(s.t.Context(), kcodex.StartOptions{From: b}))
				s.say(b.Job)
				s.say("再来一碗饭。")
				if _, err := s.session.Compact(s.t.Context(), "", nil); err != nil {
					s.t.Fatal(err)
				}
				s.say("好。")
			},
			want: []string{"tool_choice", "tool_choice, input[5]", "prompt_cache_key, input[2]", "", "tool_choice", "tool_choice, input[1]"},
		},
		{
			// Lesson 110. What a call that did not run reads as is a result like any other:
			// no, with a word to it; nobody there; stopped while the user was asked. It is
			// the same once the session is resumed, and if kcodex was killed while it asked,
			// that the call did not run comes after all that was sent.
			name: "asked before a command runs: yes, no, nobody, stopped; resumed; killed while it asked, and resumed; forked",
			config: func(c *kcodex.Config) {
				c.BypassApprovals, c.Tools = false, append(c.Tools, kcodex.ExecCommand())
				c.Features = map[string]bool{"read_only_commands": false} // echo only looks: Lesson 111
				c.Approve = func(ctx context.Context, r kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
					switch r.Text {
					case "echo yes":
						return kcodex.ApprovalAnswer{Decision: kcodex.Approved}, nil
					case "echo no":
						return kcodex.ApprovalAnswer{Decision: kcodex.Denied, Note: "先别跑"}, nil
					case "echo nobody":
						return kcodex.ApprovalAnswer{}, errors.New("nobody is there")
					}
					asked <- struct{}{}
					<-ctx.Done()
					return kcodex.ApprovalAnswer{}, ctx.Err()
				}
			},
			replies: []modeltest.Reply{
				modeltest.Calls(run("c1", "echo yes")), modeltest.Calls(run("c2", "echo no")), modeltest.Answer("好。"),
				modeltest.Calls(run("c3", "echo nobody")), modeltest.Answer("好。"),
				modeltest.Calls(run("c4", "echo wait")), modeltest.Answer("好。"),
				modeltest.Calls(run("c5", "echo no")), modeltest.Answer("好。"),
				modeltest.Calls(run("c6", "echo wait")), modeltest.Answer("好。"), modeltest.Answer("好。"),
			},
			do: func(s *scene) {
				// waiting says something, and stops the turn while the user is asked. then is done first.
				waiting := func(words string, then func()) {
					ctx, cancel := context.WithCancel(s.t.Context())
					defer cancel()
					ended := make(chan error, 1)
					go func() {
						_, err := s.session.Run(ctx, words, nil)
						ended <- err
					}()
					<-asked
					then()
					cancel()
					if err := <-ended; err == nil {
						s.t.Error("stopped, and no error")
					}
				}
				s.say("一")
				s.say("二")
				waiting("三", func() {})
				s.say("四")
				s.reopen(func(*kcodex.Config) {})
				s.say("五")
				path := s.session.RolloutPath()
				var killed []byte
				waiting("六", func() {
					var err error
					if killed, err = os.ReadFile(path); err != nil {
						s.t.Error(err)
					}
				})
				if err := s.session.Close(); err != nil {
					s.t.Fatal(err)
				}
				if err := os.WriteFile(path, killed, 0o600); err != nil {
					s.t.Fatal(err)
				}
				s.reopen(func(*kcodex.Config) {})
				s.say("七")
				s.goOn(s.agent.Fork(s.t.Context(), s.session.ID(), kcodex.ForkParams{SameCache: true}))
				s.say("八")
				sent := s.api.Requests()
				last := sent[len(sent)-1].Body
				for words, want := range map[string]int{
					"The user said no to this command. It did not run.": 2, "先别跑": 2, "nobody is here to give it": 1,
					"aborted by user before anyone agreed to this command: it did not run": 1,
					"kcodex ended before anyone agreed to this command: it did not run":    1,
				} {
					if n := bytes.Count(last, []byte(words)); n != want {
						s.t.Errorf("the last request has %q %d times, want %d", words, n, want)
					}
				}
			},
			want: []string{"", "", "", "", "", "", "", "", "", "", ""},
		},
		{
			// Lesson 111. Which commands run unasked is said in the tools, and is the same in
			// every request, whatever was asked about since.
			name: "one that only looks runs unasked, of others the user is told which part it is for; resumed; forked",
			config: func(c *kcodex.Config) {
				c.BypassApprovals, c.Tools = false, append(c.Tools, kcodex.ExecCommand())
				c.Shell, c.NoLoginShell = usershell.Shell{}.Named("bash"), true // whose startup files say nothing of echo
				c.CommandEnv = shellenv.Env{Base: shelltest.Env(t, shelltest.Home(t, nil))}
				c.Approve = func(_ context.Context, r kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
					return kcodex.ApprovalAnswer{Decision: kcodex.Denied}, nil
				}
			},
			replies: []modeltest.Reply{
				modeltest.Calls(run("c1", "echo yes")), modeltest.Calls(run("c2", "echo yes && make menu")), modeltest.Answer("好。"),
				modeltest.Calls(run("c3", "make menu")), modeltest.Answer("好。"), modeltest.Answer("好。"),
			},
			do: func(s *scene) {
				s.say("一")
				s.reopen(func(*kcodex.Config) {})
				s.say("二")
				s.goOn(s.agent.Fork(s.t.Context(), s.session.ID(), kcodex.ForkParams{SameCache: true}))
				s.say("三")
				sent := s.api.Requests()
				if n := bytes.Count(sent[len(sent)-1].Body, []byte("The user said no to this command")); n != 2 {
					s.t.Errorf("%d were asked about, want 2", n)
				}
			},
			want: []string{"", "", "", "", ""},
		},
		{
			// Lesson 112. What git has in its environment besides, the model is not told.
			name: "git runs unasked, until the repository has it start something",
			config: func(c *kcodex.Config) {
				c.BypassApprovals, c.Tools = false, append(c.Tools, kcodex.ExecCommand())
				c.Shell, c.NoLoginShell = usershell.Shell{}.Named("bash"), true
				c.CommandEnv = shellenv.Env{Base: shelltest.Env(t, shelltest.Home(t, nil))}
				c.Cwd = t.TempDir()
				gittest.Commit(t, c.Cwd)
			},
			replies: []modeltest.Reply{modeltest.Calls(run("c1", "git status --short")), modeltest.Answer("好。"), modeltest.Calls(run("c2", "git status --short")), modeltest.Answer("好。")},
			do: func(s *scene) {
				s.say("一")
				if err := os.WriteFile(filepath.Join(s.cfg.Cwd, ".git", "hooks", "post-index-change"), nil, 0o755); err != nil {
					s.t.Fatal(err)
				}
				s.say("二")
				if b := s.api.Requests()[3].Body; bytes.Contains(b, []byte("GIT_OPTIONAL_LOCKS")) || bytes.Count(b, []byte("did not run")) != 1 {
					s.t.Errorf("the model reads %s", b)
				}
			},
			want: []string{"", "", ""},
		},
		rules("gpt-6.2-sol"),
		rules("gpt-5.5"), // whose tools are not in the conversation, but before all of it
		{
			// What was said is taken back. What is left was sent before, and
			// the server has it: the Trail finds it there.
			name:    "a turn taken back",
			replies: answers(3),
			do: func(s *scene) {
				s.say("一")
				s.say("二")
				s.goOn(s.agent.Rollback(s.t.Context(), s.session.ID(), kcodex.RollbackParams{Turns: 1}))
				s.say("三")
			},
			want: []string{"", "input[5]"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &scene{t: t, api: apitest.New(t, tt.replies...), dir: filepath.Join(t.TempDir(), "sessions")}
			work := t.TempDir()
			if err := os.WriteFile(filepath.Join(work, "menu.txt"), []byte("鱼\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(work)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = root.Close() })
			cfg := kcodex.Config{APIKey: "test", BaseURL: s.api.URL(), ModelName: "gpt-6.2-sol", Effort: "low",
				Instructions: "你是跑堂。", Tools: []kcodex.Tool{kcodex.ReadFile(root)}, SessionsDir: s.dir, BypassApprovals: true}
			if tt.config != nil {
				tt.config(&cfg)
			}
			s.cfg = cfg
			if s.agent, err = kcodex.New(cfg); err != nil {
				t.Fatal(err)
			}
			s.goOn(s.agent.StartWith(t.Context(), tt.start))
			tt.do(s)
			if err := s.session.Close(); err != nil {
				t.Error(err)
			}
			if got := s.api.Breaks(); !slices.Equal(got, tt.want) {
				t.Errorf("the requests break at %q, want %q", got, tt.want)
			}
			note(seen, s.api)
		})
	}

	// The commands the user types are the session's: the facade has none.
	t.Run("a command of the user's", func(t *testing.T) {
		api := apitest.New(t, answers(2)...)
		s := session.Start(t.Context(), session.Config{Instructions: "你是跑堂。", Engine: engine.Config{ModelName: "gpt-6.2-sol",
			Model: model.Streaming{Client: &codexapi.Client{BaseURL: api.URL(), APIKey: "test"}}}})
		until := func(done func(session.Msg) bool) {
			for {
				ev, err := s.NextEvent(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if done(ev.Msg) {
					return
				}
			}
		}
		over := func(m session.Msg) bool { _, ok := m.(session.TurnComplete); return ok }
		for _, words := range []string{"一", "", "二"} {
			var err error
			if words == "" {
				_, err = s.Submit(t.Context(), session.RunUserShellCommand{Command: "echo hi"})
			} else {
				_, err = s.StartTurn(t.Context(), words)
			}
			if err != nil {
				t.Fatal(err)
			}
			until(over)
		}
		if err := s.ShutdownAndWait(t.Context()); err != nil {
			t.Error(err)
		}
		if got := api.Breaks(); !slices.Equal(got, []string{""}) {
			t.Errorf("the requests break at %q", got)
		}
		note(seen, api)
	})

	for _, k := range fragment.All() {
		if !seen[k.Kind] {
			t.Errorf("kcodex says %s, and no row above has it said between two requests: does the prefix hold when it is?", k.Kind)
		}
	}
}

// TestResumedSame: closed and resumed, a session sends what it would have sent
// if it had just gone on, byte for byte; and after that how hard the model is to
// think, which it says once more. Lesson 87.
func TestResumedSame(t *testing.T) {
	shop := t.TempDir()
	write(t, filepath.Join(shop, "AGENTS.md"), "只收现金。")
	var sent [2][]byte
	for i := range sent {
		s := &scene{t: t, api: apitest.New(t, answers(3)...), dir: filepath.Join(t.TempDir(), "sessions")}
		s.cfg = kcodex.Config{ModelName: "gpt-6.2-sol", Instructions: "你是跑堂。", SessionsDir: s.dir, Cwd: shop,
			Environment: &kcodex.Environment{NoTime: true}, AgentsMD: &kcodex.AgentsMD{RootMarkers: []string{}},
			DeveloperInstructions: "不赊账。", ManagedInstructions: "熟客也不赊。", Features: map[string]bool{"untrusted_as_tool_output": false},
			Model: model.Streaming{Client: &codexapi.Client{BaseURL: s.api.URL(), APIKey: "test"}}}
		var err error
		if s.agent, err = kcodex.New(s.cfg); err != nil {
			t.Fatal(err)
		}
		s.goOn(s.agent.StartWith(t.Context(), kcodex.StartOptions{}))
		in := kcodex.Input{kcodex.InputImage(onePixel), kcodex.InputText("这是什么？"), kcodex.InputContext(kcodex.Context{Key: "open_file", Text: "menu.txt"})}
		if _, err := s.session.RunInput(t.Context(), in, kcodex.SettingsUpdate{}, nil); err != nil {
			t.Fatal(err)
		}
		s.say("<environment_context><cwd>/elsewhere</cwd></environment_context>")
		if i == 1 {
			s.reopen(func(*kcodex.Config) {})
		}
		s.say("三")
		var body struct {
			Input json.RawMessage `json:"input"`
		}
		if err := json.Unmarshal(s.api.Requests()[2].Body, &body); err != nil {
			t.Fatal(err)
		}
		sent[i] = regexp.MustCompile(`"id":"msg_fake_\d+"`).ReplaceAll(body.Input, []byte(`"id":""`)) // the server's own
		if bytes.Contains(s.api.Requests()[2].Body, []byte("content_item")) {
			t.Error("the notes are sent")
		}
	}
	rest, ok := bytes.CutPrefix(sent[1], bytes.TrimSuffix(sent[0], []byte("]")))
	if !ok || string(rest) != `,{"type":"configuration_update","reasoning":{"effort":"low"}}]` {
		t.Errorf("gone on, it sends\n%s\nand resumed\n%s", sent[0], sent[1])
	}
}

// note adds to seen the kinds of what kcodex says that are in the requests
// api got.
func note(seen map[fragment.Kind]bool, api *apitest.Server) {
	for _, r := range api.Requests() {
		for _, k := range fragment.All() {
			mark := k.Open
			if k.Kind == fragment.Instructions { // it has no marks
				mark = "你是跑堂。"
			}
			sent, _ := json.Marshal(mark) // as it is in the body: \u003c for <
			seen[k.Kind] = seen[k.Kind] || bytes.Contains(r.Body, bytes.Trim(sent, `"`))
		}
	}
}

// onePixel is a PNG file, one grey pixel of it.
var onePixel = []byte("\x89PNG\x0d\x0a\x1a\x0a\x00\x00\x00\x0dIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x00\x00\x00\x00:~\x9bU\x00\x00\x00\x0aIDATx\x9cch\x00\x00\x00\x82\x00\x81w\xcdr\xb6\x00\x00\x00\x00IEND\xaeB`\x82")
