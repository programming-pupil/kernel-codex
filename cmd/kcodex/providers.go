package main

import (
	"cmp"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/provider"
)

const debugProvidersUsage = `Usage: kcodex debug providers [-p profile] [-c key=value]... [-strict-config]

The providers exec may send its requests to: the built-in ones and those
of model_providers, the one model_provider picks marked *. For each, where
its requests go, the variable its key is read from and whether it is set
(or that the key is in the config, or which command prints it, how long
its token is kept, and where the command runs),
the headers it sends, how often it tries again and how long a reply may
stay quiet. No key is printed, nor the value of a header or of a query
parameter: a gateway may want a key in any of them.
`

// runDebugProviders shows the providers there are, and which one exec
// sends to. Lesson 26.
func runDebugProviders(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug providers", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugProvidersUsage) }
	var c configFlags
	c.add(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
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
	all, err := provider.Merge(provider.BuiltIn(cfg.OpenAIBaseURL), cfg.ModelProviders)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	selected := cmp.Or(cfg.ModelProvider, provider.OpenAI)
	printProviders(stdout, all, selected, os.LookupEnv)
	if _, err := provider.Select(selected, all); err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	return 0
}

// printProviders writes each provider of all, by id, selected marked *.
// env says whether the variables are set; their values are not printed.
func printProviders(w io.Writer, all map[string]provider.Info, selected string, env provider.LookupEnv) {
	set := func(name string) string {
		if v, _ := env(name); strings.TrimSpace(v) != "" {
			return "set"
		}
		return "not set"
	}
	for i, id := range slices.Sorted(maps.Keys(all)) {
		p := all[id]
		if i > 0 {
			fmt.Fprintln(w)
		}
		mark := " "
		if id == selected {
			mark = "*"
		}
		fmt.Fprintf(w, "%s %s (%s)\n", mark, id, p.Name)
		key := "none"
		if name := p.KeySource(); name != "" {
			key = fmt.Sprintf("$%s (%s)", name, set(name))
		} else if p.ExperimentalBearerToken != "" {
			key = "in the config (experimental_bearer_token)" // Lesson 27
		}
		lines := [][2]string{{"url", p.URL()}, {"key", key}}
		if a := p.Auth; a != nil { // Lesson 27
			from := "the output of " + a.Command
			if len(a.Args) > 0 {
				from += " <args redacted>"
			}
			kept := a.RefreshInterval().String()
			if a.RefreshInterval() == 0 {
				kept = "until a 401"
			}
			lines[1][1] = from
			lines = append(lines, [2]string{"token kept", kept}, [2]string{"auth timeout", a.Timeout().String()},
				[2]string{"auth cwd", cmp.Or(a.Cwd, "(where kcodex runs)")})
		}
		var headers []string
		for _, name := range slices.Sorted(maps.Keys(p.HTTPHeaders)) {
			headers = append(headers, name+": <redacted>")
		}
		for _, name := range slices.Sorted(maps.Keys(p.EnvHTTPHeaders)) {
			v := p.EnvHTTPHeaders[name]
			headers = append(headers, fmt.Sprintf("%s: $%s (%s)", name, v, set(v)))
		}
		for _, h := range headers {
			lines = append(lines, [2]string{"header", h})
		}
		lines = append(lines, [2]string{"retries", fmt.Sprint(p.StreamRetries())},
			[2]string{"idle timeout", p.IdleTimeout().String()})
		for _, kv := range lines {
			fmt.Fprintf(w, "    %-13s %s\n", kv[0]+":", kv[1])
		}
	}
}
