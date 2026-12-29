package worldstate_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

const (
	listOf = "developer <command_sessions>\nCurrent command sessions for this thread (supersedes earlier snapshots)." +
		" Exited sessions retain results for write_stdin.\n"
	endOf = "</command_sessions>"
)

func running(id int) worldstate.Command { return worldstate.Command{ID: id} }
func exited(id int) worldstate.Command  { return worldstate.Command{ID: id, Exited: true} }

// TestCommandsTold: the list is told as it changes, whole each time, and that
// there is none only to a model that knows of one.
func TestCommandsTold(t *testing.T) {
	type list = []worldstate.Command
	var items []codexapi.Item
	for i, tt := range []struct {
		now  worldstate.Commands
		want string
	}{
		{worldstate.Commands{}, ""},
		{worldstate.Commands{List: list{running(1000)}}, "1000: running\n"},
		{worldstate.Commands{List: list{running(1000)}}, ""},
		{worldstate.Commands{List: list{running(1000), running(1002)}}, "1000: running\n1002: running\n"},
		{worldstate.Commands{List: list{exited(1000), running(1002)}}, "1000: exited; poll to collect\n1002: running\n"},
		{worldstate.Commands{List: list{exited(1000), running(1002)}, NoPoll: true},
			"write_stdin is unavailable with the current tool set.\n1000: exited; poll to collect\n1002: running\n"},
		{worldstate.Commands{List: list{running(1002)}}, "1002: running\n"},
		{worldstate.Commands{Heard: true}, "None.\n"},
		{worldstate.Commands{Heard: true}, ""},
		{worldstate.Commands{}, ""},
		{worldstate.Commands{List: list{running(1000)}}, "1000: running\n"}, // another process, which counts from the start
	} {
		now := worldstate.Tell(items, tt.now)
		var want []string
		if tt.want != "" {
			want = []string{listOf + tt.want + endOf}
		}
		if got := texts(now); !slices.Equal(got, want) {
			t.Errorf("%d: told %q, want %q", i, got, want)
		}
		items = append(append(items, now...), codexapi.UserMessage("好"))
	}

	// The model was told of one by a tool's answer, and by nothing else.
	if got := texts(worldstate.Tell(nil, worldstate.Commands{Heard: true})); !slices.Equal(got, []string{listOf + "None.\n" + endOf}) {
		t.Errorf("heard of one, and there is none: told %q", got)
	}
}

// TestCommandsTooMany: the sixteen started last, and how many are not told.
func TestCommandsTooMany(t *testing.T) {
	var c worldstate.Commands
	for id := range worldstate.MaxCommands {
		c.List = append(c.List, running(1000+id))
	}
	if got := c.Say(nil); strings.Count(got, ": running\n") != 16 || strings.Contains(got, "omitted") {
		t.Errorf("sixteen: told %q", got)
	}
	c.List = append(c.List, running(1016), exited(1017))
	got := c.Say(nil)
	if strings.Count(got, "\n10") != 16 || strings.Contains(got, "1001:") || !strings.Contains(got, "1002: running\n") ||
		!strings.HasSuffix(got, "1017: exited; poll to collect\n2 additional sessions omitted; this snapshot is incomplete.\n") {
		t.Errorf("eighteen: told %q", got)
	}
}
