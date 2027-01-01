package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/provider"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 95: kcodex exec compact.

// said is what the user and the model said in items, and what a summary says,
// each cut to its first 40 characters.
func said(items []codexapi.Item) string {
	var got []string
	for _, it := range items {
		if it.Type != "message" || it.Role == "developer" {
			continue
		}
		text := it.Content[0].Text
		switch {
		case strings.HasPrefix(text, "<conversation_summary>"):
			_, text, _ = strings.Cut(text, "\n\n")
			text = strings.TrimSuffix(text, "\n</conversation_summary>")
		case it.Role == "user" && userinput.ByKcodex(it.Content): // where it runs
			continue
		}
		got = append(got, string([]rune(text)[:min(40, len([]rune(text)))]))
	}
	return strings.ReplaceAll(strings.Join(got, " | "), "\n", " ")
}

func exec0(t *testing.T, args ...string) (stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	if code := run(args, &out, &errs); code != 0 {
		t.Fatalf("%q: exit code %d, stderr:\n%s", args, code, errs.String())
	}
	return out.String(), errs.String()
}

// TestExecCompact: the session's conversation gives way to the summary, which is
// what stdout gets; exec resume goes on from it; the rollback brings the long one
// back; and it is a turn like others for the search, and for what it cost.
func TestExecCompact(t *testing.T) {
	configHome(t, "", "")
	long := strings.Repeat("三号桥的端口是 7311。", 60)
	m := modeltest.New(t, modeltest.Answer(long),
		modeltest.Answer("## Task\n查端口"), modeltest.Answer("7311。"), modeltest.Answer("7311，没错。"))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "三号桥的端口是多少？")
	stdout, stderr := exec0(t, "exec", "compact", id, "端口", "一个别丢")
	if stdout != "## Task\n查端口\n" {
		t.Errorf("stdout %q", stdout)
	}
	for _, want := range []string{"makes the conversation short\nto keep above all:\n端口 一个别丢\n", "context compacted: about ", " tokens → about ",
		"\n1 message of yours kept word for word\nsummary\n## Task\n查端口\n"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr has no %q:\n%s", want, stderr)
		}
	}
	if in := m.Prompts()[1].Input; !strings.Contains(in[len(in)-1].Content[0].Text, "\n端口 一个别丢\n") {
		t.Errorf("the request says %q", in[len(in)-1].Content[0].Text)
	}
	execRun(t, "resume", id, "再说一遍？")
	if got, want := said(m.Prompts()[2].Input), "三号桥的端口是多少？ | ## Task 查端口 | 再说一遍？"; got != want {
		t.Errorf("resumed, the model reads %q, want %q", got, want)
	}

	if out, _ := exec0(t, "sessions", "usage", "-requests", id); strings.Count(out, "compact") != 1 {
		t.Errorf("sessions usage:\n%s", out)
	}
	// Each was said once, whatever holds it now.
	if out, _ := exec0(t, "sessions", "search", "7311"); strings.Count(out, "7311") < 1 || strings.Count(out, id) != 1 {
		t.Errorf("sessions search:\n%s", out)
	}
	if out, _ := exec0(t, "sessions", "rollback", "-turns", "2", id); !strings.Contains(out, "turn 2  (made the conversation short") || !strings.Contains(out, "turn 3  再说一遍？") {
		t.Errorf("sessions rollback:\n%s", out)
	}
	execRun(t, "resume", id, "是吗？")
	if got, want := said(m.Prompts()[3].Input), "三号桥的端口是多少？ | "+string([]rune(long)[:40])+" | 是吗？"; got != want {
		t.Errorf("rolled back and resumed, the model reads %q, want %q", got, want)
	}
}

// TestExecCompactForked: a fork takes the conversation as it is at the turn it
// is cut at: short after it, long before.
func TestExecCompactForked(t *testing.T) {
	configHome(t, "", "")
	long := strings.Repeat("端口是 7311。", 100)
	m := modeltest.New(t, modeltest.Answer(long), modeltest.Answer("## Task\n查端口"), modeltest.Answer("好。"), modeltest.Answer("好。"), modeltest.Answer("好。"))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "端口？")
	exec0(t, "exec", "compact", "-last")
	execRun(t, "fork", id, "压过的")
	execRun(t, "fork", "-before", "2", id, "没压的")
	execRun(t, "fork", "-copy", id, "压过的，抄一份")
	for i, want := range []string{"端口？ | ## Task 查端口 | 压过的", "端口？ | " + string([]rune(long)[:40]) + " | 没压的", "端口？ | ## Task 查端口 | 压过的，抄一份"} {
		if got := said(m.Prompts()[2+i].Input); got != want {
			t.Errorf("fork %d: the model reads %q, want %q", i+1, got, want)
		}
	}
}

// TestExecCompactNot: no summary, and what else can stand in the way: exit 1, the
// session as it was.
func TestExecCompactNot(t *testing.T) {
	configHome(t, "", "")
	calls := modeltest.Calls(modeltest.Call("c1", "read_file", `{"path":"go.mod"}`))
	m := modeltest.New(t, modeltest.Answer(strings.Repeat("端口是 7311。", 100)), calls, calls, calls, modeltest.Answer("好。"))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "端口？")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "compact", id}, &stdout, &stderr); code != 1 || stdout.Len() > 0 {
		t.Errorf("exit code %d, stdout %q", code, stdout.String())
	}
	if want := "no summary: it called read_file; asking again\nno summary: it called read_file; asking again\nno summary: it called read_file\n" +
		"ERROR: the conversation was not compacted, and is as it was: the model wrote no summary: it called read_file\n"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr:\n%s\nwant in it:\n%s", stderr.String(), want)
	}
	execRun(t, "resume", id, "接着来")
	if got := said(m.Prompts()[4].Input); !strings.HasPrefix(got, "端口？ | 端口是 7311。") {
		t.Errorf("the model reads %q", got)
	}

	for _, tt := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{}, 2, "exec compact: give the session's id, or -last"},
		{[]string{"-ephemeral", id}, 2, "exec compact: -ephemeral"},
		{[]string{"-all", id}, 2, "exec compact: -all goes with -last"},
		{[]string{"-i", "a.png", id}, 2, "exec compact: -i"},
		{[]string{"nobody"}, 1, `exec compact: "nobody" is no session id`},
	} {
		stderr.Reset()
		if code := run(append([]string{"exec", "compact"}, tt.args...), &stdout, &stderr); code != tt.code || !strings.Contains(stderr.String(), tt.want) {
			t.Errorf("exec compact %q: exit code %d, stderr:\n%s", tt.args, code, stderr.String())
		}
	}
	t.Chdir(t.TempDir())
	stderr.Reset()
	if code := run([]string{"exec", "compact", "-last"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "no session ran here") {
		t.Errorf("-last where none ran: exit code %d, stderr:\n%s", code, stderr.String())
	}
}

// TestExecCompactSuspended: a turn in the middle of its work is gone on with
// first: its note stays for exec resume.
func TestExecCompactSuspended(t *testing.T) {
	home, id, path := suspendedExec(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	useModel(t, modeltest.New(t))
	t.Setenv("KCODEX_HOME", home)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "compact", id}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "turn 1 is suspended: kcodex exec resume "+id) {
		t.Errorf("exit code %d, stderr:\n%s", code, stderr.String())
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Errorf("the session's file changed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, rollout.SuspendedSubDir, id+".json")); err != nil {
		t.Errorf("the note is gone: %v", err)
	}
}

// TestExecCompactQuestions: a question of the model's that was not answered stays,
// and exec resume asks it again as if nothing had been made short; the answer finds
// it. Until Lesson 99 it was gone with the rest, and the user was told so.
func TestExecCompactQuestions(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(asyncCall("c1", whichAsync)), modeltest.Answer(strings.Repeat("没删，等你定。", 100)),
		modeltest.Answer("## Task\n删过期的笔记"), modeltest.Answer("1 删了。"))
	execAt(t, m)
	screen := runs(t, "exec", "-yolo", "-ask-wait", "1ms", "把过期的笔记删掉").ends()
	id := regexp.MustCompile(`exec resume -yolo (\S+) asks again`).FindStringSubmatch(screen)
	if id == nil {
		t.Fatalf("exec does not say what is left:\n%s", screen)
	}
	atTerminal(t, "")
	useTerminal(t, false)
	if _, stderr := exec0(t, "exec", "compact", "-yolo", id[1]); strings.Contains(stderr, "warning") ||
		!strings.Contains(stderr, "\n1 message of yours kept word for word\ngoes on, and the model is told of it: not answered yet: 1 question\nsummary\n") {
		t.Errorf("stderr:\n%s", stderr)
	}
	p := runs(t, "exec", "resume", "-yolo", "-color", "never", id[1])
	if screen := p.sees("> "); !strings.Contains(screen, "--------\n1 question of the model's not answered yet\nquestion\n删哪几条？\n  1. 1 和 3\n") {
		t.Errorf("asked again:\n%s", screen)
	}
	p.types("只删 1，先备份\n")
	p.ends()
	if got, want := replies(m), []string{kc.ReplyMessage(reply("c1", 0, "删哪几条？", "只删 1，先备份"))}; !slices.Equal(got, want) {
		t.Errorf("the model reads %q, want %q", got, want)
	}
	if got, want := said(m.Prompts()[3].Input), "把过期的笔记删掉 | ## Task 删过期的笔记 | <send_user_message_question_reply> [{\"an"; got != want {
		t.Errorf("the model is sent %s\nwant %s", got, want)
	}
}

// TestExecCompactPrompt: compact_prompt in config.toml asks in its own words, and
// what the model says to them is the summary, headings or none.
func TestExecCompactPrompt(t *testing.T) {
	configHome(t, "compact_prompt = \"用一句话说清楚。\"\n", "")
	m := modeltest.New(t, modeltest.Answer(strings.Repeat("端口是 7311。", 100)), modeltest.Answer("查端口，7311。"))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "端口？")
	if stdout, _ := exec0(t, "exec", "compact", id); stdout != "查端口，7311。\n" {
		t.Errorf("stdout %q", stdout)
	}
	in := m.Prompts()[1].Input
	if got, want := in[len(in)-1].Content[0].Text, "<compaction_prompt>\n用一句话说清楚。\n</compaction_prompt>"; got != want {
		t.Errorf("asked with %q, want %q", got, want)
	}
}

// TestExecAutoCompact: what kcodex exec says as a conversation is made short by itself,
// before a turn and within one, and where it is still too long. Lesson 96.
func TestExecAutoCompact(t *testing.T) {
	configHome(t, "model_context_window = 40000\nmodel_auto_compact_token_limit = 8200\n", "")
	summary := "## Task\n查端口\n## Next\n一\n二\n三\n四\n五"
	m := modeltest.New(t, costing("7311。", 5_000, 10),
		costing(summary, 8_000, 90), costing("7312。", 8_300, 10),
		modeltest.Answer("不写了。"), modeltest.Answer("不写了。"), modeltest.Answer("不写了。"),
		costing("7313。", 8_400, 10))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "三号桥的端口是多少？")
	long := "四号桥呢？"
	for tokencount.Item(codexapi.UserMessage(long)) < 3_500 {
		long += "四号桥呢？"
	}
	_, stderr := exec0(t, "exec", "resume", id, long)
	for _, want := range []string{" tokens, and the line is at 8,200: making it short before the turn starts\ncontext compacted: about ",
		"\n1 message of yours kept word for word\nsummary\n## Task\n查端口\n## Next\n一\n二\n三\n… +2 lines\n", "7312。\n"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr has no %q:\n%s", want, stderr)
		}
	}
	var out, errs bytes.Buffer
	if code := run([]string{"exec", "resume", id, "五号呢？"}, &out, &errs); code != 1 || !strings.Contains(errs.String(), "the conversation was not compacted, and is as it was: the model wrote no summary") {
		t.Errorf("exit code %d:\n%s", code, errs.String())
	}
	out.Reset()
	errs.Reset()
	if code := run([]string{"exec", "resume", id, strings.Repeat("一行贴进来的日志\n", 9_000)}, &out, &errs); code != 1 || !strings.Contains(errs.String(), "ERROR: your message is too long for ") ||
		!strings.Contains(errs.String(), "It was not sent, and is not in the conversation. What takes the room, about: your messages ") {
		t.Errorf("exit code %d:\n%s", code, errs.String())
	}
	if stdout, stderr := exec0(t, "exec", "resume", "-c", "features.auto_compaction=false", id, "六号呢？"); stdout != "7313。\n" || strings.Contains(stderr, "making it short") {
		t.Errorf("off: stdout %q, stderr:\n%s", stdout, stderr)
	}
}

// TestExecTooLong: what kcodex exec says as the conversation does not fit the request for
// its summary, and as the server finds one too long that kcodex did not. Lesson 97.
func TestExecTooLong(t *testing.T) {
	configHome(t, "model_context_window = 40000\n", "")
	long := modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: "Your input exceeds the context window of this model."})
	story := "7311。"
	for tokencount.Item(codexapi.UserMessage(story)) < 12_200 {
		story += "三号桥的端口改过一次。"
	}
	m := modeltest.New(t, modeltest.Answer(story), modeltest.Answer(story), modeltest.Answer(story),
		modeltest.Answer("## Task\n查端口"), modeltest.Answer(story+"7314。"),
		long, long, modeltest.Answer("## Task\n再查端口"), modeltest.Answer(story+"7315。"),
		long, long, long, long)
	useModel(t, m)
	workDir(t)
	const off = "features.read_only_commands=false" // the sizes are those of a request without a shell
	id, _ := execRun(t, "-c", off, "一号桥的端口是多少？")
	exec0(t, "exec", "resume", "-c", off, id, "二号呢？")
	exec0(t, "exec", "resume", "-c", off, id, "三号呢？")
	for _, tt := range []struct {
		say  string
		want []string
	}{
		{"四号呢？", []string{" tokens, and the line is at 36,000: making it short before the turn starts\nall of it does not fit the window, not even for the summary: it goes with about ",
			" tokens, without the first ", " reply. The session keeps all of it\ncontext compacted: about ", "7314。\n"}},
		{"五号呢？", []string{" tokens, which the server found too long: making it short before the turn starts\n", "\ntoo long for the server: the request for the summary goes with about ",
			"\ncontext compacted: about ", "warning: the server says that a request was too long for ", "put model_context_window = ", "7315。\n"}},
	} {
		_, stderr := exec0(t, "exec", "resume", "-c", off, id, tt.say)
		for _, want := range tt.want {
			if !strings.Contains(stderr, want) {
				t.Fatalf("%s: stderr has no %q:\n%s", tt.say, want, stderr)
			}
		}
	}
	var out, errs bytes.Buffer
	if code := run([]string{"exec", "resume", id, "六号呢？"}, &out, &errs); code != 1 || !strings.Contains(errs.String(), "the conversation was not compacted, and is as it was: the request for the summary was sent 3 times, shorter each time, ") {
		t.Errorf("exit code %d:\n%s", code, errs.String())
	}
}

// TestExecHandover: what kcodex exec says as the session goes on with a model that takes
// less: who sums the conversation up, and who does if that one cannot. Lesson 98.
func TestExecHandover(t *testing.T) {
	configHome(t, "", "")
	full := func(s string) modeltest.Reply { return costing(s, 300_000, 10) }
	m := modeltest.New(t, full("7311。"),
		modeltest.Answer("## Task\n查端口"), modeltest.Answer("7312。"), full("7313。"),
		modeltest.Answer("## Task\n再查端口"), full("7314。"),
		modeltest.Fail(&codexapi.APIError{StatusCode: 404, Code: "model_not_found", Message: "The model `gpt-6.1-sol` does not exist or you do not have access to it."}))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "-m", "gpt-6.1-sol", "一号桥的端口是多少？")
	const sol, luna = "gpt-6.1-sol", "gpt-6-luna"
	for _, tt := range []struct {
		args  []string
		asked []string
		want  []string
	}{
		{[]string{"resume", "-m", luna, id, "二号呢？"}, []string{sol, luna},
			[]string{" tokens, and the line is at 258,400: making it short before the turn starts. gpt-6.1-sol sums it up: it answered last, and takes more\ncontext compacted: about 300,", "7312。\n"}},
		{[]string{"resume", "-m", sol, id, "三号呢？"}, []string{sol}, []string{"7313。\n"}},
		{[]string{"compact", "-m", luna, id}, []string{sol},
			[]string{" tokens, and the line is at 258,400: making it short. gpt-6.1-sol sums it up: it answered last, and takes more\ncontext compacted: about 300,"}},
		{[]string{"resume", "-m", sol, id, "四号呢？"}, []string{sol}, []string{"7314。\n"}},
	} {
		before := len(m.Prompts())
		_, stderr := exec0(t, append([]string{"exec"}, tt.args...)...)
		for _, want := range tt.want {
			if !strings.Contains(stderr, want) {
				t.Errorf("%q: stderr has no %q:\n%s", tt.args, want, stderr)
			}
		}
		var asked []string
		for _, p := range m.Prompts()[before:] {
			asked = append(asked, p.Model)
		}
		if !slices.Equal(asked, tt.asked) {
			t.Errorf("%q: asked %q, want %q", tt.args, asked, tt.asked)
		}
	}
	// What the server counted is far more than there is: nothing fits, for luna.
	var out, errs bytes.Buffer
	code := run([]string{"exec", "resume", "-m", luna, id, "五号呢？"}, &out, &errs)
	const no = "gpt-6.1-sol cannot sum it up (HTTP 404 model_not_found: The model `gpt-6.1-sol` does not exist or you do not have access to it.): gpt-6-luna does, from as much of it as fits\n"
	const nor = "is as it was: gpt-6.1-sol could not sum it up (HTTP 404 model_not_found: The model `gpt-6.1-sol` does not exist or you do not have access to it.), nor could gpt-6-luna (there is no room to ask"
	if code != 1 || !strings.Contains(errs.String(), no) || !strings.Contains(errs.String(), nor) {
		t.Errorf("exit code %d:\n%s", code, errs.String())
	}
}

// TestGoingOn: what the user reads of what goes on.
func TestGoingOn(t *testing.T) {
	for _, tt := range []struct {
		g    kc.Going
		want string
	}{
		{kc.Going{Commands: []int{1000}}, "goes on, and the model is told of it: 1 command (1000)"},
		{kc.Going{Commands: []int{1000, 1001}, Scripts: []int{3}, Stored: 1, Questions: 2},
			"goes on, and the model is told of it: 2 commands (1000, 1001); 1 script (3); stored: 1 value; not answered yet: 2 questions"},
	} {
		if got := goingOn(tt.g); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.g, got, tt.want)
		}
	}
}

// TestExecCompactStill: what a command printed is in a file, and the user reads that the
// model knows where.
func TestExecCompactStill(t *testing.T) {
	configHome(t, "", "")
	useModel(t, modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "exec_command", `{"cmd":"i=0; while [ $i -lt 4000 ]; do i=$((i+1)); echo \"$i sent, and the next\"; done"}`)),
		modeltest.Answer(strings.Repeat("都发完了。", 100)), modeltest.Answer("## Task\n发通知")))
	workDir(t)
	id, _ := execRun(t, "-yolo", "发一下通知")
	if _, stderr := exec0(t, "exec", "compact", id); !strings.Contains(stderr, "\n1 message of yours kept word for word\nthe model still has: where to find 1 saved output\nsummary\n") {
		t.Errorf("stderr:\n%s", stderr)
	}
}

// TestStillHas: what the user reads of what the model has still.
func TestStillHas(t *testing.T) {
	for _, tt := range []struct {
		s    kc.Still
		want string
	}{
		{kc.Still{Outputs: 1}, "the model still has: where to find 1 saved output"},
		{kc.Still{Lost: []string{"page", "ticket"}}, "no room for what the program told it before: page, ticket. Brought again, it is told again"},
		{kc.Still{Brought: 2, Lost: []string{"page"}}, "the model still has: 2 things the program told it\nno room for what the program told it before: page. Brought again, it is told again"},
		{kc.Still{Tools: []string{"billing.refund", "crm__find"}, Brought: 1, Outputs: 2, Pictures: 3},
			"the model still has: 2 tools it found (billing.refund, crm__find); 1 thing the program told it; where to find 2 saved outputs; where to find 3 pictures"},
	} {
		if got := strings.Join(stillHas(tt.s), "\n"); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.s, got, tt.want)
		}
	}
}

// TestExecByServer: compact_with = "server" in config.toml. exec compact says that there is
// nothing to read, and stdout gets nothing; the next request has what the server made; and
// words to keep are for the model, which exec says. Lesson 102.
func TestExecByServer(t *testing.T) {
	configHome(t, "compact_with = \"server\"\n", "")
	long := strings.Repeat("三号桥的端口是 7311。", 60)
	m := modeltest.New(t, modeltest.Answer(long), modeltest.Items(modeltest.Sealed("gpt-6-luna", 1_234)), modeltest.Answer(long),
		modeltest.Answer("## Task\n查端口"), modeltest.Answer(long), modeltest.Answer("好。"), modeltest.Answer("## Task\n查端口"))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "-m", "gpt-6-luna", "三号桥的端口是多少？")
	stdout, stderr := exec0(t, "exec", "compact", "-m", "gpt-6-luna", id)
	want := "\n1 message of yours kept word for word\nno summary\nthe server made it short: 1,234 characters, and only the server can read them, for gpt-6-luna and models of its kind. The session's file keeps all that was said\n"
	if stdout != "" || !strings.Contains(stderr, want) || strings.Contains(stderr, "warning") {
		t.Errorf("stdout %q, stderr:\n%s\nwant in it:\n%s", stdout, stderr, want)
	}
	if in := m.Prompts()[1].Input; in[len(in)-1].Type != "compaction_trigger" {
		t.Errorf("it asks with %+v", in[len(in)-1])
	}
	execRun(t, "resume", "-m", "gpt-6-luna", id, "再说一遍？")
	if in := m.Prompts()[2].Input; !slices.ContainsFunc(in, codexapi.Item.IsSealed) {
		t.Errorf("the next request has nothing the server made: %q", said(in))
	}
	stdout, stderr = exec0(t, "exec", "compact", "-m", "gpt-6-luna", id, "端口")
	if stdout != "## Task\n查端口\n" || !strings.Contains(stderr, "not made short by the server: what is to be kept above all, only the model can be told. The model writes a summary instead\n") {
		t.Errorf("stdout %q, stderr:\n%s", stdout, stderr)
	}
	if out, _ := exec0(t, "sessions", "rollback", "-turns", "3", id); !strings.Contains(out, "turn 2  (made the conversation short") {
		t.Errorf("sessions rollback:\n%s", out)
	}

	// A server that answers, and makes nothing short.
	execRun(t, "resume", "-m", "gpt-6-luna", id, "再来")
	_, stderr = exec0(t, "exec", "compact", "-m", "gpt-6-luna", id)
	if !strings.Contains(stderr, "not made short by the server: there is nothing in its reply that it made of the conversation. The model writes a summary instead; the server is not asked again in this session\n") {
		t.Errorf("stderr:\n%s", stderr)
	}
	// What a server says ends with a period of its own.
	got := notByServer(engine.NotByServer{N: 1, Err: &codexapi.APIError{StatusCode: 400, Code: "invalid_value", Message: "Invalid value: 'compaction_trigger'."}, Never: true})
	if want := "not made short by the server: HTTP 400 invalid_value: Invalid value: 'compaction_trigger'. The model writes a summary instead; the server is not asked again in this session"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestExecByServerCannot: the provider is not known to make conversations short: exec says so,
// and how it would be told, and has the model do it. Lesson 102.
func TestExecByServerCannot(t *testing.T) {
	const gateway = "model_provider = \"gw\"\ncompact_with = \"server\"\n[model_providers.gw]\nname = \"Gateway\"\nbase_url = \"http://127.0.0.1:1/v1\"\n"
	for config, warns := range map[string]bool{gateway: true, gateway + "[model_providers.gw.capabilities]\nremote_compaction = \"v2\"\n": false} {
		configHome(t, config, "")
		useModel(t, modeltest.New(t, modeltest.Answer("好。")))
		workDir(t)
		_, stderr := exec0(t, "exec", "-m", "gpt-6-luna", "你好")
		if got := strings.Contains(stderr, `kcodex: warning: compact_with = "server" is ignored: provider gw is not known to make conversations short (capabilities.remote_compaction = "v2" says it does)`); got != warns {
			t.Errorf("%s: warned: %v, stderr:\n%s", config, got, stderr)
		}
	}
	if by, _ := compactBy(kc.ByServer, "gw", provider.Info{}); by != kc.ByModel {
		t.Errorf("made short by %q all the same", by)
	}
}
