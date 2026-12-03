package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/models"
)

const debugModelsUsage = `Usage: kcodex debug models [-json] [-p profile] [-c key=value]... [MODEL]

The model catalog in force: the one built into kcodex, or the one the
config's model_catalog_json names, in its place. With MODEL, the entry
MODEL finds there, the config's model_context_window,
model_auto_compact_token_limit and tool_output_token_limit applied, and
what follows from it; a model no entry fits gets the fallback entry.
-json prints the catalog, or the entry, as JSON: the catalog's own form.
`

// runDebugModels shows what kcodex knows of the models. Codex's is codex
// debug models, which prints its catalog as JSON (cli/src/main.rs).
func runDebugModels(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug models", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugModelsUsage) }
	asJSON := fs.Bool("json", false, "print JSON")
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
	if explicit != nil {
		catalog, origin = *explicit, models.ExplicitConfig
	}
	var v any = catalog
	if fs.NArg() == 1 {
		name := fs.Arg(0)
		found := catalog.Lookup(name, origin)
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
		printCatalog(stdout, catalog, origin, cfg.ModelCatalogJSON)
		return 0
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s\n", b)
	return 0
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

// printCatalog lists the catalog, one model a line, in its order.
func printCatalog(w io.Writer, c models.Catalog, origin models.Origin, file string) {
	from := "built in"
	if origin == models.ExplicitConfig {
		from = "model_catalog_json " + file
	}
	n := fmt.Sprintf("%d models", len(c.Models))
	if len(c.Models) == 1 {
		n = "1 model"
	}
	fmt.Fprintf(w, "catalog: %s, %s\n", from, n)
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
	compact := tokens(m.AutoCompactThreshold())
	if limit := m.AutoCompactTokenLimit; limit == 0 {
		compact += " (90% of the window)"
	} else {
		by := "the entry's limit, "
		if cfg.ModelAutoCompactTokenLimit > 0 {
			by = "model_auto_compact_token_limit = "
		}
		compact += " (" + by + tokens(limit)
		if limit > m.AutoCompactThreshold() {
			compact += ": held to 90% of the window"
		}
		compact += ")"
	}
	for _, kv := range [][2]string{
		{"model", m.Slug},
		{"from", from},
		{"context window", window},
		{"usable", fmt.Sprintf("%s (%d%%)", tokens(m.UsableContextWindow()), m.EffectiveContextWindowPercent)},
		{"auto-compact at", compact},
		{"tool output", truncation(m.TruncationPolicy) + changed("tool_output_token_limit", m.TruncationPolicy != found.TruncationPolicy)},
		{"reasoning effort", effort(m)},
		{"reasoning summary", fmt.Sprintf("%s (parameter: %t)", or(m.DefaultReasoningSummary, "auto"), m.SupportsReasoningSummaryParameter)},
		{"verbosity", fmt.Sprintf("%s (parameter: %t)", or(m.DefaultVerbosity, "-"), m.SupportVerbosity)},
		{"effort updates", fmt.Sprint(m.SupportsReasoningEffortUpdates)}, // Lesson 24
		{"service tiers", tiers(m)},
		{"input", strings.Join(m.InputModalities, ", ")},
		{"shell", m.ShellType},
		{"apply_patch", or(m.ApplyPatchToolType, "-")},
		{"responses lite", fmt.Sprint(m.UseResponsesLite)},
	} {
		fmt.Fprintf(w, "%-18s %s\n", kv[0]+":", kv[1])
	}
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
