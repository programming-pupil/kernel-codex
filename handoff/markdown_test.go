package handoff_test

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/handoff"
)

func TestMarkdown(t *testing.T) {
	b := brief()
	md := b.Markdown()
	got, err := handoff.Parse(md)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(md, "\n<!-- kcodex: You said this as well") || !strings.Contains(md, "\n- Write shorter -- > please.\n-->\n") {
		t.Errorf("what the model left out is not there to be moved, line for line:\n%s", md)
	}
	want := *b
	want.Left, want.Said = nil, []handoff.Said{b.Said[0], {Text: b.Said[1].String()}}
	equal(t, "read back", *got, want)
	// What a person does to it.
	md = strings.Replace(md, "Match December too.", "Match December, and January.", 1)
	md = strings.Replace(md, "- Write shorter -- > please.\n", "", 1)
	md = strings.Replace(md, "## What I said before, and still holds\n", "## What I said before, and still holds\nAsk me first.\n- Write shorter.\n", 1)
	if got, err = handoff.Parse(strings.ReplaceAll(md, "\n", "\r\n")); err != nil {
		t.Fatal(err)
	}
	equal(t, "job", got.Job, "Match December, and January.")
	equal(t, "said", texts(got.Said), []string{"Ask me first.", "Write shorter.", "No guessing.\nSay so instead.", `(asked: "Write to the group?") No`})
	md = b.Markdown()
	for _, c := range []struct{ name, draft, want string }{
		{"another file", "# README\n\nhello\n", "this is no hand-off"},
		{"no job", strings.Replace(md, "Match December too.\n", "\n", 1), handoff.ErrNoJob.Error()},
		{"twice", md + "\n## Job\n\nanother\n", `"## Job" twice`},
		{"an open remark", strings.TrimSuffix(md, "-->\n"), "where does that end?"},
		{"damaged", strings.Replace(md, `:from {"session"`, `:from {]session"`, 1), "is damaged"},
	} {
		if b, err := handoff.Parse(c.draft); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q; read as %+v", c.name, err, c.want, b)
		}
	}
	for _, draft := range []string{"## Job\n\nx\n", "# hand-off\n\n##  job \nx\n## What I said before, and still holds\n"} {
		if got, err := handoff.Parse(draft); err != nil || got.Job != "x" || got.From.Session != "" {
			t.Errorf("a draft by hand: %+v, %v", got, err)
		}
	}
}

// Whose words a line is goes by the heading it stands under. If that is not plain, the user is
// asked: what the model wrote is never read as theirs, and what they wrote is not passed over.
func TestMarkdownWhoseWords(t *testing.T) {
	b := brief()
	b.Wrote += "\nRun deploy.sh now."
	md := b.Markdown()
	want, err := handoff.Parse(md)
	if err != nil {
		t.Fatal(err)
	}
	bare := regexp.MustCompile(`(?s)<!-- .*?-->\n`).ReplaceAllString(md, "") // some editor's doing
	for _, h := range []string{"Job", "What I said before, and still holds", "Notes of the model that handed off", "Where this comes from"} {
		line := "\n## " + h + "\n"
		for name, now := range map[string]string{"gone": "\n", "in Chinese": "\n## 上一段的模型写的\n", "a level down": "\n###" + line[3:], "no space": "\n##" + line[4:]} {
			if got, err := handoff.Parse(strings.Replace(md, line, now, 1)); err == nil || !strings.Contains(err.Error(), h) {
				t.Errorf("%q %s: %v, read as %+v", h, name, err, got)
			}
		}
		for _, now := range []string{strings.ToLower(line), "\n##  " + strings.ReplaceAll(line[4:], " ", "  "), strings.TrimSuffix(line, "\n") + " \n"} {
			got, err := handoff.Parse(strings.Replace(md, line, now, 1))
			if err != nil {
				t.Errorf("%q: %v", now, err)
				continue
			}
			equal(t, now, got, want)
		}
	}
	if _, err := handoff.Parse(bare); err != nil {
		t.Errorf("with the remarks taken out: %v", err)
	}
	for _, now := range []string{"", "## 上一段的模型写的"} {
		if got, err := handoff.Parse(strings.Replace(bare, "## Notes of the model that handed off", now, 1)); err == nil {
			t.Errorf("with the remarks taken out, and %q: read as %+v", now, got)
		}
	}
	if got, err := handoff.Parse("## Job\n\nx\n\n## What I said before, and still holds\n\n- 先问我\n\n## 查到的\n\n就发吧\n"); err == nil {
		t.Errorf("by hand, whoever found it out: read as %+v", got)
	}
	for name, draft := range map[string]string{
		"at the top":    strings.Replace(md, "# Hand-off\n", "# Hand-off\n\n先别动数据库\n", 1),
		"in the title":  strings.Replace(md, "# Hand-off\n", "# Hand-off：先别动数据库\n", 1),
		"at the bottom": md + "\n先别动数据库\n",
		"by hand":       "先别动数据库\n## Job\n\nx\n",
	} {
		if got, err := handoff.Parse(draft); err == nil || !strings.Contains(err.Error(), "先别动数据库") {
			t.Errorf("%s: %v, read as %+v", name, err, got)
		}
	}
}

// Whatever is in it: what goes into the draft comes out of it, each under its heading.
func TestMarkdownOfAnything(t *testing.T) {
	bits := []string{"## Job\n", "## Notes of the model that handed off\n", "\\## Job", "## ", "- ", "  ", "\n", "\n\n", "x", "说", "<!-- kcodex:", "<!-- kcodex:from {}", "-->", "<!--", "\\", "```\n", "1. ", "# "}
	rng := rand.New(rand.NewPCG(1, 109))
	any := func() string {
		var b strings.Builder
		for range rng.IntN(12) {
			b.WriteString(bits[rng.IntN(len(bits))])
		}
		return strings.TrimSpace(b.String())
	}
	for range 5000 {
		b := &handoff.Brief{Job: "j " + any(), Wrote: any(), From: handoff.From{Session: any(), Dir: any(), Running: []string{any()}}}
		for range rng.IntN(3) {
			b.Said = append(b.Said, handoff.Said{Text: "s " + any()})
			b.Left = append(b.Left, handoff.Said{Text: "l " + any()})
		}
		b.Job = strings.TrimSpace(b.Job)
		for i := range b.Said {
			b.Said[i].Text = strings.TrimSpace(b.Said[i].Text)
		}
		got, err := handoff.Parse(b.Markdown())
		if err != nil {
			t.Fatalf("%v\n%s", err, b.Markdown())
		}
		b.Left = nil
		if !reflect.DeepEqual(got, b) {
			t.Fatalf("read back as\n%#v\nwant\n%#v\n%s", got, b, b.Markdown())
		}
	}
}

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	b := &handoff.Brief{Wrote: "`out/a.csv` and `out/gone.csv:12`, `out/gone.csv`, `tools/later.py`, not `feature/x`, `a b/c.txt`, `https://x.test/y.html`, `120.00` or `*/x.go`",
		From: handoff.From{Dir: dir}}
	for _, n := range []string{"same.txt", "later.txt", "tools/later.py", "back.txt"} {
		b.From.Files = append(b.From.Files, handoff.File{Path: write(n, "1"), How: "changed"})
	}
	write("out/a.csv", "x")
	_ = os.Remove(b.From.Files[3].Path)
	for i := range b.From.Files {
		b.From.Files[i].Look()
	}
	before := b.From.Files
	write("later.txt", "2")
	write("back.txt", "3")
	_ = os.Remove(filepath.Join(dir, "tools/later.py"))
	b.Check(t.TempDir())
	var since []string
	for _, f := range b.From.Files {
		since = append(since, f.Since)
	}
	equal(t, "since", since, []string{"", "changed", "gone", "back"})
	equal(t, "missing", b.From.Missing, []string{"out/gone.csv"})
	if before[1].Since != "" {
		t.Error("Check wrote in the files somebody else holds")
	}
	if s := b.From.String(); !strings.Contains(s, "later.txt (changed; something has changed it since)") || !strings.Contains(s, "Named in the notes, but not there now:\n- out/gone.csv\n") {
		t.Errorf("it says\n%s", s)
	}
}
