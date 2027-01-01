package kcodex_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/usershell/shelltest"
)

// Lesson 111: a program that embeds kcodex has the commands that only look run without
// being asked; it may add to the list, or have none.

// TestReadOnly, at each layer: who is asked, for which lists.
func TestReadOnly(t *testing.T) {
	more, err := readonly.Parse(readonly.Default + "\nshopctl orders | | text…")
	if err != nil {
		t.Fatal(err)
	}
	off := map[string]bool{"read_only_commands": false}
	for _, tt := range []struct {
		name string
		list *readonly.List
		on   map[string]bool
		asks bool
		want string // what was asked about, or what did not run
	}{
		{"the list that comes with it", nil, nil, true, "shopctl orders, shopctl refund 7"},
		{"the program's", more, nil, true, "shopctl refund 7"},
		{"none", &readonly.List{}, nil, true, "cat a.txt, shopctl orders, shopctl refund 7"},
		{"turned off", nil, off, true, "cat a.txt, shopctl orders, shopctl refund 7"},
		{"nobody to ask", nil, nil, false, "shopctl orders, shopctl refund 7"},
		{"nobody to ask, and off", nil, off, false, "cat a.txt, shopctl orders, shopctl refund 7"},
	} {
		for _, l := range kcodextest.Layers {
			t.Run(tt.name+"/"+l.String(), func(t *testing.T) {
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				cfg := kcodex.Config{Cwd: dir, Tools: []kcodex.Tool{kcodex.ExecCommand()}, ReadOnly: tt.list, Features: tt.on,
					Shell: shelltest.Need(t, usershell.Bash), NoLoginShell: true, CommandEnv: shellenv.Env{Base: shelltest.Env(t, shelltest.Home(t, nil))}}
				var asked []string
				if tt.asks {
					cfg.Approve = func(_ context.Context, r kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
						asked = append(asked, r.Text)
						return kcodex.ApprovalAnswer{Decision: kcodex.Denied}, nil
					}
				}
				call := func(id, cmd string) modeltest.Reply {
					return modeltest.Calls(modeltest.Call(id, "exec_command", `{"cmd":"`+cmd+`"}`))
				}
				h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: cfg}, call("c1", "cat a.txt"), call("c2", "shopctl orders"), call("c3", "shopctl refund 7"), modeltest.Answer("好了。"))
				var refused []string
				if _, err := h.Session.Run(t.Context(), "看看", func(ev kcodex.Event) {
					if r, ok := ev.(kcodex.ApprovalResolved); ok && !r.Decision.Allows() {
						refused = append(refused, r.Request.Text)
					}
				}); err != nil {
					t.Fatal(err)
				}
				if got := strings.Join(refused, ", "); got != tt.want || tt.asks && !slices.Equal(asked, refused) {
					t.Errorf("did not run: %s, asked %q; want %s", got, asked, tt.want)
				}
				if out := output(h, "c1"); strings.HasSuffix(out, "Output:\nhello\n") == strings.Contains(tt.want, "cat") {
					t.Errorf("the model reads %q", out)
				}
			})
		}
	}
}
