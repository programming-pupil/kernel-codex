package main

import (
	"cmp"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"sort"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/features"
	"github.com/programming-pupil/kernel-codex/httpclient"
	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/provider"
)

// Lesson 18: exec reads its settings from layers of config files (package
// config): the defaults built into kcodex, the system file, the user's file
// in the kcodex home ($KCODEX_HOME, else ~/.kcodex), the .kcodex/config.toml
// files of the project the working directory is in, if the user trusts it,
// and the command line, -c key=value. debug config shows the project, the
// layers, and which one each value in force comes from, as Codex's
// /debug-config does.
//
// Lesson 19: -p NAME picks a profile, NAME.config.toml in the kcodex home,
// a layer on top of the user's config.toml, as codex --profile does.
// -enable NAME and -disable NAME turn a feature on and off: they are
// -c features.NAME=true and =false, for a name kcodex knows only, as
// codex --enable and --disable. A key kcodex does not read gets a warning
// on stderr, which says which layer sets it; -strict-config makes it an
// error, which says where in which file.
//
// Lesson 20: the admin's requirements.toml, next to the system file, has
// the last word: the commands run with the values it lets through, and
// say on stderr each value of the user's it replaced. debug config shows
// the requirements, and where each comes from; features list, which
// features they pin.

// systemConfigFile is the system layer's file. The tests of this package
// point it elsewhere: what is on the machine that runs them must not
// change what they see.
var systemConfigFile = config.DefaultSystemFile

// configFlags are the flags of a command that reads the config.
type configFlags struct {
	// overrides are -c key=value, then the flags that stand for a key.
	overrides config.Overrides
	// profile is -p: the profile picked, "" for none.
	profile profileFlag
	// strict is -strict-config: a key kcodex does not read is an error.
	strict bool
}

// add sets fs to fill in c.
func (c *configFlags) add(fs *flag.FlagSet) {
	fs.Var(&c.overrides, "c", "set a config key: -c key=value")
	fs.Var(&c.profile, "p", "use the profile `NAME`: NAME.config.toml in the kcodex home, on top of config.toml")
	fs.Var(featureFlag{&c.overrides, true}, "enable", "turn the feature `NAME` on: -c features.NAME=true")
	fs.Var(featureFlag{&c.overrides, false}, "disable", "turn the feature `NAME` off: -c features.NAME=false")
	fs.Var(permissionsFlag{&c.overrides}, "permission-profile", "what the model may read and write is what the permission profile `NAME` says: -c default_permissions=NAME")
	fs.BoolVar(&c.strict, "strict-config", false, "a config key kcodex does not read is an error, not a warning")
}

// knownFeatures is table, the [features] of the config, without the keys
// that are no feature's. Such a key is a typo, or a feature of another
// version of kcodex: no reason to stop. The facade takes no such key: a
// program that sets one has a bug.
func knownFeatures(table map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k, on := range table {
		if _, ok := features.All.Lookup(k); ok {
			out[k] = on
		}
	}
	return out
}

// featureFlag is -enable NAME or -disable NAME: one more -c, among the
// others in the order given. A name that is not a feature's is a usage
// error, even where a key kcodex does not know is let through: one typed
// as a flag is meant as a feature.
type featureFlag struct {
	to *config.Overrides
	on bool
}

func (f featureFlag) String() string { return "" }

func (f featureFlag) Set(name string) error {
	if _, ok := features.All.Lookup(name); !ok {
		return fmt.Errorf("unknown feature flag: %s (kcodex features list shows them)", name)
	}
	*f.to = append(*f.to, config.Override{Path: []string{"features", name}, Value: f.on})
	return nil
}

// profileFlag is -p NAME. A name that cannot be a profile's is a usage
// error, found as the command line is read, as -c without = is.
type profileFlag string

func (p *profileFlag) String() string { return string(*p) }

func (p *profileFlag) Set(name string) error {
	if err := config.CheckProfile(name); err != nil {
		return err
	}
	*p = profileFlag(name)
	return nil
}

// loadConfig loads the layers for a command run in the working
// directory, the overrides on top, and applies the requirements. Keys
// kcodex does not read, in the config or the requirements, go to w, in one
// warning; so does each value of the user's a requirement replaced.
func loadConfig(c configFlags, w io.Writer) (*config.Stack, config.Values, error) {
	stack, err := loadStack(c)
	if err != nil {
		return nil, config.Values{}, err
	}
	if warning := config.UnknownWarning(append(stack.Unknown(), stack.Requirements.Unknown()...)); warning != "" {
		fmt.Fprintln(w, "kcodex: warning:", warning)
	}
	vals, warnings, err := stack.Enforce()
	for _, warning := range warnings {
		fmt.Fprintln(w, "kcodex: warning:", warning)
	}
	return stack, vals, err
}

// loadStack loads the layers for a command run in the working directory,
// the overrides on top.
func loadStack(c configFlags) (*config.Stack, error) {
	home, err := config.Home(os.Getenv("KCODEX_HOME"))
	if err != nil {
		return nil, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return config.Load(config.Options{
		Home:       home,
		SystemFile: systemConfigFile,
		Profile:    string(c.profile),
		Cwd:        cwd,
		Overrides:  c.overrides,
		Strict:     c.strict,
		Fetch:      fetchBundle, // Lesson 29
	})
}

// execConfig loads exec's config. With trust, the project is first
// recorded as trusted in the user's config.toml (recordTrust). What the
// user should know goes to w: keys a project may not set, and project
// config left out, with how to trust the project. Codex's exec says the
// same (exec/src/lib.rs). It returns the requirements in force too.
func execConfig(c configFlags, trust bool, w io.Writer) (*config.Stack, config.Values, config.Rules, error) {
	if trust {
		if err := recordTrust(c, w); err != nil {
			return nil, config.Values{}, config.Rules{}, err
		}
	}
	stack, vals, err := loadConfig(c, w)
	if err != nil {
		return stack, vals, config.Rules{}, err
	}
	rules, err := stack.Requirements.Rules()
	if err != nil {
		return stack, vals, rules, err
	}
	for _, warning := range stack.Warnings {
		fmt.Fprintln(w, "kcodex: warning:", warning)
	}
	for _, notice := range features.All.Notices(vals.Features, vals.SuppressUnstableFeaturesWarning) {
		fmt.Fprintln(w, "kcodex: warning:", notice)
	}
	for i := len(stack.Layers) - 1; i >= 0; i-- {
		if l := stack.Layers[i]; l.Kind == config.Project && l.Disabled != "" {
			hint := " Or run kcodex exec -trust, to trust it for this run and the next ones."
			if stack.Project.Trust.Level != "" { // -trust would change nothing
				hint = ""
			}
			fmt.Fprintf(w, "kcodex: warning: not using the config in %s. %s%s\n", l.Path, l.Disabled, hint)
			break // the nearest one says it for all
		}
	}
	return stack, vals, rules, nil
}

// recordTrust is -trust: it records in the user's config.toml that the
// user trusts the project, unless the files say so already, or say not
// to. What the files say is read without the -c that set projects: one
// that trusts the project for this run must not keep it from being
// recorded. codex exec --trust does the same.
//
// Lesson 21: with -p, in the profile's file, as codex exec --trust does
// (exec/src/lib.rs: the loader's user_config_path), and in place: what
// the file said of the project stays.
func recordTrust(c configFlags, w io.Writer) error {
	others := c
	others.overrides = nil
	for _, o := range c.overrides {
		if o.Path[0] != "projects" {
			others.overrides = append(others.overrides, o)
		}
	}
	stack, _, err := loadConfig(others, io.Discard) // the run's own load warns
	if err != nil {
		return err
	}
	switch t := stack.Project.Trust; t.Level {
	case "untrusted":
		if t.By != nil && t.By.Kind == config.Managed {
			return fmt.Errorf("%s is marked as untrusted by %s: only an admin can change that", t.Key, t.By.Name())
		}
		return fmt.Errorf("%s is marked as untrusted. Change its trust_level first", t.Key)
	case "":
		file := stack.UserLayer().Path
		if err := config.SaveTrust(file, t.Key); err != nil {
			return err
		}
		fmt.Fprintf(w, "kcodex: trusted %s, in %s\n", t.Key, file)
	}
	return nil
}

// flagOverrides turns the flags of fs that stand for a config key, and
// were given, into overrides: -m model, -e model_reasoning_effort. They go
// after the -c ones, so a dedicated flag wins over -c, as in Codex, where
// --model is applied on top of the merged layers (ConfigOverrides).
func flagOverrides(fs *flag.FlagSet, keys map[string]string) []config.Override {
	var out []config.Override
	fs.Visit(func(f *flag.Flag) {
		if key, ok := keys[f.Name]; ok {
			out = append(out, config.Override{Path: []string{key}, Value: f.Value.String()})
		}
	})
	return out
}

// dial makes the model exec talks to: p's server, streamed, with p's key
// read from env (Lesson 26), on a client from httpClients: the proxy and
// the certificates env says (Lesson 29); over Chat Completions if p
// speaks nothing else (Lesson 31); over a WebSocket if p has one, HTTP
// kept for when it fails (Lesson 32). exec runs one session: the
// WebSocket is its own. Tests swap it for a fake model, as they swap
// connect (useModel).
var dial = func(p provider.Info, env provider.LookupEnv) (model.Model, error) {
	c, err := p.Client(env)
	if err != nil {
		return nil, err
	}
	f, err := httpClients(env)
	if err != nil {
		return nil, err
	}
	// No timeout: a reply streams for minutes. The stream's idle timeout
	// (Lesson 15) is what gives up on one gone quiet.
	c.HTTP = f.Client(httpclient.Options{})
	c.RequestID = ids.NewV7 // a name for each request, to find it by (Lesson 30)
	if p.Chat() {
		// A server that speaks Chat Completions only: the same client,
		// another API (Lesson 31).
		return model.Chat{Client: c}, nil
	}
	if p.SupportsWebsockets {
		return &model.WebSocket{Client: c, HTTP: model.Streaming{Client: c}}, nil
	}
	return model.Streaming{Client: c}, nil
}

// installationID is the id of this installation of kcodex, in the kcodex
// home: made the first time, the same after. Codex does not start if it
// cannot read or write its own; nor does exec. Lesson 30.
func installationID() (string, error) {
	home, err := config.Home(os.Getenv("KCODEX_HOME"))
	if err != nil {
		return "", err
	}
	return config.InstallationID(home)
}

// selectProvider is the provider exec's requests go to, and its id:
// model_provider, among the built-in ones and those of model_providers;
// none is openai. openai's requests go to openai_base_url.
//
// $OPENAI_BASE_URL is not read, as Codex does not read it: where requests
// go, and the key with them, is the config's to say, where debug config
// shows it, not a variable left set in a shell. If it is set, and openai
// would have gone elsewhere, a warning to w says so; if the requirements
// fix openai_base_url (fixed), it says that, as before. Lesson 26.
func selectProvider(cfg config.Values, fixed bool, w io.Writer) (string, provider.Info, error) {
	all, err := provider.Merge(builtIn(cfg.OpenAIBaseURL), cfg.ModelProviders)
	if err != nil {
		return "", provider.Info{}, err
	}
	id := cmp.Or(cfg.ModelProvider, provider.OpenAI)
	p, err := provider.Select(id, all)
	if env := os.Getenv("OPENAI_BASE_URL"); err == nil && id == provider.OpenAI && env != "" && env != cfg.OpenAIBaseURL {
		if fixed {
			fmt.Fprintf(w, "kcodex: warning: OPENAI_BASE_URL = %s is ignored: the requirements set openai_base_url = %s.\n",
				config.Format(env), config.Format(cfg.OpenAIBaseURL))
		} else {
			fmt.Fprintf(w, "kcodex: warning: OPENAI_BASE_URL = %s is ignored: exec sends to openai_base_url (%s); set that in config.toml.\n",
				config.Format(env), p.URL())
		}
	}
	return id, p, err
}

const debugConfigUsage = `Usage: kcodex debug config [-p profile] [-c key=value]... [-strict-config]

Show the project the working directory is in and whether it is trusted,
the config layers, lowest precedence first, and each value in force with
the layer it comes from. If there are requirements, then the same for
them: their layers, and each requirement with the layer it comes from; a
value in force they replaced says so, and what the layer had set.
`

// runDebugConfig shows the config layers and where each value comes from.
func runDebugConfig(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug config", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugConfigUsage) }
	var c configFlags
	c.add(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		if err == nil {
			fs.Usage()
		}
		return 2
	}
	stack, _, err := loadConfig(c, stderr)
	if stack == nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	printConfig(stdout, stack)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	return 0
}

// printConfig writes the project, the layers and the values in force.
func printConfig(w io.Writer, s *config.Stack) {
	p := s.Project
	if p.Marker != "" {
		fmt.Fprintf(w, "project root: %s (has %s)\n", p.Root, p.Marker)
	} else {
		fmt.Fprintf(w, "project root: %s (no marker: the working directory)\n", p.Root)
	}
	key := config.KeyPath([]string{"projects", p.Trust.Key, "trust_level"})
	if p.Trust.Level != "" {
		by := ""
		if p.Trust.By != nil {
			by = " (" + p.Trust.By.Name() + ")"
		}
		fmt.Fprintf(w, "trust: %s, by %s%s\n", p.Trust.Level, key, by)
	} else {
		fmt.Fprintf(w, "trust: not said; to trust it, %s = \"trusted\"\n", key)
	}
	fmt.Fprintln(w, "layers, lowest precedence first:")
	num := map[*config.Layer]int{}
	for i := range s.Layers {
		l := &s.Layers[i]
		num[l] = i + 1
		where := l.Path
		switch {
		case l.Kind == config.Defaults:
			where = "(built in)"
		case l.Kind == config.Flags && len(l.Values) == 0:
			where = "(none)"
		case l.Missing:
			where += " (no file)"
		}
		if where == "" {
			fmt.Fprintf(w, "  %d. %s\n", i+1, l.Kind)
		} else {
			fmt.Fprintf(w, "  %d. %-8s %s\n", i+1, l.Kind, where)
		}
		if l.Kind == config.Flags {
			for _, kv := range flatten(l.Values) {
				fmt.Fprintf(w, "       %s = %s\n", kv.key, kv.value)
			}
		}
		if l.Disabled != "" {
			fmt.Fprintf(w, "     disabled: %s\n", l.Disabled)
		}
		if l.Permissions() { // Lesson 119
			fmt.Fprintln(w, "     it says what may be read and written here. That takes away from what you say, and gives nothing: kcodex debug access")
		}
	}
	fmt.Fprintln(w, "values in force:")
	origins := s.Origins()
	lines := redact(flatten(s.Effective()))
	for i, kv := range lines {
		l := origins[kv.key]
		lines[i].from = fmt.Sprintf("%d %s", num[l], l.Kind)
	}
	// A value the requirements replaced is not the layers': it says so,
	// and what it replaced. Their error, if any, loadConfig has told.
	if replaced, err := s.Replaced(); err == nil {
		for i, kv := range lines {
			if r, ok := replaced[kv.key]; ok {
				lines[i] = keyValue{kv.key, shown(kv.key, r), "requirements; " + kv.from + " set " + kv.value}
				delete(replaced, kv.key)
			}
		}
		for k, r := range replaced {
			lines = append(lines, keyValue{k, shown(k, r), "requirements"})
		}
		sort.Slice(lines, func(i, j int) bool { return lines[i].key < lines[j].key })
	}
	// The comments line up past the longest line, unless it is longer
	// than alignUpTo (a project's path, as a key): that one gets two spaces.
	width := 0
	for _, kv := range lines {
		if n := len(kv.key) + len(kv.value) + 3; n <= alignUpTo {
			width = max(width, n)
		}
	}
	for _, kv := range lines {
		fmt.Fprintf(w, "  %-*s  # %s\n", width, kv.key+" = "+kv.value, kv.from)
	}
	for _, warning := range s.Warnings {
		fmt.Fprintln(w, "warning:", warning)
	}
	printRequirements(w, &s.Requirements)
}

// printRequirements writes the requirements' layers and the requirements
// in force, each with the layer it comes from: nothing if there is no
// requirements file. Codex's /debug-config lists them too, with their
// sources (tui/src/debug_config.rs).
func printRequirements(w io.Writer, r *config.Requirements) {
	if !slices.ContainsFunc(r.Layers, func(l config.Layer) bool { return !l.Missing }) {
		return
	}
	fmt.Fprintln(w, "requirements, lowest precedence first:")
	num := map[*config.Layer]int{}
	for i := range r.Layers {
		l := &r.Layers[i]
		num[l] = i + 1
		where := l.Path
		if l.Missing {
			where += " (no file)"
		}
		fmt.Fprintf(w, "  %d. %-8s %s\n", i+1, l.Kind, where)
	}
	fmt.Fprintln(w, "requirements in force:")
	origins := r.Origins()
	lines := redact(flatten(r.Effective()))
	width := 0
	for _, kv := range lines {
		width = max(width, len(kv.key)+len(kv.value)+3)
	}
	for _, kv := range lines {
		l := origins[kv.key]
		fmt.Fprintf(w, "  %-*s  # %d %s\n", width, kv.key+" = "+kv.value, num[l], l.Kind)
	}
}

// secretKey matches the keys whose values may be secrets: a provider's
// headers and query parameters, where a gateway may want a key (Lesson
// 26); its key in the config, and the arguments of its auth command
// (Lesson 27). Codex keeps those as RedactedString, which prints
// <redacted>. So may the variables set for commands be (Lesson 53): Codex
// prints the whole policy as <redacted> (protocol/src/environment.rs). And
// what a plugin is started with (Lesson 75).
var secretKey = regexp.MustCompile(`^(model_providers\.[^.]+\.((http_headers|query_params)\.|experimental_bearer_token$|auth\.args$)|shell_environment_policy\.set\.|ui_plugins\.[^.]+\.args$)`)

// redact writes <redacted> for each value of lines that may be a secret.
func redact(lines []keyValue) []keyValue {
	for i, kv := range lines {
		if secretKey.MatchString(kv.key) {
			lines[i].value = "<redacted>"
		}
	}
	return lines
}

// shown is how debug config writes v, the requirements' value at key.
func shown(key string, v any) string {
	switch {
	case v == config.Dropped:
		return "(dropped)"
	case secretKey.MatchString(key):
		return "<redacted>"
	}
	return config.Format(v)
}

// alignUpTo is how far the comments of debug config may be pushed.
const alignUpTo = 48

// keyValue is a value of a config, its key a dotted path, and where it is
// from, for debug config.
type keyValue struct{ key, value, from string }

// flatten lists the values of t that are not tables, sorted by key.
func flatten(t map[string]any) []keyValue {
	var out []keyValue
	var walk func(map[string]any, []string)
	walk = func(t map[string]any, path []string) {
		for k, v := range t {
			p := append(path[:len(path):len(path)], k)
			if sub, ok := v.(map[string]any); ok {
				walk(sub, p)
				continue
			}
			out = append(out, keyValue{key: config.KeyPath(p), value: config.Format(v)})
		}
	}
	walk(t, nil)
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}
