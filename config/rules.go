package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/remember"
)

// Lesson 115: the rules for commands come from up to four places, and each keeps them next
// to its config.toml:
//
//	/etc/kcodex/rules/*.rules         the machine's, for everybody
//	$KCODEX_HOME/rules/*.rules        the user's; what they said yes to from now on, as they
//	                                  were asked, is in the folder saved there (Lesson 116)
//	.kcodex/rules/*.rules             a project's, from its root down to the working directory,
//	                                  if the user trusts it; if not, they are not read at all
//	requirements.toml, [rules]        the admin's, and these can only forbid, or have asked
//
// They are put together, and nothing in one replaces anything in another: of all that is said
// of a command the strictest counts. So a project can forbid what the user allows, and the
// user what a project allows; and a project that is trusted can allow, as it can set
// everything else: the user said so as they trusted it.
//
// If one cannot be read, or has a mistake in it, kcodex does not start, as with a config.toml.
// To go on without it would be to run what it forbids.
//
// They are read once, as kcodex starts.

// RulesDir is the folder with the rules, and RulesSuffix what the names of their files end with.
const (
	RulesDir    = "rules"
	RulesSuffix = ".rules"
)

// CommandRules are the rules in force, and where they are from.
type CommandRules struct {
	Policy *execpolicy.Policy
	From   []RulesFile
	// Saved is where kcodex keeps what the user says yes to from now on in this project, and
	// has what they did so far, which is not in Policy: it counts for less (Lesson 116). nil:
	// it is no project, or one the user does not trust. Whatever runs there, they look at.
	Saved *remember.File
}

// RulesFile is one file with rules in it.
type RulesFile struct {
	Kind  Kind
	Path  string
	Rules int // how many there are
	// Disabled, if not "", says why it was not read: the user does not trust the project.
	Disabled string
	// Saved: it is CommandRules.Saved.
	Saved bool
}

// CommandRules reads them.
func (s *Stack) CommandRules() (CommandRules, error) {
	c := CommandRules{Policy: &execpolicy.Policy{}}
	for _, l := range s.Layers {
		dir := l.Path
		switch l.Kind {
		case System, User:
			dir = filepath.Dir(dir)
		case Project:
		default:
			continue
		}
		files, err := rulesIn(filepath.Join(dir, RulesDir))
		if err != nil && l.Disabled == "" {
			return CommandRules{}, err
		}
		for _, path := range files {
			f := RulesFile{Kind: l.Kind, Path: path, Disabled: l.Disabled}
			if f.Disabled == "" {
				p, err := readRules(path)
				if err != nil {
					return CommandRules{}, err
				}
				f.Rules = len(p.Rules)
				c.Policy.Add(p)
			}
			c.From = append(c.From, f)
		}
		if l.Kind == User {
			if err := c.open(filepath.Join(dir, RulesDir), s.Project); err != nil {
				return CommandRules{}, err
			}
		}
	}
	for _, l := range s.Requirements.Layers { // each adds to the others: no layer takes a rule back
		p, err := requiredRules(l)
		if err != nil {
			return CommandRules{}, fmt.Errorf("requirements: %w", err)
		}
		if len(p.Rules) > 0 {
			c.Policy.Add(p)
			c.From = append(c.From, RulesFile{Kind: l.Kind, Path: cmp.Or(l.Path, l.Name()), Rules: len(p.Rules)})
		}
	}
	return c, nil
}

// open reads what the user said yes to from now on in the project p, if it is there. dir is the
// folder with the rules they wrote.
func (c *CommandRules) open(dir string, p ProjectInfo) (err error) {
	if p.Root == "" || p.Trust.Level == "untrusted" {
		return nil
	}
	root, err := realPath(p.Root) // by another way in it is the same project
	if err != nil {
		return err
	}
	path := remember.Path(dir, root)
	if c.Saved, err = remember.Open(path, root); err != nil {
		return err
	}
	if n := len(c.Saved.Rules().Rules); n > 0 {
		c.From = append(c.From, RulesFile{Kind: User, Path: path, Rules: n, Saved: true})
	}
	return nil
}

// rulesIn are the files with rules in dir, by name. A link to one is one: many keep their
// settings elsewhere, and link to them.
func rulesIn(dir string) (files []string, err error) {
	all, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range all {
		if strings.HasSuffix(e.Name(), RulesSuffix) && !strings.HasPrefix(e.Name(), ".") {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	return files, nil // ReadDir sorts them
}

func readRules(path string) (*execpolicy.Policy, error) {
	fi, err := os.Stat(path)
	if err != nil { // a link that leads nowhere too: there may have been a rule that forbids
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is no file", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return execpolicy.Read(path, string(b))
}

// RequiredRules are an admin's, in requirements.toml. TOML has no list of texts and lists, so
// each word is a table, as in Codex's (config/src/requirements_exec_policy.rs):
//
//	[rules]
//	prefix_rules = [
//	    { pattern = [{ token = "git" }, { any_of = ["push", "send-email"] }], decision = "forbidden", justification = "…" },
//	]
type RequiredRules struct {
	PrefixRules []RequiredRule `toml:"prefix_rules"`
}

// RequiredRule is one of them.
type RequiredRule struct {
	Pattern           []RequiredWord `toml:"pattern"`
	Decision          string         `toml:"decision"`
	Justification     *string        `toml:"justification"`
	CanonicalMatching bool           `toml:"canonical_matching"`
}

// RequiredWord is one word, or some of which any may stand there.
type RequiredWord struct {
	Token string   `toml:"token"`
	AnyOf []string `toml:"any_of"`
}

// requiredRules are those of the requirements layer l.
func requiredRules(l Layer) (*execpolicy.Policy, error) {
	p := &execpolicy.Policy{}
	v, ok := l.Values["rules"]
	if !ok {
		return p, nil
	}
	b, err := toml.Marshal(map[string]any{"rules": v})
	if err != nil {
		return nil, fmt.Errorf("rules (%s): %w", l.Name(), err)
	}
	var in struct {
		Rules RequiredRules `toml:"rules"`
	}
	// A word that is misspelt here would be a rule that is not there.
	if err := toml.NewDecoder(bytes.NewReader(b)).DisallowUnknownFields().Decode(&in); err != nil {
		if missing := (&toml.StrictMissingError{}); errors.As(err, &missing) && len(missing.Errors) > 0 {
			err = fmt.Errorf("there is no key %s", strings.Join(missing.Errors[0].Key(), "."))
		}
		return nil, fmt.Errorf("rules (%s): %w", l.Name(), err)
	}
	if len(in.Rules.PrefixRules) == 0 {
		return nil, fmt.Errorf("rules.prefix_rules (%s) has no rule in it", l.Name())
	}
	for i, r := range in.Rules.PrefixRules {
		rule, err := r.rule()
		if err != nil {
			return nil, fmt.Errorf("rules.prefix_rules, no. %d (%s): %w", i+1, l.Name(), err)
		}
		rule.File = fmt.Sprintf("%s, [rules] no. %d", cmp.Or(l.Path, l.Name()), i+1)
		p.Rules = append(p.Rules, rule)
	}
	return p, nil
}

func (r RequiredRule) rule() (*execpolicy.Rule, error) {
	rule := &execpolicy.Rule{AnyCase: r.CanonicalMatching}
	switch rule.Decision = execpolicy.Decision(r.Decision); r.Decision {
	case string(execpolicy.Prompt), string(execpolicy.Forbidden):
	case "prompt-user":
		rule.Decision = execpolicy.Prompt
	case string(execpolicy.Allow):
		return nil, errors.New("decision = \"allow\": an admin can only forbid, or have asked: a user's own rule may say the same, and then the stricter counts")
	case "":
		return nil, errors.New("it has no decision")
	default:
		return nil, fmt.Errorf("there is no decision %q", r.Decision)
	}
	if r.Justification != nil {
		if rule.Why = *r.Justification; strings.TrimSpace(rule.Why) == "" {
			return nil, errors.New("the justification is empty")
		}
	}
	for _, w := range r.Pattern {
		words := w.AnyOf
		if (w.Token == "") == (len(words) == 0) {
			return nil, errors.New("each word of a pattern has a token, or any_of, and not both")
		}
		if w.Token != "" {
			words = []string{w.Token}
		}
		if slices.ContainsFunc(words, func(s string) bool { return strings.TrimSpace(s) == "" }) {
			return nil, errors.New("there is an empty word in the pattern")
		}
		rule.Pattern = append(rule.Pattern, words)
	}
	if len(rule.Pattern) == 0 {
		return nil, errors.New("it has no pattern")
	}
	return rule, nil
}
