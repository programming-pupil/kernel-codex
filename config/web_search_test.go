package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/websearch"
)

// TestWebSearch: web_search and [tools.web_search] are read from the
// layers, the table key by key, a list whole. Lesson 63.
func TestWebSearch(t *testing.T) {
	home := t.TempDir()
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(home, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(FileName, `web_search = "cached"
[tools.web_search]
context_size = "low"
allowed_domains = ["sqlite.org", "go.dev"]
location = { country = "NZ", timezone = "Pacific/Auckland" }
`)
	write("docs"+ProfileSuffix, `[tools.web_search]
allowed_domains = ["pkg.go.dev"]
location = { city = "Wellington" }
`)
	live, err := ParseOverride("web_search=live")
	if err != nil {
		t.Fatal(err)
	}
	nz := websearch.Location{Country: "NZ", Timezone: "Pacific/Auckland"}
	city := nz
	city.City = "Wellington"
	for _, tt := range []struct {
		name string
		o    Options
		want websearch.Config
	}{
		{"nothing set", Options{Home: t.TempDir()}, websearch.Config{}},
		{"the user's", Options{Home: home},
			websearch.Config{Mode: websearch.Cached, ContextSize: "low", AllowedDomains: []string{"sqlite.org", "go.dev"}, Location: nz}},
		{"with a profile and a flag", Options{Home: home, Profile: "docs", Overrides: []Override{live}},
			websearch.Config{Mode: websearch.Live, ContextSize: "low", AllowedDomains: []string{"pkg.go.dev"}, Location: city}},
	} {
		v, warnings := enforce(t, tt.o)
		if got := v.Search(); !reflect.DeepEqual(got, tt.want) || len(warnings) > 0 {
			t.Errorf("%s: %+v, want %+v; warnings %q", tt.name, got, tt.want, warnings)
		}
	}
}

// TestWebSearchWrong: a value that cannot work is an error that says which
// file set it, searching or not.
func TestWebSearchWrong(t *testing.T) {
	for user, want := range map[string]string{
		`web_search = "on"`:                                          `web_search = "on" (user `,
		`web_search = true`:                                          `web_search = true (user `,
		"[tools.web_search]\ncontext_size = \"huge\"":                `tools.web_search.context_size = "huge" (user `,
		"[tools.web_search]\nallowed_domains = [\"https://go.dev\"]": `tools.web_search.allowed_domains = ["https://go.dev"] (user `,
	} {
		s, err := Load(adminHome(t, user+"\n", ""))
		if err == nil {
			_, _, err = s.Enforce()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error with %s", user, err, want)
		}
	}
}

// TestAllowedWebSearchModes: an admin's list keeps the user to it, with a
// word to one who set another; it never turns the search on, and disabled
// may always be had. Lesson 63.
func TestAllowedWebSearchModes(t *testing.T) {
	for _, tt := range []struct{ name, user, required, want, warning string }{
		{"allowed", `web_search = "cached"`, `allowed_web_search_modes = ["cached", "live"]`, "cached", ""},
		{"not set by the user", ``, `allowed_web_search_modes = ["cached"]`, "", ""},
		{"disabled by the user", `web_search = "disabled"`, `allowed_web_search_modes = ["live"]`, "disabled", ""},
		{"gives way", `web_search = "live"`, `allowed_web_search_modes = ["indexed", "cached"]`, "cached",
			`allowed_web_search_modes = ["indexed", "cached"] (requirements, `},
		{"an empty list", `web_search = "live"`, `allowed_web_search_modes = []`, "disabled", `is not allowed by allowed_web_search_modes = [] (`},
	} {
		s, err := Load(adminHome(t, tt.user+"\n", tt.required+"\n"))
		if err != nil {
			t.Fatal(err)
		}
		v, warnings, err := s.Enforce()
		if err != nil {
			t.Fatal(err)
		}
		if v.WebSearch != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, v.WebSearch, tt.want)
		}
		text := strings.Join(warnings, "\n")
		if (text == "") != (tt.warning == "") || !strings.Contains(text, tt.warning) || text != "" && !strings.HasSuffix(text, `Using "`+tt.want+`".`) {
			t.Errorf("%s: warnings %q", tt.name, text)
		}
		replaced, err := s.Replaced()
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := replaced["web_search"]; ok != (tt.warning != "") || ok && got != tt.want {
			t.Errorf("%s: Replaced %v", tt.name, replaced)
		}
	}
	s, err := Load(adminHome(t, "", "allowed_web_search_modes = [\"cahced\"]\n"))
	if err == nil {
		_, _, err = s.Enforce()
	}
	if err == nil || !strings.Contains(err.Error(), `there is no mode "cahced"`) {
		t.Errorf("a mode that is none: %v", err)
	}
}

// TestWebSearchCapabilities: what a provider's web search can do is read
// from its table.
func TestWebSearchCapabilities(t *testing.T) {
	v, warnings := enforce(t, adminHome(t, azure+"\n[model_providers.azure.capabilities]\nweb_search = true\nexternal_web_access = false\n", ""))
	c := v.ModelProviders["azure"].Capabilities
	if len(warnings) > 0 || c.WebSearch == nil || !*c.WebSearch || c.ExternalWebAccess == nil || *c.ExternalWebAccess {
		t.Errorf("%+v, warnings %q", c, warnings)
	}
}
