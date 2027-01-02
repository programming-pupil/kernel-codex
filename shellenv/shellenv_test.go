package shellenv

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// made is the program's environment in these tests, all made up: no test
// here reads the real one.
var made = []string{
	"PATH=/usr/bin:/bin",
	"HOME=/home/demo",
	"LANG=en_US.UTF-8",
	"PYTHONPATH=/home/demo/lib",
	"DEMO_API_KEY=made-up-1",
	"demo_secret=made-up-2",
	"DEMO_TOKEN=made-up-3",
	"DATABASE_URL=postgres://app:made-up-4@db/app",
	"TOKENIZERS_PARALLELISM=false",
	"KCODEX_THREAD_ID=outer",
	"KCODEX_TOOL_CALL_ID=outer-call",
}

// names are the names env sets, sorted.
func names(env []string) string {
	var out []string
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		out = append(out, name)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// value is what env sets name to; "-" if it does not.
func value(env []string, name string) string {
	for _, kv := range env {
		if n, v, _ := strings.Cut(kv, "="); n == name {
			return v
		}
	}
	return "-"
}

func TestBuild(t *testing.T) {
	for _, tt := range []struct {
		name string
		p    Policy
		want string // the names left, sorted
	}{
		{"the zero policy hides nothing", Policy{},
			"DATABASE_URL DEMO_API_KEY DEMO_TOKEN HOME LANG PATH PYTHONPATH TOKENIZERS_PARALLELISM demo_secret"},
		{"all is the default", Policy{Inherit: All},
			"DATABASE_URL DEMO_API_KEY DEMO_TOKEN HOME LANG PATH PYTHONPATH TOKENIZERS_PARALLELISM demo_secret"},
		{"core", Policy{Inherit: Core}, "HOME LANG PATH"},
		{"none", Policy{Inherit: None}, ""},
		{"the default excludes go by the name: they miss one and hit one too many", Policy{DefaultExcludes: true},
			"DATABASE_URL HOME LANG PATH PYTHONPATH"},
		{"exclude", Policy{Exclude: []string{"demo_*", "?ATABASE_URL"}},
			"HOME LANG PATH PYTHONPATH TOKENIZERS_PARALLELISM"},
		{"include only", Policy{IncludeOnly: []string{"PATH", "HOME"}}, "HOME PATH"},
		{"an include brings back nothing an exclude dropped",
			Policy{DefaultExcludes: true, IncludeOnly: []string{"PATH", "DEMO_*"}}, "PATH"},
		{"set comes after the excludes",
			Policy{Inherit: Core, Exclude: []string{"DEMO_*"}, Set: map[string]string{"DEMO_MODE": "1"}},
			"DEMO_MODE HOME LANG PATH"},
		{"and before the includes",
			Policy{Set: map[string]string{"DEMO_MODE": "1"}, IncludeOnly: []string{"PATH"}}, "PATH"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := names(tt.p.Build(made, Command{})); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// Set replaces what is inherited, once: a name twice in an environment
// means one thing to one program, and another to the next.
func TestSetReplaces(t *testing.T) {
	env := Policy{Set: map[string]string{"LANG": "C", "NEW": "a=b"}}.Build(made, Command{})
	if value(env, "LANG") != "C" || value(env, "NEW") != "a=b" || strings.Count(names(env), "LANG") != 1 {
		t.Errorf("got %q", env)
	}
}

// The core list is matched upper or lower case alike, as the patterns are,
// and a name keeps its case.
func TestCoreAnyCase(t *testing.T) {
	env := Policy{Inherit: Core}.Build([]string{"path=/bin", "TmpDir=/tmp/x", "paths=no"}, Command{})
	if want := []string{"path=/bin", "TmpDir=/tmp/x"}; !slices.Equal(env, want) {
		t.Errorf("got %q, want %q", env, want)
	}
}

// What kcodex sets for its own ends gives way to the user's Set, and to
// nothing else: not to what is inherited, nor to the includes.
func TestDefaults(t *testing.T) {
	c := Command{Defaults: [][2]string{{"LANG", "C.UTF-8"}, {"PAGER", "cat"}}}
	for _, tt := range []struct {
		name        string
		p           Policy
		lang, pager string
	}{
		{"over what is inherited", Policy{}, "C.UTF-8", "cat"},
		{"whatever the includes say", Policy{IncludeOnly: []string{"PATH"}}, "C.UTF-8", "cat"},
		{"not over set", Policy{Set: map[string]string{"LANG": "fr_FR.UTF-8"}}, "fr_FR.UTF-8", "cat"},
		{"a set the includes dropped says nothing", Policy{Set: map[string]string{"LANG": "fr_FR.UTF-8"},
			IncludeOnly: []string{"PATH"}}, "C.UTF-8", "cat"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := tt.p.Build(made, c)
			if l, p := value(env, "LANG"), value(env, "PAGER"); l != tt.lang || p != tt.pager {
				t.Errorf("LANG %q, PAGER %q, want %q, %q", l, p, tt.lang, tt.pager)
			}
		})
	}
}

// The labels are this command's: over what the policy sets, and never the
// ones of a kcodex further out.
func TestLabels(t *testing.T) {
	p := Policy{Set: map[string]string{ThreadID: "forged", ToolCallID: "forged"}, IncludeOnly: []string{"PATH"}}
	env := p.Build(made, Command{ThreadID: "t-1", ToolCallID: "call-1"})
	if value(env, ThreadID) != "t-1" || value(env, ToolCallID) != "call-1" {
		t.Errorf("got %q", env)
	}
	env = Policy{}.Build(made, Command{ThreadID: "t-1"}) // one the user typed: no call
	if value(env, ThreadID) != "t-1" || value(env, ToolCallID) != "-" {
		t.Errorf("without a call: %q, %q", value(env, ThreadID), value(env, ToolCallID))
	}

	// Lesson 120: what runs in a sandbox hears so, whatever the policy sets; and one that has none of its own, in a
	// kcodex that runs in one, is in that.
	p = Policy{Set: map[string]string{Sandbox: "forged", NoNetwork: "0"}}
	env = p.Build(made, Command{Sandbox: "seatbelt", NoNetwork: true})
	if value(env, Sandbox) != "seatbelt" || value(env, NoNetwork) != "1" {
		t.Errorf("in a sandbox: %q, %q", value(env, Sandbox), value(env, NoNetwork))
	}
	if env = (Policy{}).Build(made, Command{Sandbox: "seatbelt"}); value(env, NoNetwork) != "-" {
		t.Errorf("in one with a network: %q", value(env, NoNetwork))
	}
	if env = (Policy{}).Build(append([]string{Sandbox + "=seatbelt", NoNetwork + "=1"}, made...), Command{}); value(env, Sandbox) != "seatbelt" || value(env, NoNetwork) != "1" {
		t.Errorf("in the sandbox of a kcodex further out: %q", env)
	}
}

// Some names no policy brings back, however they are written.
func TestNever(t *testing.T) {
	base := append([]string{"openai_identity_token_file=/run/made-up"}, made...)
	p := Policy{Set: map[string]string{"OPENAI_IDENTITY_TOKEN_FILE": "/run/made-up", "OPENAI_SPIFFE_ID": "x"},
		IncludeOnly: []string{"OPENAI_*", "openai_*"}}
	if env := p.Build(base, Command{}); len(env) != 0 {
		t.Errorf("got %q", env)
	}
}

// To exec.Cmd a nil Env is the program's own environment: a policy that
// lets nothing through must not end up letting everything through.
func TestBuildIsNeverNil(t *testing.T) {
	env := Policy{Inherit: None}.Build(made, Command{})
	if env == nil {
		t.Fatal("an environment with nothing in it is nil")
	}
	cmd := exec.Command("/usr/bin/env")
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(out), "\n"); n != 0 { // how many, not which: they would be real
		t.Errorf("the command sees %d variables, want none", n)
	}
}

func TestExplain(t *testing.T) {
	p := Policy{DefaultExcludes: true, Exclude: []string{"DATA*"}, Set: map[string]string{"demo_secret": "again"}}
	got := map[string]Var{}
	for _, v := range p.Explain(made, Command{ThreadID: "t-1", Defaults: [][2]string{{"PAGER", "cat"}}}) {
		if _, twice := got[v.Name]; twice {
			t.Errorf("%s comes twice", v.Name)
		}
		got[v.Name] = v
	}
	for _, want := range []Var{
		{"PATH", "/usr/bin:/bin", Inherited, ""},
		{"DEMO_API_KEY", "made-up-1", Inherited, "default excludes: *KEY*"},
		{"TOKENIZERS_PARALLELISM", "false", Inherited, "default excludes: *TOKEN*"},
		{"DATABASE_URL", "postgres://app:made-up-4@db/app", Inherited, "exclude: DATA*"},
		{"demo_secret", "again", FromSet, ""},
		{"PAGER", "cat", Default, ""},
		{ThreadID, "t-1", Label, ""},
		{ToolCallID, "outer-call", Inherited, "not this command's"},
	} {
		if got[want.Name] != want {
			t.Errorf("got  %+v\nwant %+v", got[want.Name], want)
		}
	}
}

func TestMatch(t *testing.T) {
	for _, tt := range []struct {
		pattern, name string
		want          bool
	}{
		{"PATH", "PATH", true},
		{"PATH", "Path", true},
		{"PATH", "PYTHONPATH", false}, // the whole name
		{"*PATH", "PYTHONPATH", true},
		{"*KEY*", "KEY", true},
		{"*KEY*", "MONKEY_HOME", true},
		{"AWS_*", "AWS_", true},
		{"AWS_*", "AWS", false},
		{"A?S", "AWS", true},
		{"A?S", "AS", false},
		{"*_KEY", "A_KEY_B_KEY", true}, // the first _KEY is not the last
		{"*_KEY", "A_KEY_B", false},
		{"A*B*C", "AxBxBxC", true},
		{"A*B*C", "AxCxB", false},
		{"^AWS_.*$", "AWS_REGION", false}, // no regular expression
		{"AWS_.*", "AWS_REGION", false},
		{"*", "", true},
		{"", "", true},
		{"", "X", false},
		{"СЕКРЕТ_*", "секрет_1", true},
	} {
		if got := Match(tt.pattern, tt.name); got != tt.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tt.pattern, tt.name, got, tt.want)
		}
	}
}

func TestCheck(t *testing.T) {
	for _, i := range []Inherit{"", All, Core, None} {
		if err := (Policy{Inherit: i}).Check(); err != nil {
			t.Errorf("%q: %v", i, err)
		}
	}
	if err := (Policy{Inherit: "some"}).Check(); err == nil || !strings.Contains(err.Error(), `"some"`) {
		t.Errorf("got %v", err)
	}
}
