package session

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 103: what the server made of the conversation, and who can open it.

// TestOpens: what is known of who made it, and who is to read it.
func TestOpens(t *testing.T) {
	at := func(provider string, change ...func(*Config)) *Config {
		c := &Config{Provider: provider}
		c.Engine.Model = modeltest.New(t)
		for _, f := range change {
			f(c)
		}
		return c
	}
	chat := func(c *Config) { c.Engine.Model = model.Chat{} }
	makesNone := func(c *Config) { c.NoCompaction = true }
	by := func(name, hash, provider string) rollout.SealedBy {
		return rollout.SealedBy{Model: name, CompHash: hash, Provider: provider}
	}
	m := func(name, hash string) models.Info { return models.Info{Slug: name, CompHash: hash} }
	luna := by("gpt-6-luna", "3000", "openai")
	for _, tt := range []struct {
		name string
		c    *Config
		m    models.Info
		by   rollout.SealedBy
		want opens
	}{
		{"the same model", at("openai"), m("gpt-6-luna", "3000"), luna, doesOpen},
		{"one of the same family", at("openai"), m("gpt-6.2-sol", "3000"), luna, doesOpen},
		{"one of another", at("openai"), m("gpt-5.5", "2911"), luna, cannotOpen},
		{"the same name, of another family by now", at("openai"), m("gpt-6-luna", "4000"), luna, cannotOpen},
		{"one that says nothing of its family", at("openai"), m("gpt-5.4-nano", ""), luna, mayOpen},
		{"what such a one made", at("openai"), m("gpt-6-luna", "3000"), by("gpt-5.4-nano", "", "openai"), mayOpen},
		{"what it made itself, and it says nothing of its family", at("openai"), m("mine", ""), by("mine", "", "openai"), doesOpen},
		{"nobody knows who made it", at("openai"), m("gpt-6-luna", "3000"), rollout.SealedBy{}, mayOpen},
		{"the program does not say who the provider is: it is OpenAI", at(""), m("gpt-6-luna", "3000"), luna, doesOpen},
		{"made at no provider that is known", at("openai"), m("gpt-6-luna", "3000"), by("gpt-6-luna", "3000", ""), doesOpen},

		{"another server, which makes some itself", at("azure"), m("gpt-6-luna", "3000"), luna, mayOpen},
		{"and a model of another family there", at("azure"), m("gpt-5.5", "2911"), luna, cannotOpen},
		{"another server, which makes none", at("corp", makesNone), m("gpt-6-luna", "3000"), luna, cannotOpen},
		{"one that makes none, and made this", at("corp", makesNone), m("mine", ""), by("mine", "", "corp"), doesOpen},
		{"an API that has no place for it", at("openai", chat), m("gpt-6-luna", "3000"), luna, cannotOpen},
	} {
		if got := tt.c.opens(tt.m, tt.by); got != tt.want {
			t.Errorf("%s: %d, want %d", tt.name, got, tt.want)
		}
	}
}

// TestWhoMadeIt: the session knows who made what is in it, and so does whoever goes on from
// its file; a summary in its place, and nobody made anything.
func TestWhoMadeIt(t *testing.T) {
	pl := town()
	s, path := at(t, pl, reads, func(c *Config) { c.CompactBy, c.Provider = compact.ByServer, "azure" })
	check := func(when string, sealed bool, want rollout.SealedBy) {
		t.Helper()
		r, _ := fromFile(t, path)
		if (s.sealedBy != nil) != sealed || (r.sealedBy != nil) != sealed || sealed && (*s.sealedBy != want || *r.sealedBy != want) {
			t.Errorf("%s: %+v, and in the file %+v; want %+v", when, s.sealedBy, r.sealedBy, want)
		}
		if got := s.madeBy(); got != want {
			t.Errorf("%s: made by %+v, want %+v", when, got, want)
		}
	}
	pl.reply = func(int, model.Prompt) modeltest.Reply { return modeltest.Answer(strings.Repeat(long, 5)) }
	turn(t, s, "一")
	check("nothing was made yet: whoever answered", false, rollout.SealedBy{Model: "big", CompHash: "h-big"})
	if _, done := compactNow(t, s, ""); done.Err != nil {
		t.Fatal(done.Err)
	}
	check("made", true, rollout.SealedBy{Model: "big", CompHash: "h-big", Provider: "azure"})
	turn(t, s, "二")
	turn(t, s, "三")
	if _, done := compactNow(t, s, "端口号"); done.Err != nil { // the model writes that one
		t.Fatal(done.Err)
	}
	check("a summary has its place", false, rollout.SealedBy{Model: "big", CompHash: "h-big"})
}

// TestWhoMadeItInAReply: the server put it in the middle of a reply, unasked: it was made with
// the model that replied, and whoever answers after that has only read it.
func TestWhoMadeItInAReply(t *testing.T) {
	pl := town()
	s, path := at(t, pl, reads)
	turn(t, s, "一")
	switchTo(t, s, "huge")
	pl.reply = func(int, model.Prompt) modeltest.Reply {
		return modeltest.Items(codexapi.Item{Type: "compaction", ID: "cmp_1", EncryptedContent: "x"}, modeltest.Message("final_answer", "好。"))
	}
	turn(t, s, "二")
	want := rollout.SealedBy{Model: "huge", CompHash: "h-huge", Provider: "openai"}
	if s.madeBy() != want {
		t.Errorf("made by %+v", s.madeBy())
	}
	if r, _ := fromFile(t, path); r.sealedBy == nil || r.sealedBy.Model != want.Model || r.sealedBy.CompHash != want.CompHash {
		t.Errorf("by the file, by %+v", r.sealedBy)
	}
}

// TestWhoMadeItOfOld: a file from before Lesson 103 does not say at whose server it was made:
// it was that of the provider the session started with. And one of Codex's says nothing.
func TestWhoMadeItOfOld(t *testing.T) {
	made := modeltest.Sealed("gpt-6-luna", 100)
	saved := func(line rollout.Item) *rollout.Saved {
		return &rollout.Saved{Meta: rollout.SessionMeta{ID: "x", ModelProvider: "corp"}, Lines: []rollout.Line{fileLineOf(t, line)}}
	}
	r := Restore(saved(rollout.ReplacedBySealed(rollout.SealedBy{Model: "gpt-6-luna", CompHash: "3000"}, []codexapi.Item{codexapi.UserMessage("一"), made}, 1, 0)))
	if want := (rollout.SealedBy{Model: "gpt-6-luna", CompHash: "3000", Provider: "corp"}); r.sealedBy == nil || *r.sealedBy != want {
		t.Errorf("made by %+v, want %+v", r.sealedBy, want)
	}
	if r := Restore(saved(rollout.Replaced("", []codexapi.Item{codexapi.UserMessage("一"), made}, 1, 0))); r.sealedBy != nil || !sealedIn(r.items) {
		t.Errorf("made by %+v, and nobody said so", r.sealedBy)
	}
}
