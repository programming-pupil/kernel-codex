package tools_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// TestOfferListed: the model reads which lines run at once, and nothing of it where none
// does.
func TestOfferListed(t *testing.T) {
	sh := usershell.Commands{User: usershell.Shell{Kind: usershell.Zsh, Path: "/bin/zsh"}}
	spec := tools.ExecCommand().Spec()
	with := func(list *readonly.List, asked bool) codexapi.Tool {
		return tools.OfferListed(spec, false, sh, list, asked)
	}
	asked, nobody := with(readonly.Known, true), with(readonly.Known, false)
	for _, s := range []string{"cat, head, tail, ", "sed -n, ", "rg", "git (status, diff, log, ", "make it two calls"} {
		if !strings.Contains(asked.Description, s) {
			t.Errorf("no %q in %s", s, asked.Description)
		}
	}
	if strings.Contains(asked.Description, "git status too") || strings.Contains(nobody.Description, "git status too") {
		t.Errorf("git is on the list, and not to be kept apart: %s", asked.Description)
	}
	if !strings.Contains(nobody.Description, "Nobody is here to agree") || strings.Contains(nobody.Description, "the user is asked") || strings.Contains(string(nobody.Parameters), "justification") {
		t.Errorf("%s\n%s", nobody.Description, nobody.Parameters)
	}
	if p := string(asked.Parameters); !json.Valid(asked.Parameters) || !strings.Contains(p, `"required":["cmd","justification"]`) || !strings.Contains(p, "If the user is asked about the line") || strings.Contains(p, "The user is asked before a command runs") {
		t.Error(p)
	}
	if got, want := with(&readonly.List{}, true), tools.OfferAsked(spec, false, sh); got.Description != want.Description || string(got.Parameters) != string(want.Parameters) {
		t.Errorf("no command on the list: %s", got.Description)
	}
	own, err := readonly.Parse("git | | text…\nshopctl | | text…")
	if err != nil {
		t.Fatal(err)
	}
	if d := with(own, true).Description; !strings.Contains(d, "only git, shopctl, with") || strings.Contains(d, "git status") {
		t.Error(d)
	}
	old, err := readonly.Parse("cat | | file…")
	if err != nil {
		t.Fatal(err)
	}
	if d := with(old, true).Description; !strings.Contains(d, "do not put git (git status too), a glob") {
		t.Error(d)
	}
	if other := (codexapi.Tool{Type: "function", Name: "deploy"}); tools.OfferListed(other, false, sh, readonly.Known, true).Description != "" {
		t.Error("another tool has it too")
	}
}
