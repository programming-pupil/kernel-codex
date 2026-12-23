package provider_test

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/provider"
)

// TestCatalogIdentity: the same provider and key make the same identity;
// another key, header, query or catalog address another one. An auth
// command's identity is the command's, whatever token it prints. The
// key is not in it. Lesson 34.
func TestCatalogIdentity(t *testing.T) {
	corp := provider.Info{Name: "Corp", BaseURL: "https://llm.corp.test/v1", EnvKey: "CORP_KEY",
		ModelCatalogURL: "https://llm.corp.test/codex/models", QueryParams: map[string]string{"team": "a"},
		HTTPHeaders: map[string]string{"X-Team": "a"}}
	vars := env(map[string]string{"CORP_KEY": "test-key-1", "OTHER_KEY": "test-key-2"})
	id := func(p provider.Info) string {
		t.Helper()
		s, err := p.CatalogIdentity(vars)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	base := id(corp)
	if len(base) != 64 || strings.Contains(base, "test-key") || id(corp) != base {
		t.Fatalf("identity %q", base)
	}
	other := func(change func(*provider.Info)) provider.Info {
		p := corp
		p.QueryParams = map[string]string{"team": "a"}
		p.HTTPHeaders = map[string]string{"X-Team": "a"}
		change(&p)
		return p
	}
	for name, p := range map[string]provider.Info{
		"key":     other(func(p *provider.Info) { p.EnvKey = "OTHER_KEY" }),
		"header":  other(func(p *provider.Info) { p.HTTPHeaders["X-Team"] = "b" }),
		"query":   other(func(p *provider.Info) { p.QueryParams["team"] = "b" }),
		"catalog": other(func(p *provider.Info) { p.ModelCatalogURL += "?v=2" }),
		"base":    other(func(p *provider.Info) { p.BaseURL = "https://llm.corp.test/v2" }),
	} {
		if id(p) == base {
			t.Errorf("another %s, the same identity", name)
		}
	}
	// A field's length goes before it: a header's value cannot pass for
	// the next header's name.
	a := provider.Info{Name: "x", HTTPHeaders: map[string]string{"A": "bC", "D": "e"}}
	b := provider.Info{Name: "x", HTTPHeaders: map[string]string{"A": "b", "Cd": "e"}}
	if id(a) == id(b) {
		t.Error("two sets of headers, one identity")
	}

	// The command is not run: its identity is the command, args and all.
	cmd := provider.Info{Name: "Corp", Auth: &provider.CommandAuth{Command: "no-such-command", Args: []string{"--team", "a"}}}
	c2 := cmd
	c2.Auth = &provider.CommandAuth{Command: "no-such-command", Args: []string{"--team", "b"}}
	if id(cmd) == id(c2) {
		t.Error("two auth commands, one identity")
	}

	if _, err := corp.CatalogIdentity(env(nil)); err == nil {
		t.Error("no key, and no error")
	}
}

// TestCheckCatalogURL: model_catalog_url is a whole address, as Codex
// wants it, of http or https.
func TestCheckCatalogURL(t *testing.T) {
	for url, ok := range map[string]bool{
		"https://llm.corp.test/codex/models": true,
		"http://127.0.0.1:8061/models?x=1":   true,
		"/codex/models":                      false,
		"llm.corp.test/models":               false,
		"ftp://llm.corp.test/models":         false,
	} {
		err := provider.Info{Name: "Corp", ModelCatalogURL: url}.Check()
		if (err == nil) != ok || err != nil && err.Error() != "model_catalog_url must be an absolute URL" {
			t.Errorf("%s: %v", url, err)
		}
	}
}
