package config

// Lesson 20: what an admin enforces. The config layers are defaults: a
// higher layer changes them, and the user owns the higher ones, the
// command line last. What the user must not change goes in another file,
// requirements.toml, which is not a layer: the layers merge first, then
// the requirements say what of the result stands. A key they do not name
// is free.
//
// They hold a value three ways:
//
//   - a list of the values allowed: allowed_models, allowed_approval_policies.
//     One that is not in it falls back to the first;
//   - one value: openai_base_url, model_provider, allow_login_shell. It
//     replaces the one set;
//   - a definition: [model_providers.<id>] (Lesson 26). It replaces the
//     user's provider of that id, whole;
//   - a pin: [features], each feature named on or off;
//   - a rule more: [rules] (Lesson 115). Those of the user's stay, and the stricter counts;
//   - a profile of permissions: which may be had, and what nobody may read in any (Lesson 119).
//
// One is held in no way, and is a word to the model:
// additional_developer_instructions (Lesson 82).
//
// Each value they replace gets a warning that says what the user set,
// where, and which requirement, from where, won. Codex's requirements are
// the same file (ConfigRequirementsToml, config/src/config_requirements.rs),
// with many more keys: each part of kcodex adds its own as it comes.

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/provider"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// RequirementsName is the name of the requirements file, next to the
// system's config.toml: /etc/kcodex/requirements.toml. Codex's is
// /etc/codex/requirements.toml.
const RequirementsName = "requirements.toml"

// ManagedName is the name of the admin's managed config file, next to the
// system's config.toml: the highest layer (Managed).
const ManagedName = "managed_config.toml"

// Requirements are the admin's constraints, in layers, lowest precedence
// first: the system's requirements.toml, then what a config server sends
// (Lesson 20, cloud.go). They merge as config layers do: a higher layer
// replaces a value, an array whole, and tables merge key by key. A higher
// layer may so loosen a lower one's list: the lists are not intersected.
type Requirements struct {
	Layers []Layer
}

// Rules are the requirements in force.
type Rules struct {
	// AllowedModels are the models that may be asked for. A model set
	// that is not one of them falls back to the first. nil: any model.
	AllowedModels []string `toml:"allowed_models"`
	// OpenAIBaseURL, if not "", is where requests go, whatever the
	// layers, the flags or $OPENAI_BASE_URL say.
	OpenAIBaseURL string `toml:"openai_base_url"`
	// ModelProvider, if not "", is the provider requests go to, whatever
	// the layers or the flags say. Lesson 26.
	ModelProvider string `toml:"model_provider"`
	// ModelProviders are providers the admin defines: each replaces the
	// user's of the same id, whole. Codex's requirements do the same
	// (config/src/model_provider_requirements.rs). Lesson 26.
	ModelProviders map[string]provider.Info `toml:"model_providers"`
	// Features pin features on or off, by key.
	Features map[string]bool `toml:"features" keys:"features"`
	// AllowLoginShell, if set, says whether the model's commands may run
	// in login shells, whatever the layers say. Lesson 54.
	AllowLoginShell *bool `toml:"allow_login_shell"`
	// AllowedApprovalPolicies, if not nil, are the values approval_policy may
	// have. A list, whatever is in it, rules out -yolo, with which no policy
	// holds: an admin who writes one down means it. In Codex -yolo is the policy
	// never and no sandbox, and falls to a list without never. Lesson 110.
	AllowedApprovalPolicies []string `toml:"allowed_approval_policies"`
	// AllowedWebSearchModes, if not nil, are the values web_search may
	// have; "disabled" may always be had, so an empty list allows nothing
	// else. Lesson 63.
	AllowedWebSearchModes []websearch.Mode `toml:"allowed_web_search_modes"`
	// AdditionalDeveloperInstructions, if not "", are told to the model in
	// each session, whatever the user, or a project, tells it. They are here
	// and not in a layer, which the user could override; "" in a higher layer
	// takes back what a lower one says. Too long, and kcodex does not start
	// (fragment.CheckManaged). Lesson 82.
	AdditionalDeveloperInstructions string `toml:"additional_developer_instructions"`
	// CommandRules forbid commands, or have the user asked about them. Those of a higher
	// layer are added to those of a lower one: see Stack.CommandRules. Lesson 115.
	CommandRules RequiredRules `toml:"rules"`
	// AllowedPermissionProfiles, if not nil, are the profiles that may hold, each true; one that is not in it may
	// not. DefaultPermissions is the one that holds in the place of one that may not; not set, :workspace, if that
	// and :read-only may. Lesson 119.
	AllowedPermissionProfiles map[string]bool `toml:"allowed_permission_profiles"`
	DefaultPermissions        string          `toml:"default_permissions"`
	// Permissions are profiles for users to have, and in filesystem.deny_read what none of theirs may let be read:
	// see requiredProfiles. Lesson 119.
	Permissions map[string]any `toml:"permissions"`
	// ConfigServer is where the rest of the admin's config comes from
	// (cloud.go).
	ConfigServer ConfigServer `toml:"config_server"`
}

// approvalPolicies are the values of approval_policy, and DefaultApprovalPolicy
// is the one in force if nobody sets it. Lesson 110.
var approvalPolicies = []string{"untrusted", DefaultApprovalPolicy, "never"}

const DefaultApprovalPolicy = "on-request"

// rulesType is the type that says which keys requirements have.
var rulesType = reflect.TypeFor[Rules]()

// stack is r's layers as a Stack, to merge them and to find which one set
// a key.
func (r *Requirements) stack() *Stack { return &Stack{Layers: r.Layers} }

// Rules reads the requirements in force. A value of the wrong type is an
// error that says which layer set it, and so is an empty allowed_models:
// it would allow nothing.
func (r *Requirements) Rules() (Rules, error) {
	var rules Rules
	s := r.stack()
	eff := s.Effective()
	b, err := toml.Marshal(eff)
	if err != nil {
		return rules, fmt.Errorf("requirements: %w", err)
	}
	if err := toml.Unmarshal(b, &rules); err != nil {
		return rules, fmt.Errorf("requirements: %w", unwrapConfig(s.blame(err)))
	}
	if v, ok := eff["allowed_models"]; ok && len(rules.AllowedModels) == 0 {
		return rules, fmt.Errorf("requirements: allowed_models = %s%s: it must name a model at least", Format(v), s.from("allowed_models"))
	}
	if v, ok := eff["allowed_approval_policies"]; ok { // Lesson 110
		at := fmt.Sprintf("requirements: allowed_approval_policies = %s%s", Format(v), s.from("allowed_approval_policies"))
		if len(rules.AllowedApprovalPolicies) == 0 {
			return rules, fmt.Errorf("%s: it must name a policy at least", at)
		}
		for _, p := range rules.AllowedApprovalPolicies {
			if !slices.Contains(approvalPolicies, p) {
				return rules, fmt.Errorf("%s: there is no policy %q", at, p)
			}
		}
	}
	for _, m := range rules.AllowedWebSearchModes {
		if !slices.Contains(websearch.Modes, m) {
			return rules, fmt.Errorf("requirements: allowed_web_search_modes = %s%s: there is no mode %q",
				Format(eff["allowed_web_search_modes"]), s.from("allowed_web_search_modes"), m)
		}
	}
	if err := fragment.CheckManaged(rules.AdditionalDeveloperInstructions); err != nil { // Lesson 82
		const key = "additional_developer_instructions"
		return rules, fmt.Errorf("requirements: %s%s %w", key, s.from(key), err)
	}
	// An admin's auth command runs from the requirements' folder (Lesson 27).
	return rules, s.resolveAuthDirs(rules.ModelProviders)
}

// unwrapConfig drops the "config: " blame puts first.
func unwrapConfig(err error) error {
	return errors.New(strings.TrimPrefix(err.Error(), "config: "))
}

// Source says which requirements layer set key: its name, "" if none did.
func (r *Requirements) Source(key string) string {
	if l := r.stack().Origins()[key]; l != nil {
		return l.Name()
	}
	return ""
}

// Unknown lists the keys of the requirements that are not ones kcodex
// has, each with every layer that sets it. Codex warns of them too
// (ignored_config_warning): one is a typo, or a key of another version.
func (r *Requirements) Unknown() []Unknown {
	return r.stack().unknownOf(rulesType)
}

// Effective is the requirements in force, merged, as a table.
func (r *Requirements) Effective() map[string]any { return r.stack().Effective() }

// Origins says, for each requirement in force, which layer set it.
func (r *Requirements) Origins() map[string]*Layer { return r.stack().Origins() }

// Enforce is the values in force: those the layers of s set, as Values
// reads them, with the requirements applied. It says, in warnings, each
// value of the user's a requirement replaced. A default kcodex has built
// in is replaced without a word: the user did not ask for it.
func (s *Stack) Enforce() (Values, []string, error) {
	v, warnings, _, err := s.enforce()
	return v, warnings, err
}

// Replaced says, by key, each value the requirements put in force in place
// of what the layers say, a default's too, or of nothing: debug config
// shows these, not the layers', as the values in force.
func (s *Stack) Replaced() (map[string]any, error) {
	_, _, replaced, err := s.enforce()
	return replaced, err
}

// enforce is Enforce, and Replaced.
func (s *Stack) enforce() (Values, []string, map[string]any, error) {
	v, err := s.Values()
	if err != nil {
		return v, nil, nil, err
	}
	rules, err := s.Requirements.Rules()
	if err != nil {
		return v, nil, nil, err
	}
	var warnings []string
	replaced := map[string]any{}
	origins := s.Origins()
	// set says who set key, if the user did: "" for a default.
	set := func(key string) string {
		if l := origins[key]; l != nil && l.Kind != Defaults {
			return l.Name()
		}
		return ""
	}
	why := func(key string, value any) string {
		return fmt.Sprintf("%s = %s (requirements, %s)", key, Format(value), s.Requirements.Source(key))
	}

	if allowed := rules.AllowedModels; allowed != nil && !slices.Contains(allowed, v.Model) {
		if by := set("model"); by != "" {
			warnings = append(warnings, fmt.Sprintf("model = %s (%s) is not allowed by %s. Using %s.",
				Format(v.Model), by, why("allowed_models", toAny(allowed)), Format(allowed[0])))
		}
		v.Model = allowed[0]
		replaced["model"] = v.Model
	}
	if url := rules.OpenAIBaseURL; url != "" {
		if by := set("openai_base_url"); by != "" && v.OpenAIBaseURL != url {
			warnings = append(warnings, fmt.Sprintf("openai_base_url = %s (%s) is overridden by %s.",
				Format(v.OpenAIBaseURL), by, why("openai_base_url", url)))
		}
		if v.OpenAIBaseURL != url {
			replaced["openai_base_url"] = url
		}
		v.OpenAIBaseURL = url
	}
	if id := rules.ModelProvider; id != "" {
		if by := set("model_provider"); by != "" && v.ModelProvider != id {
			warnings = append(warnings, fmt.Sprintf("model_provider = %s (%s) is overridden by %s.",
				Format(v.ModelProvider), by, why("model_provider", id)))
		}
		if v.ModelProvider != id {
			replaced["model_provider"] = id
		}
		v.ModelProvider = id
	}
	if want := rules.AllowLoginShell; want != nil {
		const key = "allow_login_shell"
		if was := v.AllowLoginShell; was == nil || *was != *want {
			if by := set(key); by != "" {
				warnings = append(warnings, fmt.Sprintf("%s = %t (%s) is overridden by %s.", key, *was, by, why(key, *want)))
			}
			replaced[key] = *want
		}
		v.AllowLoginShell = want
	}
	if allowed := rules.AllowedApprovalPolicies; allowed != nil { // Lesson 110
		const key = "approval_policy"
		if was := cmp.Or(v.ApprovalPolicy, DefaultApprovalPolicy); !slices.Contains(allowed, was) {
			if by := set(key); by != "" {
				warnings = append(warnings, fmt.Sprintf("%s = %s (%s) is not allowed by %s. Using %s.", key, Format(was), by,
					why("allowed_approval_policies", toAny(allowed)), Format(allowed[0])))
			}
			v.ApprovalPolicy = allowed[0]
			replaced[key] = v.ApprovalPolicy
		}
	}
	profiles, err := s.Profiles() // Lesson 119
	if err != nil {
		return v, nil, nil, err
	}
	// Who asked for another hears so as it is picked (Profiles.Pick): a session may have asked too.
	if p := profiles; p.allowed != nil && !p.allowed[v.DefaultPermissions] {
		v.DefaultPermissions = p.instead
		replaced[defaultPermissionsKey] = p.instead
	}
	if modes := rules.AllowedWebSearchModes; modes != nil { // Lesson 63
		const key = "web_search"
		if was := websearch.Mode(v.WebSearch); was.Within(modes) != was {
			v.WebSearch = string(was.Within(modes))
			replaced[key] = v.WebSearch
			warnings = append(warnings, fmt.Sprintf("%s = %s (%s) is not allowed by %s. Using %s.", key, Format(string(was)), set(key),
				why("allowed_web_search_modes", s.Requirements.Effective()["allowed_web_search_modes"]), Format(v.WebSearch)))
		}
	}
	for _, id := range sortedKeys(rules.ModelProviders) {
		def := rules.ModelProviders[id]
		path := []string{"model_providers", id}
		had, ok := v.ModelProviders[id]
		if ok && !reflect.DeepEqual(had, def) {
			warnings = append(warnings, fmt.Sprintf("%s (%s) is replaced by the one in the requirements (%s).",
				KeyPath(path), setUnder(origins, path), setUnder(s.Requirements.Origins(), path)))
		}
		// debug config shows the requirement's values, and drops the
		// user's it did not keep.
		required := leaves(lookupTable(s.Requirements.Effective(), path), path)
		for k := range leaves(lookupTable(s.Effective(), path), path) {
			if _, ok := required[k]; !ok {
				replaced[k] = Dropped
			}
		}
		for k, val := range required {
			replaced[k] = val
		}
		if v.ModelProviders == nil {
			v.ModelProviders = map[string]provider.Info{}
		}
		v.ModelProviders[id] = def
	}
	for _, k := range sortedKeys(rules.Features) {
		on := rules.Features[k]
		key := KeyPath([]string{"features", k})
		was, ok := v.Features[k]
		if ok && was != on {
			warnings = append(warnings, fmt.Sprintf("%s = %t (%s) is overridden by %s.", key, was, set(key), why(key, on)))
		}
		if !ok || was != on {
			replaced[key] = on
		}
		if v.Features == nil {
			v.Features = map[string]bool{}
		}
		v.Features[k] = on
	}
	return v, warnings, replaced, nil
}

// Dropped stands, in what Replaced returns, for a value of the user's the
// requirements leave out: a key of a provider they define whole.
const Dropped = dropped("(dropped)")

type dropped string

// setUnder says which layer set a value below path, if one did that is
// not the defaults: the first such value's, by key.
func setUnder(origins map[string]*Layer, path []string) string {
	prefix := KeyPath(path) + "."
	for _, k := range sortedKeys(origins) {
		if l := origins[k]; strings.HasPrefix(k, prefix) && l.Kind != Defaults {
			return l.Name()
		}
	}
	return ""
}

// lookupTable is the table at path in t; nil if there is none.
func lookupTable(t map[string]any, path []string) map[string]any {
	v, _ := lookup(t, path)
	m, _ := v.(map[string]any)
	return m
}

// leaves is each value of t that is not a table, by its dotted key, path
// first.
func leaves(t map[string]any, path []string) map[string]any {
	out := map[string]any{}
	for k, v := range t {
		p := append(path[:len(path):len(path)], k)
		if sub, ok := v.(map[string]any); ok {
			maps.Copy(out, leaves(sub, p))
			continue
		}
		out[KeyPath(p)] = v
	}
	return out
}

// toAny is a []string as TOML reads an array: a []any, for Format.
func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}
