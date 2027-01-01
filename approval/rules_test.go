package approval

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/readonly"
)

// TestRefusalByRule: what is ruled out, by what rule, and why; not where the rule stands, for
// the model could go and change it.
func TestRefusalByRule(t *testing.T) {
	push := execpolicy.Hit{Text: "git push origin main", Rule: "git push", Decision: execpolicy.Forbidden, Why: "the user pushes", At: "/home/me/.kcodex/rules/default.rules:3"}
	sure := push
	push.Doubt = execpolicy.Gaps
	curl := execpolicy.Hit{Text: "curl a.test", Rule: "curl", Decision: execpolicy.Prompt, At: "/home/me/.kcodex/rules/default.rules:9"}
	line := Request{Kind: Command, Text: "make && git push origin main"}
	for _, c := range []struct {
		name  string
		a     Answer
		r     Request
		rules []execpolicy.Hit
		want  []string
		not   []string
	}{
		{"forbidden", Answer{Decision: Denied, By: ByRule}, line, []execpolicy.Hit{sure, curl},
			[]string{`A rule forbids "git push", whoever asks for it. This command did not run, nor any part of it. The rule's reason: the user pushes. If the reason names another way, that one is right: take it. If it names none, it is the outcome that is ruled out`, "The task still stands"}, []string{"go-ahead", "Nobody said no", "curl"}},
		{"forbidden, all of it", Answer{Decision: Denied, By: ByRule}, Request{Kind: Keys, Text: " git push origin main\n"}, []execpolicy.Hit{sure},
			[]string{"This input did not run. The rule's reason"}, []string{"nor any part"}},
		{"forbidden, for no reason given", Answer{Decision: Denied, By: ByRule}, line, []execpolicy.Hit{{Text: "git push origin main", Rule: "git push", Decision: execpolicy.Forbidden}},
			[]string{"nor any part of it. It is the outcome that is ruled out, not the wording"}, []string{"reason"}},
		{"may be forbidden, and nobody there", Answer{Decision: Denied, By: ByNobody}, line, []execpolicy.Hit{push},
			[]string{"needs a person's go-ahead, and nobody is here to give it, so it did not run. That is because \"git push origin main\" may be \"git push\", which a rule forbids (the user pushes): part of it is known only once it runs.", "write it so that this can be told"}, []string{"Nobody said no"}},
		{"to be asked about, and nobody asks", Answer{Decision: Denied, By: ByPolicy}, line, []execpolicy.Hit{curl},
			[]string{`It is needed for "curl a.test" (a rule has a person asked each time). Nobody said no: it may well be right.`}, []string{"forbid"}},
		{"not because of all of it", Answer{Decision: Denied, By: ByNobody}, Request{Kind: Command, Text: "make test && touch x", Ruled: true, Parts: []readonly.Part{{Text: "make test", Rule: "/home/me/.kcodex/rules/default.rules:1"}, {Text: "touch x", Why: "touch is not known to only look"}}}, nil,
			[]string{`It is needed for "touch x" (touch is not known to only look). "make test" needs none, in a line of its own: a rule allows it. Nobody said no: it may well be right. A line that only looks still runs, and so does one of commands that a rule allows. Anything else will need`}, nil},
		{"the user said no", Answer{Decision: Denied, By: ByUser}, line, []execpolicy.Hit{curl}, []string{"The user said no to this command."}, []string{"rule"}},
	} {
		c.r.Rules = c.rules
		said := c.a.Refusal(c.r)
		for _, w := range c.want {
			if !strings.Contains(said, w) {
				t.Errorf("%s: %q is not in %q", c.name, w, said)
			}
		}
		for _, w := range append(c.not, "default.rules") {
			if strings.Contains(said, w) {
				t.Errorf("%s: %q is in %q", c.name, w, said)
			}
		}
	}
}
