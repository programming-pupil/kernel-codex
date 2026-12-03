package config

// Lesson 20: an admin with a thousand machines does not copy files to each
// one. The machine's requirements.toml names a config server instead, and
// kcodex fetches the rest from it as it starts: a bundle of fragments.
// Config fragments are defaults: layers between the system's and the
// user's, which the user may change. Requirements fragments are
// requirements: layers above the system's requirements.toml.
//
// If the server cannot be reached, kcodex does not start: it would run
// without requirements an admin asked for, and the way around them would
// be to pull the network cable. Codex does the same: with no bundle and no
// valid cached one, loading the config fails (cloud-config/src/service.rs).
// Codex fetches its bundle from OpenAI's backend for a ChatGPT workspace,
// or from a company's own config server; kcodex knows the second only.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

// BundlePath is where a config server serves its bundle, below its base
// URL. Codex's is /codex/config/bundle.
const BundlePath = "/kcodex/config/bundle"

// FetchTimeout is how long Load waits for the bundle by default. Codex
// waits 20 seconds too, then fails.
const FetchTimeout = 20 * time.Second

// ConfigServer is the [config_server] table of the requirements: where the
// rest of the admin's config comes from. Only the system's
// requirements.toml may name it: a fragment cannot send kcodex elsewhere.
type ConfigServer struct {
	// BaseURL is the server's address; the bundle is at BundlePath below
	// it.
	BaseURL string `toml:"base_url"`
}

// Bundle is what a config server sends, as JSON: config fragments and
// requirements fragments, each list highest precedence first. Its shape is
// Codex's (CloudConfigBundle, config/src/cloud_config_bundle.rs).
type Bundle struct {
	Config       Fragments `json:"config_toml"`
	Requirements Fragments `json:"requirements_toml"`
}

// Fragments is a list of fragments.
type Fragments struct {
	EnterpriseManaged []Fragment `json:"enterprise_managed"`
}

// Fragment is one piece of TOML, with the admin's name for it.
type Fragment struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Contents string `json:"contents"`
}

// FetchBundle gets the bundle of the config server at baseURL.
func FetchBundle(client *http.Client, baseURL string) (*Bundle, error) {
	resp, err := client.Get(strings.TrimSuffix(baseURL, "/") + BundlePath)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s", resp.Status)
	}
	var b Bundle
	if err := json.Unmarshal(body, &b); err != nil {
		return nil, fmt.Errorf("the bundle is not JSON: %w", err)
	}
	return &b, nil
}

// fetch gets the bundle of the config server at url, with o.Fetch if
// given.
func (o Options) fetch(url string) (*Bundle, error) {
	if o.Fetch != nil {
		return o.Fetch(url)
	}
	return FetchBundle(&http.Client{Timeout: FetchTimeout}, url)
}

// layers turns the fragments into layers of kind Cloud, lowest precedence
// first: the bundle lists them the other way round. A fragment that is not
// TOML is an error, which names it; with strict, so is a key kcodex does
// not read in a config fragment.
func (f Fragments) layers(strict bool) ([]Layer, error) {
	var out []Layer
	for _, fr := range f.EnterpriseManaged {
		name := fmt.Sprintf("%s (%s)", fr.Name, fr.ID)
		v, err := parseFile(Cloud.String()+" "+name, []byte(fr.Contents))
		if err != nil {
			return nil, err
		}
		if strict {
			if err := checkStrict(Cloud.String()+" "+name, []byte(fr.Contents), v); err != nil {
				return nil, err
			}
		}
		out = append(out, Layer{Kind: Cloud, Path: name, Values: v})
	}
	slices.Reverse(out)
	return out, nil
}

// loadCloud fetches the bundle the system's requirements ask for, if they
// do, and returns its layers: the config's and the requirements'. A
// requirements fragment's [config_server] is dropped, with a warning.
func loadCloud(o Options, req *Requirements, reqFile string) (config []Layer, warnings []string, err error) {
	rules, err := req.Rules()
	if err != nil || rules.ConfigServer.BaseURL == "" {
		return nil, nil, err
	}
	url := rules.ConfigServer.BaseURL
	b, err := o.fetch(url)
	if err != nil {
		return nil, nil, fmt.Errorf("%s names the config server %s, whose config could not be loaded: %w. kcodex does not start without it", reqFile, url, err)
	}
	if config, err = b.Config.layers(o.Strict); err != nil {
		return nil, nil, err
	}
	reqLayers, err := b.Requirements.layers(false)
	if err != nil {
		return nil, nil, err
	}
	for i := range reqLayers {
		if _, ok := reqLayers[i].Values["config_server"]; ok {
			delete(reqLayers[i].Values, "config_server")
			warnings = append(warnings, fmt.Sprintf("ignoring config_server in %s: only %s may name the config server", reqLayers[i].Name(), reqFile))
		}
	}
	req.Layers = append(req.Layers, reqLayers...)
	if _, err := req.Rules(); err != nil {
		return nil, nil, err
	}
	return config, warnings, nil
}
