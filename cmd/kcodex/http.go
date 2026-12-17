package main

import (
	"flag"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/httpclient"
	"github.com/programming-pupil/kernel-codex/provider"
)

// Lesson 29: every request kcodex sends goes out on a client from
// httpclient, made from the environment: the proxy, the certificates.
// A client made anywhere else would skip both.

// httpClients is where the program's HTTP clients come from: httpclient,
// with the variables in env. Each call reads them afresh, as Codex reads
// its CA file each time it builds a client. Every request says it is
// kcodex's (Lesson 30).
func httpClients(env provider.LookupEnv) (*httpclient.Factory, error) {
	f, err := httpclient.New(httpclient.LookupEnv(env))
	if err != nil {
		return nil, err
	}
	return f.WithIdentity(identity(env)), nil
}

// originator is the name kcodex's requests give for the program: its
// own. Codex's are codex_cli_rs, and codex_exec for codex exec; a server
// reads them to tell Codex's requests from others'. Lesson 30.
const originator = "kcodex"

// identity is who kcodex's requests say sends them: kcodex, this
// version, on this system, in the terminal env says. Lesson 30.
func identity(env provider.LookupEnv) httpclient.Identity {
	return httpclient.Identity{
		Originator: originator,
		UserAgent:  httpclient.UserAgent(originator, version, httpclient.LookupEnv(env)),
	}
}

// fetchBundle gets the bundle of the config server at baseURL, on a
// client from httpClients, as Load would on its own, with a timeout.
func fetchBundle(baseURL string) (*config.Bundle, error) {
	f, err := httpClients(os.LookupEnv)
	if err != nil {
		return nil, err
	}
	return config.FetchBundle(f.Client(httpclient.Options{Timeout: config.FetchTimeout}), baseURL)
}

const debugHTTPUsage = `Usage: kcodex debug http [-p profile] [-c key=value]... [-strict-config] [URL]...

How kcodex's requests go out, as the environment says: the proxy
variables that are set, the certificates a server's must chain to, and,
for each URL, or else for the address of each provider, the proxy a
request goes through, or that it goes direct, and why. Nothing is sent.
A proxy's password is not printed.
`

// proxyVars are the variables a proxy is read from, in the order printed.
var proxyVars = []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy",
	"ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"}

// runDebugHTTP shows how kcodex's requests go out. Codex's doctor lists
// the same variables (cli/src/doctor/network.rs).
func runDebugHTTP(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug http", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugHTTPUsage) }
	var c configFlags
	c.add(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	f, err := httpClients(os.LookupEnv)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	type target struct{ name, url string }
	var targets []target
	for _, arg := range fs.Args() {
		targets = append(targets, target{url: arg})
	}
	if len(targets) == 0 {
		_, cfg, err := loadConfig(c, stderr)
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		all, err := provider.Merge(builtIn(cfg.OpenAIBaseURL), cfg.ModelProviders)
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		for _, id := range slices.Sorted(maps.Keys(all)) {
			targets = append(targets, target{id, all[id].URL()})
		}
	}

	fmt.Fprintln(stdout, "proxy variables:")
	none := true
	for _, name := range proxyVars {
		if v, _ := os.LookupEnv(name); strings.TrimSpace(v) != "" {
			if !strings.HasSuffix(strings.ToUpper(name), "NO_PROXY") {
				v = httpclient.Redact(v)
			}
			fmt.Fprintf(stdout, "    %s = %s\n", name, v)
			none = false
		}
	}
	if none {
		fmt.Fprintln(stdout, "    none set")
	}
	fmt.Fprintln(stdout, "certificates:")
	fmt.Fprintln(stdout, "    "+f.Trust().String())
	fmt.Fprintln(stdout, "requests:")
	code := 0
	for _, t := range targets {
		label := t.url
		if t.name != "" {
			label = fmt.Sprintf("%-9s %s", t.name, t.url)
		}
		u, err := url.Parse(t.url)
		if err != nil || u.Host == "" {
			fmt.Fprintf(stdout, "    %s → not an address\n", label)
			code = 1
			continue
		}
		proxy, why := f.Route(u)
		if proxy == nil {
			fmt.Fprintf(stdout, "    %s → direct (%s)\n", label, why)
		} else {
			fmt.Fprintf(stdout, "    %s → %s (%s)\n", label, httpclient.Redact(proxy.String()), why)
		}
	}
	return code
}
