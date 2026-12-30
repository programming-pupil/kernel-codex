package codemode

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/wash"
)

// showing runs script, which waits for whoever calls first at tools.look({}), and
// returns what it had shown by then, and what more by its end.
func showing(t *testing.T, script string, s Script) (first, last Outcome) {
	t.Helper()
	asked, answer := make(chan struct{}), make(chan struct{})
	s.Source = script
	s.Tools = []Tool{{Name: "look", Call: func(context.Context, string) func() Reply {
		close(asked)
		return func() Reply { <-answer; return Reply{Text: "ok"} }
	}}}
	c := Start(t.Context(), s)
	select {
	case <-asked:
	case <-c.Over():
		last, _ = c.Take()
		t.Fatal("the script did not call look: ", last.Err)
	}
	first, _ = c.Take()
	close(answer)
	<-c.Over()
	last, _ = c.Take()
	if last.Err != nil {
		t.Fatal(last.Err)
	}
	return first, last
}

func texts(o Outcome) (all []string) {
	for _, p := range o.Shown {
		if p.Type == "input_text" {
			all = append(all, p.Text)
		} else {
			all = append(all, "picture")
		}
	}
	return all
}

// TestWash: what a script shows is washed over all the texts that follow each
// other, up to a picture, whoever looks in between; the log has it as it was
// shown. A script that is not to be washed shows what it shows.
func TestWash(t *testing.T) {
	const script = `
		const out = "get\n  1%\r 45%\r\x1b[31m100%\x1b[0m\n";
		text(out + "again");
		for (let i = 0; i < 99; i++) text("again");
		image("data:image/png;base64,iVBORw0KGgo=");
		text("half \x1b[3");
		await tools.look({});
		text("1m a code?\r");
		text(JSON.stringify(out));
		for (let i = 0; i < 60; i++) text("bye");`
	for _, washed := range []bool{true, false} {
		log := &logged{}
		first, last := showing(t, script, Script{Wash: washed, Log: log})
		raw := "get\n  1%\r 45%\r\x1b[31m100%\x1b[0m\nagain" + strings.Repeat("\nagain", 99)
		more := "1m a code?\r\n" + `"get\n  1%\r 45%\r\u001b[31m100%\u001b[0m\n"` + strings.Repeat("\nbye", 60)
		want := []string{raw, "picture", "half \x1b[3", more}
		if washed { // the last line has no end, and is on its own
			want[0] = "get\n100%\nagain\n" + wash.Note(1, 99) + "again"
			want[2], want[3] = "half ", "[3\n1m a code?\r\n"+`"get\n  1%\r 45%\r\u001b[31m100%\u001b[0m\n"`+"\nbye\n"+wash.Note(1, 59)+"bye"
		}
		if got := append(texts(first), texts(last)...); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("washed %v:\n got %q\nwant %q", washed, got, want)
		}
		if first.Colored != washed || first.Washed != washed || last.Colored || last.Washed != washed {
			t.Errorf("washed %v: %v, %v, then %v, %v", washed, first.Washed, first.Colored, last.Washed, last.Colored)
		}
		if got := log.String(); got != raw+"\nhalf \x1b[3\n"+more {
			t.Errorf("washed %v: the log has %q", washed, got)
		}
	}
}

// TestWashedIsKnown: a line shown, looked at, and drawn over by one as long is as
// many bytes as before, and not the same.
func TestWashedIsKnown(t *testing.T) {
	first, last := showing(t, `text("abc"); await tools.look({}); text("\rabd")`, Script{Wash: true})
	if first.Washed || !last.Washed {
		t.Errorf("%v %q, then %v %q", first.Washed, texts(first), last.Washed, texts(last))
	}
}

// TestWashEndsAtAPicture: a text is over when a picture comes: half a code is none,
// and is there.
func TestWashEndsAtAPicture(t *testing.T) {
	first, _ := showing(t, `text("half \x1b[3"); image("data:image/png;base64,iVBORw0KGgo="); text("1mit"); await tools.look({})`, Script{Wash: true})
	if got, want := strings.Join(texts(first), "|"), "half [3|picture|1mit"; got != want || first.Colored {
		t.Errorf("%q, in color %v; want %q", got, first.Colored, want)
	}
}

// TestWashedBeforeItIsKept: of three megabytes of progress there is nothing to
// leave out.
func TestWashedBeforeItIsKept(t *testing.T) {
	// Under -race on a busy machine this takes more than the 5 seconds a script has.
	const script = `
		let out = "";
		for (let i = 0; i <= 10000; i++) out += "\r" + "#".repeat(i / 200) + i;
		for (let i = 0; i < 20; i++) text("package " + i + "\n" + out);
		await tools.look({});
		text("ok");`
	first, last := showing(t, script, Script{Wash: true, Limits: Limits{Shown: 4000, Busy: time.Minute, Memory: 1 << 30}})
	var want []codexapi.ContentPart
	var b strings.Builder
	for i := range 20 {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("package " + string(rune('0'+i/10)) + string(rune('0'+i%10)) + "\n" + strings.Repeat("#", 50) + "10000")
	}
	want = append(want, codexapi.TextPart(strings.ReplaceAll(b.String(), "package 0", "package ")))
	if got := texts(first); len(got) != 1 || got[0] != want[0].Text || first.Omitted != 0 {
		t.Errorf("%d bytes left out of %q\nwant %q", first.Omitted, got, want[0].Text)
	}
	if got := strings.Join(texts(last), "|"); got != "ok" {
		t.Errorf("then %q", got)
	}
}
