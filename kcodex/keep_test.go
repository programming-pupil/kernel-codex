package kcodex_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/usershell/shelltest"
)

// Lesson 116: a program that embeds kcodex keeps in a place of its own what its user says yes to
// from now on, and says for which of its commands they can.

// drawer is such a place.
type drawer struct {
	mu   sync.Mutex
	kept execpolicy.Policy
	from []remember.From
	full bool
}

func (d *drawer) Rules() *execpolicy.Policy {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.kept.Clone()
}

func (d *drawer) Keep(words [][]string, from remember.From) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.full {
		return "", errors.New("the drawer is full")
	}
	for _, w := range words {
		d.kept.Rules = append(d.kept.Rules, remember.Rule(w))
	}
	d.from = append(d.from, from)
	return "the drawer", nil
}

// TestRemember, at each layer.
func TestRemember(t *testing.T) {
	shop, err := remember.Parse(remember.Default + "\nshopctl orders | | --open | shopctl refund\n+ shopctl orders | --open --all")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name  string
		keep  *drawer
		table *remember.Table
		asked string // of these three, in this order, and the first again in another session
		warns string
	}{
		{"the program's own", &drawer{}, shop, "shopctl orders --all, shopctl refund 7", ""},
		{"full", &drawer{full: true}, shop, "shopctl orders --all, shopctl orders, shopctl refund 7, shopctl orders --all", "the drawer is full"},
		{"the list that comes with it", &drawer{}, nil, "shopctl orders --all, shopctl orders, shopctl refund 7, shopctl orders --all", "cannot be approved from now on"},
		{"no place", nil, shop, "shopctl orders --all, shopctl orders, shopctl refund 7, shopctl orders --all", "cannot be approved from now on"},
	} {
		for _, l := range kcodextest.Layers {
			t.Run(tt.name+"/"+l.String(), func(t *testing.T) {
				var asked []string
				var warned string
				cfg := kcodex.Config{Cwd: t.TempDir(), Tools: []kcodex.Tool{kcodex.ExecCommand()}, Rememberable: tt.table,
					Shell: shelltest.Need(t, usershell.Bash), NoLoginShell: true, CommandEnv: shellenv.Env{Base: shelltest.Env(t, shelltest.Home(t, nil))},
					Approve: func(_ context.Context, r kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
						asked = append(asked, r.Text)
						return kcodex.ApprovalAnswer{Decision: kcodex.ApprovedFromNowOn}, nil // whatever it is
					}}
				keep := &drawer{}
				if tt.keep != nil {
					keep.full = tt.keep.full
					cfg.Remember = keep
				}
				call := func(id, cmd string) modeltest.Reply {
					return modeltest.Calls(modeltest.Call(id, "exec_command", `{"cmd":"`+cmd+`"}`))
				}
				run := func(replies ...modeltest.Reply) (kept []string) {
					h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: cfg}, append(replies, modeltest.Answer("好了。"))...)
					if _, err := h.Session.Run(t.Context(), "看看", func(ev kcodex.Event) {
						switch ev := ev.(type) {
						case kcodex.ApprovalResolved:
							if ev.Kept != "" {
								kept = append(kept, ev.Kept)
							}
						case kcodex.Warning:
							warned += ev.Message + "\n"
						}
					}); err != nil {
						t.Fatal(err)
					}
					return kept
				}
				kept := run(call("c1", "shopctl orders --all"), call("c2", "shopctl orders"), call("c3", "shopctl refund 7"))
				run(call("c4", "shopctl orders --all"))
				if got := strings.Join(asked, ", "); got != tt.asked {
					t.Errorf("asked about %s; want %s", got, tt.asked)
				}
				if tt.name == "the program's own" {
					if !slices.Equal(kept, []string{"the drawer"}) || len(keep.from) != 1 || keep.from[0].Call != "c1" || keep.from[0].Session == "" || !strings.Contains(warned, "cannot be approved from now on, for good") {
						t.Errorf("kept in %q, from %+v, warned %q", kept, keep.from, warned)
					}
				} else if len(kept) > 0 || !strings.Contains(warned, tt.warns) {
					t.Errorf("kept in %q, warned %q", kept, warned)
				}
			})
		}
	}
}
