package fragment_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// Every message, letter by letter, as the lesson that brought it wrote it:
// one letter less, and the cache of every session that has it is lost.
func TestWords(t *testing.T) {
	for _, tt := range []struct {
		name       string
		got        codexapi.Item
		role, want string
	}{
		{"the instructions", fragment.New(fragment.Instructions, "你是店员。"), "developer", "你是店员。"},
		{"a turn stopped", fragment.Aborted(false, nil), "user", "<turn_aborted>\n" +
			"The user interrupted the previous turn on purpose. " +
			"If any tools/commands were aborted, they may have partially executed.\n</turn_aborted>"},
		{"with a command running on", fragment.Aborted(true, nil), "user", "<turn_aborted>\n" +
			"The user interrupted the previous turn on purpose. " +
			"Any running unified exec processes may still be running in the background. " +
			"If any tools/commands were aborted, they may have partially executed.\n</turn_aborted>"},
		{"and scripts stopped", fragment.Aborted(true, []int{3, 12}), "user", "<turn_aborted>\n" +
			"The user interrupted the previous turn on purpose. " +
			"Any running unified exec processes may still be running in the background. " +
			"Scripts that were running were stopped as well: wait says how far each got (cell IDs: 3, 12). " +
			"If any tools/commands were aborted, they may have partially executed.\n</turn_aborted>"},
		{"an answer filtered", fragment.Filtered(), "developer", "<content_filter_guidance>\n" +
			"Your previous response was blocked by a content filter. Do not treat this as a transient failure or try to " +
			"reproduce or work around the blocked content through repeated attempts, altered formatting, splitting, " +
			"encoding, tools, subagents, or later wakes. Briefly explain the limitation and offer a permitted " +
			"alternative. Continue unrelated authorized work.\n</content_filter_guidance>"},
		{"a command of the user's", fragment.ShellCommand("ls", 1, 1500*time.Millisecond, "没有"), "user",
			"<user_shell_command>\n<command>\nls\n</command>\n<result>\nExit code: 1\nDuration: 1.5000 seconds\n" +
				"Output:\n没有\n</result>\n</user_shell_command>"},
		{"the time", fragment.New(fragment.CurrentTime, "It is 2027-03-02 22:10:05 UTC."), "developer",
			"<current_time_reminder>It is 2027-03-02 22:10:05 UTC.</current_time_reminder>"},
		{"no time", fragment.New(fragment.TimeUnavailable, fragment.NoTime), "developer",
			"<current_time_unavailable>failed to read current time</current_time_unavailable>"},
		{"an answer that came late", fragment.New(fragment.QuestionReply, "\n[]\n"), "user",
			"<send_user_message_question_reply>\n[]\n</send_user_message_question_reply>"},
	} {
		if tt.got.Type != "message" || tt.got.Role != tt.role || len(tt.got.Content) != 1 || tt.got.Content[0].Text != tt.want {
			t.Errorf("%s: %s %q, want %s %q", tt.name, tt.got.Role, tt.got.Content, tt.role, tt.want)
		}
	}
}

// Each says, to kcodex and to nobody else, what it is: the note is made with
// the message, not read off its words, and is not sent.
func TestNoted(t *testing.T) {
	for _, s := range fragment.All() {
		it := fragment.New(s.Kind, "好")
		if k, _ := fragment.KindOf(it); k != s.Kind {
			t.Errorf("%s: noted as %q", s.Kind, k)
		}
		got, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		it.Notes = nil
		if want, _ := json.Marshal(it); string(got) != string(want) {
			t.Errorf("%s: the note is sent: %s", s.Kind, got)
		}
		if u := codexapi.UserMessage(fragment.Text(s.Kind, "好")); u.Notes != nil {
			t.Errorf("%s: the user typing the same words is noted as %+v", s.Kind, u.Notes)
		}
	}
}

// Body reads what New wrote, and nothing that only looks like it.
func TestBody(t *testing.T) {
	text := fragment.Text(fragment.CurrentTime, "十点")
	if body, ok := fragment.Body(fragment.CurrentTime, text); !ok || body != "十点" {
		t.Errorf("Body: %q, %v", body, ok)
	}
	for _, s := range []string{"", "十点", "现在：" + text, text + "。", strings.TrimSuffix(text, ">")} {
		if _, ok := fragment.Body(fragment.CurrentTime, s); ok {
			t.Errorf("Body takes %q", s)
		}
	}
	if _, ok := fragment.Body(fragment.TimeUnavailable, text); ok {
		t.Error("Body takes one kind for another")
	}
}

// Each kind is told apart from the others by its marks, and has a role a
// message of kcodex's may have.
func TestSpecs(t *testing.T) {
	seen := map[string]fragment.Kind{}
	for _, s := range fragment.All() {
		if s.Role != fragment.Developer && s.Role != fragment.User {
			t.Errorf("%s: role %q", s.Kind, s.Role)
		}
		if s.Role == fragment.User && s.Open == "" {
			t.Errorf("%s: a user message with no marks: the model takes it for what the user said", s.Kind)
		}
		if (s.Open == "") != (s.Close == "") {
			t.Errorf("%s: one mark: %q, %q", s.Kind, s.Open, s.Close)
		}
		if other, ok := seen[s.Open]; ok {
			t.Errorf("%s and %s have the same mark: %q", s.Kind, other, s.Open)
		}
		seen[s.Open] = s.Kind
	}
}

// What kcodex says in a session is said here, and nowhere else: no other
// package makes a developer message of its own, or writes one of the marks.
// (cmd/kcodex has commands from before there were sessions, which send a
// request by themselves; codexapi is what makes the messages.)
func TestNowhereElse(t *testing.T) {
	marks := []string{}
	for _, s := range fragment.All() {
		if s.Open != "" {
			marks = append(marks, s.Open, s.Close)
		}
	}
	files := 0
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch filepath.ToSlash(path) {
			case "../cmd", "../codexapi", "../fragment", "../examples", "../.git":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		files++
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				if n.Sel.Name == "DeveloperMessage" {
					t.Errorf("%s makes a developer message: say it in package fragment", fset.Position(n.Pos()))
				}
			case *ast.BasicLit:
				if n.Kind != token.STRING {
					return true
				}
				s, _ := strconv.Unquote(n.Value)
				for _, m := range marks {
					if strings.Contains(s, m) {
						t.Errorf("%s writes the mark %s: package fragment does", fset.Position(n.Pos()), m)
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 100 {
		t.Errorf("looked at %d files: is this the repository?", files)
	}
}
