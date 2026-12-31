package main

import (
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/features"
	"github.com/programming-pupil/kernel-codex/httpclient"
	"github.com/programming-pupil/kernel-codex/instructions"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/provider"
)

const debugModelsUsage = `Usage: kcodex debug models [-json] [-bundled] [-refresh] [-p profile] [-c key=value]... [MODEL]

The model catalog in force: the one built into kcodex; the one the
config's model_catalog_json names, in its place; or, if the provider in
force has a model_catalog_url, the one its server lists there, from the
cache in the kcodex home while it is fresh, and where it came from. With
MODEL, the entry MODEL finds there, the config's model_context_window,
model_auto_compact_token_limit and tool_output_token_limit applied, and
what follows from it; a model no entry fits gets the fallback entry.
-json prints the catalog, or the entry, as JSON: the catalog's own form. An
entry with no system prompt of its own has kcodex's put in, as a session that
runs commands gets it: in a file for model_catalog_json each must have one.
-bundled shows the built-in catalog, and asks no server. -refresh asks
the server, whatever the cache holds.
`

// runDebugModels shows what kcodex knows of the models. Codex's is codex
// debug models, which prints its catalog as JSON (cli/src/main.rs): from
// the server, with --bundled the built-in one.
func runDebugModels(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug models", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugModelsUsage) }
	asJSON := fs.Bool("json", false, "print JSON")
	bundled := fs.Bool("bundled", false, "the built-in catalog: ask no server")
	refresh := fs.Bool("refresh", false, "ask the server, whatever the cache holds")
	var c configFlags
	c.add(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() > 1 {
		if err == nil {
			fs.Usage()
		}
		return 2
	}
	_, cfg, err := loadConfig(c, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	explicit, err := modelCatalog(cfg)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	catalog, origin := models.BundledCatalog(), models.Bundled
	from, status := "built in", ""
	find := func(name string) models.Info { return catalog.Lookup(name, origin) }
	switch {
	case *bundled:
	case explicit != nil:
		catalog, origin = *explicit, models.ExplicitConfig
		from = "model_catalog_json " + cfg.ModelCatalogJSON
	default:
		// The provider's own catalog, if it has one (Lesson 34).
		id, prov, err := selectProvider(cfg, false, io.Discard)
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		m, err := catalogManager(prov, os.LookupEnv)
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		if m == nil {
			break
		}
		how := models.OnlineIfUncached
		if *refresh {
			how = models.Online
		}
		_ = m.Refresh(context.Background(), how) // the error is in Status
		catalog, find = m.Catalog(), m.Lookup
		from, status = "model_catalog_url of "+id, describeStatus(m.Status(), time.Now())
	}
	var v any = catalog
	if fs.NArg() == 1 {
		name := fs.Arg(0)
		found := find(name)
		m := modelOverrides(cfg).Apply(found)
		if m.Origin == models.Synthetic {
			fmt.Fprintln(stderr, "kcodex: warning:", models.FallbackWarning(name))
		}
		if *asJSON {
			v = m
		} else {
			printModel(stdout, found, m, cfg)
			return 0
		}
	} else if !*asJSON {
		printCatalog(stdout, catalog, from, status)
		return 0
	}
	switch t := v.(type) { // Lesson 78
	case models.Info:
		v = withInstructions(t)
	case models.Catalog:
		for i, m := range t.Models {
			t.Models[i] = withInstructions(m)
		}
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s\n", b)
	return 0
}

// withInstructions is m with the system prompt a session on it starts with,
// one that has every tool.
func withInstructions(m models.Info) models.Info {
	p := instructions.For(m, func(string) bool { return true })
	m.ModelMessages.InstructionsTemplate = &p
	return m
}

// catalogManager is the Manager of p's own catalog, at its
// model_catalog_url, asked with p's query parameters, headers and key,
// on a client from httpClients (Lesson 29), cached in the kcodex home;
// nil if p has none. Lesson 34.
func catalogManager(p provider.Info, env provider.LookupEnv) (*models.Manager, error) {
	if p.ModelCatalogURL == "" {
		return nil, nil
	}
	identity, err := p.CatalogIdentity(env)
	if err != nil {
		return nil, err
	}
	c, err := p.Client(env)
	if err != nil {
		return nil, err
	}
	f, err := httpClients(env)
	if err != nil {
		return nil, err
	}
	c.HTTP = f.Client(httpclient.Options{}) // the time a fetch may take is models.FetchTimeout
	home, err := config.Home(os.Getenv("KCODEX_HOME"))
	if err != nil {
		return nil, err
	}
	src := models.Source{
		Fetch: func(ctx context.Context, version string) (*codexapi.ModelsReply, error) {
			return c.ListModels(ctx, p.ModelCatalogURL, version)
		},
		Identity: identity,
		Only:     true,
	}
	return models.NewManager(src, &models.FileCache{Path: filepath.Join(home, models.CacheFile)}), nil
}

// setCatalog says in ac where the models are looked up: the catalog
// model_catalog_json names, or the provider's own, if it has one; else
// neither, and the built-in one it is. how says whether the provider's
// server may be asked for it.
func setCatalog(ctx context.Context, ac *kc.Config, cfg config.Values, prov provider.Info, how models.Strategy, stderr io.Writer) error {
	var err error
	if ac.Catalog, err = modelCatalog(cfg); err != nil || ac.Catalog != nil {
		return err
	}
	// The provider's own catalog: from the cache while it is fresh, else
	// from its server, which has models.FetchTimeout to answer. One it
	// does not send leaves no models to look up; the turn goes on, on the
	// fallback entry, as in Codex (Lesson 34).
	if ac.Models, err = catalogManager(prov, os.LookupEnv); err != nil || ac.Models == nil {
		return err
	}
	if err := ac.Models.Refresh(ctx, how); err != nil {
		fmt.Fprintln(stderr, "kcodex: warning: model catalog:", err)
	}
	return nil
}

// describeStatus says where a Manager's catalog came from, and when.
func describeStatus(st models.Status, now time.Time) string {
	ago := func(t time.Time) string { return now.Sub(t).Round(time.Second).String() + " ago" }
	var s string
	switch st.From {
	case models.FromServer:
		s = "fetched now"
	case models.FromCache:
		s = "from the cache, fetched " + ago(st.FetchedAt)
	default:
		s = string(st.From)
	}
	if st.ETag != "" {
		s += ", etag " + st.ETag
	}
	if st.CacheMiss != "" && st.From != models.FromCache {
		s += "; cache not used: " + st.CacheMiss
	}
	if st.Err != nil {
		s += "; fetch failed: " + st.Err.Error()
	}
	return s
}

// modelCatalog is the catalog model_catalog_json names, read; nil if it
// names none: the built-in one, then.
func modelCatalog(cfg config.Values) (*models.Catalog, error) {
	if cfg.ModelCatalogJSON == "" {
		return nil, nil
	}
	c, err := models.ReadCatalog(cfg.ModelCatalogJSON)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// modelOverrides is what the config changes of every model's entry.
func modelOverrides(cfg config.Values) models.Overrides {
	return models.Overrides{
		ContextWindow:         cfg.ModelContextWindow,
		AutoCompactTokenLimit: cfg.ModelAutoCompactTokenLimit,
		ToolOutputTokenLimit:  cfg.ToolOutputTokenLimit,
	}
}

// autoCompact is what the config says of when to make a conversation short: where
// the line is, modelOverrides has, and whether there is one, the features.
// Lesson 96.
func autoCompact(cfg config.Values) kc.AutoCompact {
	return kc.AutoCompact{
		Counts:    compact.Scope(cfg.ModelAutoCompactTokenLimitScope),
		AfterTurn: cfg.ModelPostTurnCompactThresholdPercent,
		// Lessons 104 and 105: whether at all, the features say.
		Ahead:    cmp.Or(cfg.ModelAsyncCompactThresholdPercent, compact.AheadPercent),
		Idle:     time.Duration(cfg.ModelIdleCompactLeadMinutes) * time.Minute,
		IdleFrom: cfg.ModelIdleCompactMinTokens,
		Remind:   cfg.ModelContextReminderTokens, // Lesson 106: so do they of this
	}
}

// compactBy is who makes a conversation short, by what the config asks and provider id can
// do. The string, if not "", is for the user: the server cannot, and the model does it.
// Lesson 102.
func compactBy(asked kc.CompactBy, id string, prov provider.Info) (kc.CompactBy, string) {
	if asked != kc.ByServer || prov.Compacts(id) {
		return asked, ""
	}
	return kc.ByModel, fmt.Sprintf(`compact_with = %q is ignored: provider %s is not known to make conversations short (capabilities.remote_compaction = "v2" says it does): the model writes a summary`, asked, id)
}

// printCatalog lists the catalog, one model a line, in its order; from
// says where it came from, status, if not "", how it is (describeStatus).
func printCatalog(w io.Writer, c models.Catalog, from, status string) {
	n := fmt.Sprintf("%d models", len(c.Models))
	if len(c.Models) == 1 {
		n = "1 model"
	}
	fmt.Fprintf(w, "catalog: %s, %s\n", from, n)
	if status != "" {
		fmt.Fprintf(w, "status:  %s\n", status)
	}
	fmt.Fprintf(w, "%-26s %-6s %9s %9s %14s  %s\n", "MODEL", "PICKER", "WINDOW", "MAX", "TOOL OUTPUT", "EFFORT")
	for _, m := range c.Models {
		fmt.Fprintf(w, "%-26s %-6s %9s %9s %14s  %s\n", m.Slug, m.Visibility, tokens(m.ContextWindow),
			tokens(m.MaxContextWindow), truncation(m.TruncationPolicy), effort(m))
	}
}

// printModel shows the entry found for a model, before (found) and after
// (m) the config's overrides.
func printModel(w io.Writer, found, m models.Info, cfg config.Values) {
	from := m.Origin.String()
	if m.Origin == models.Synthetic {
		from += " (no entry fits)"
	} else {
		from += ", entry " + found.DisplayName
	}
	changed := func(key string, set bool) string {
		if set {
			return " (" + key + ")"
		}
		return ""
	}
	window := tokens(m.ContextWindow)
	if m.MaxContextWindow > 0 {
		window += ", max " + tokens(m.MaxContextWindow)
	}
	if asked := cfg.ModelContextWindow; asked > 0 {
		window += " (model_context_window = " + tokens(asked)
		if asked != m.ContextWindow {
			window += ": held to the max"
		}
		window += ")"
	}
	for _, kv := range [][2]string{
		{"model", m.Slug},
		{"from", from},
		{"context window", window},
		{"usable", fmt.Sprintf("%s (%d%%)", tokens(m.UsableContextWindow()), m.EffectiveContextWindowPercent)},
		{"auto-compact at", compactAt(m, cfg)},
		{"tool output", truncation(m.TruncationPolicy) + changed("tool_output_token_limit", m.TruncationPolicy != found.TruncationPolicy)},
		{"reasoning effort", effort(m)},
		{"reasoning summary", fmt.Sprintf("%s (parameter: %t)", or(m.DefaultReasoningSummary, "auto"), m.SupportsReasoningSummaryParameter)},
		{"verbosity", fmt.Sprintf("%s (parameter: %t)", or(m.DefaultVerbosity, "-"), m.SupportVerbosity)},
		{"effort updates", fmt.Sprint(m.SupportsReasoningEffortUpdates)}, // Lesson 24
		{"service tiers", tiers(m)},
		{"input", strings.Join(m.InputModalities, ", ")},
		{"shell", m.ShellType},
		{"apply_patch", or(m.ApplyPatchToolType, "-")},
		{"tool search", fmt.Sprint(m.SupportsSearchTool)}, // Lesson 65
		{"tool mode", or(m.ToolMode, "-")},                // Lesson 71
		{"responses lite", fmt.Sprint(m.UseResponsesLite)},
	} {
		fmt.Fprintf(w, "%-18s %s\n", kv[0]+":", kv[1])
	}
}

// compactAt is where the line is for m: Lesson 22 says what it comes to, and Lesson
// 96 goes by it.
func compactAt(m models.Info, cfg config.Values) string {
	on := features.All.Resolve(knownFeatures(cfg.Features))
	if !on.Enabled(features.AutoCompaction) {
		return "never (auto_compaction is off)"
	}
	line := autoCompact(cfg).Line(m)
	at := tokens(line.At)
	if limit := m.AutoCompactTokenLimit; limit == 0 {
		at += " (90% of the window)"
	} else {
		by := "the entry's limit, "
		if cfg.ModelAutoCompactTokenLimit > 0 {
			by = "model_auto_compact_token_limit = "
		}
		at += " (" + by + tokens(limit)
		if limit > line.At {
			at += ": held to 90% of the window"
		}
		at += ")"
	}
	if line.Counts == compact.Since {
		at += ", of what comes after the first request; at " + tokens(line.Window) + " in any case"
	}
	if n := line.AfterTurn; n > 0 {
		at += fmt.Sprintf("; once a turn is over, at %s (%d%% of the usable)", tokens(line.Window*int64(n)/100), n)
	}
	if on.Enabled(features.AsyncCompaction) { // Lesson 104
		at += "; the summary is begun at " + tokens(line.Ahead)
	}
	if on.Enabled(features.IdleCompaction) { // Lesson 105
		when := autoCompact(cfg)
		lead := cmp.Or(when.Idle, compact.BeforeGone)
		at += fmt.Sprintf("; while nobody is there, one is written %d min before the cache may be gone, if it is worth it", int(lead.Minutes()))
		if n := when.IdleFrom; n > 0 {
			at += ", from " + tokens(n) + " on"
		}
	}
	if on.Enabled(features.TokenBudget) { // Lesson 106
		at += "; the model is told once with " + tokens(autoCompact(cfg).LeftToRemind(m, line)) + " left"
	}
	return at
}

func tokens(n int64) string {
	if n == 0 {
		return "-"
	}
	return thousands(int(n))
}

func truncation(p models.TruncationPolicy) string {
	return thousands(int(p.Limit)) + " " + p.Mode
}

// tiers are the service tiers the model lists, besides flex.
func tiers(m models.Info) string {
	var ids []string
	for _, t := range m.ServiceTiers {
		ids = append(ids, t.ID)
	}
	return or(strings.Join(ids, ", "), "-")
}

// effort is the model's default effort, and those it takes.
func effort(m models.Info) string {
	var all []string
	for _, l := range m.SupportedReasoningLevels {
		all = append(all, l.Effort)
	}
	if len(all) == 0 {
		return or(m.DefaultReasoningLevel, "-") + " (none to pick from)"
	}
	return or(m.DefaultReasoningLevel, "-") + " of " + strings.Join(all, ", ")
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
