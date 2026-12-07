package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/httpclient"
	"github.com/programming-pupil/kernel-codex/oss"
	"github.com/programming-pupil/kernel-codex/provider"
)

// Lesson 28: kcodex exec -oss runs the turn on a model server on this
// machine, Ollama or LM Studio, as codex exec --oss does. Which one:
// -local-provider, else oss_provider in the config; neither is an error,
// for exec asks nobody (Codex's TUI asks, in a picker). Which model: -m,
// else -c model=…, else the server's default, gpt-oss in its name for
// it: the model of config.toml is left aside, for it is most likely
// OpenAI's, which no server on this machine has. Before the session
// starts, the server is checked (package oss): there, new enough, the
// model pulled.

// ollamaBaseURL and lmstudioBaseURL, if not "", put the built-in ollama
// and lmstudio at another address. For tests and demos only, which run
// fake servers on ports of their own: go build -ldflags "-X
// main.ollamaBaseURL=http://127.0.0.1:PORT/v1". kcodex reads no variable
// to say where requests go (Lesson 26); Codex has two, CODEX_OSS_PORT and
// CODEX_OSS_BASE_URL, which its code calls experimental and its docs do
// not name.
var ollamaBaseURL, lmstudioBaseURL string

// builtIn is the providers built into kcodex, ollama and lmstudio where
// the two variables above put them.
func builtIn(openaiBaseURL string) map[string]provider.Info {
	all := provider.BuiltIn(openaiBaseURL)
	for id, url := range map[string]string{provider.Ollama: ollamaBaseURL, provider.LMStudio: lmstudioBaseURL} {
		if url != "" {
			p := all[id]
			p.BaseURL = url
			all[id] = p
		}
	}
	return all
}

// ossFlags are exec's -oss and -local-provider.
type ossFlags struct {
	on       bool
	provider string
}

func (o *ossFlags) add(fs *flag.FlagSet) {
	fs.BoolVar(&o.on, "oss", false, "run on a model server on this machine: Ollama or LM Studio")
	fs.StringVar(&o.provider, "local-provider", "", "with -oss, the server: ollama or lmstudio (config key: oss_provider)")
}

// ossProvider is the provider -oss runs on: -local-provider, else the
// config's oss_provider, read from the config c would load. The command
// line comes first, as in Codex (resolve_oss_provider). Its words, for
// none, with kcodex's flag.
func ossProvider(flagged string, c configFlags) (string, error) {
	id := flagged
	if id == "" {
		_, vals, err := loadConfig(c, io.Discard) // its warnings come again in a moment
		if err != nil {
			return "", err
		}
		id = vals.OSSProvider
	}
	if id == "" {
		return "", fmt.Errorf("no default OSS provider configured. Use -local-provider=provider or set oss_provider to one of: %s in config.toml",
			strings.Join(oss.Providers, ", "))
	}
	if !slices.Contains(oss.Providers, id) {
		return "", fmt.Errorf("-local-provider %s: want one of: %s", id, strings.Join(oss.Providers, ", "))
	}
	return id, nil
}

// ossOverrides are what -oss sets for this run, on top of -c: the
// provider, and its default model unless the command line names one.
func ossOverrides(id string, c configFlags) config.Overrides {
	out := config.Overrides{{Path: []string{"model_provider"}, Value: id}}
	for _, o := range c.overrides {
		if slices.Equal(o.Path, []string{"model"}) {
			return out // -m or -c model=…: the user's
		}
	}
	return append(out, config.Override{Path: []string{"model"}, Value: oss.DefaultModel(id)})
}

// ossReady checks the server of provider id, p, before the session sends
// it anything, and shows what it does on w: a pull's progress, lms's
// download. For LM Studio, it then has the model loaded in the
// background, as Codex does; the returned stop ends that load if it has
// not ended, and waits for it. Its error is not reported: the session's
// first request will say it better.
func ossReady(ctx context.Context, id string, p provider.Info, model string, w io.Writer) (stop func(), err error) {
	report := &oss.Progress{W: w, Terminal: isTerminal(w)}
	defer report.Output() // a pull cut short leaves its line open, on a terminal: end it before exec says why
	// The checks go out as every request does: through the proxy, if
	// one is set and the server is not on this machine. Lesson 29.
	f, err := httpClients(os.LookupEnv)
	if err != nil {
		return func() {}, err
	}
	hc := f.Client(httpclient.Options{ConnectTimeout: oss.ConnectTimeout})
	switch id {
	case provider.Ollama:
		return func() {}, oss.NewOllama(p.BaseURL, hc).Ready(ctx, model, report)
	case provider.LMStudio:
		lms := oss.NewLMStudio(p.BaseURL, hc)
		lms.Home, _ = os.UserHomeDir()
		if err := lms.Ready(ctx, model, report); err != nil {
			return func() {}, err
		}
		loadCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = lms.Load(loadCtx, model)
		}()
		return func() { cancel(); <-done }, nil
	}
	return func() {}, nil
}
