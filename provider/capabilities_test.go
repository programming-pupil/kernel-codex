package provider_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/provider"
)

// TestCyberAccessPrograms: may a request to the provider carry an access
// program? capabilities.cyber_access_programs says so when set; not set,
// only the built-in openai does, by its id, as Codex's
// supports_cyber_access_programs: another provider named "OpenAI" at
// OpenAI's address is still not openai. Lesson 37.
func TestCyberAccessPrograms(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name string
		id   string
		p    provider.Info
		want bool
	}{
		{"openai", provider.OpenAI, provider.BuiltIn("")[provider.OpenAI], true},
		{"openai elsewhere", provider.OpenAI, provider.BuiltIn("http://127.0.0.1:8080/v1")[provider.OpenAI], true},
		{"openai, said no", provider.OpenAI, provider.Info{Name: "OpenAI", Capabilities: provider.Capabilities{CyberAccessPrograms: &no}}, false},
		{"ollama", provider.Ollama, provider.BuiltIn("")[provider.Ollama], false},
		{"own, named OpenAI", "gw", provider.Info{Name: "OpenAI", BaseURL: "https://api.openai.com/v1"}, false},
		{"own, said yes", "gw", provider.Info{Name: "Gateway", Capabilities: provider.Capabilities{CyberAccessPrograms: &yes}}, true},
	} {
		if got := tc.p.SupportsCyberAccessPrograms(tc.id); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestCompacts: does the provider make a conversation short itself? What it says goes; not
// said, OpenAI does, wherever its requests go, and Azure does; nobody else. Lesson 102.
func TestCompacts(t *testing.T) {
	own := func(name, url, says string) provider.Info {
		return provider.Info{Name: name, BaseURL: url, Capabilities: provider.Capabilities{RemoteCompaction: says}}
	}
	for _, tc := range []struct {
		name string
		id   string
		p    provider.Info
		want bool
	}{
		{"openai", provider.OpenAI, provider.BuiltIn("")[provider.OpenAI], true},
		{"openai elsewhere", provider.OpenAI, provider.BuiltIn("https://gw.test/v1")[provider.OpenAI], true},
		{"openai, said no", provider.OpenAI, own("OpenAI", "", "unsupported"), false},
		{"ollama", provider.Ollama, provider.BuiltIn("")[provider.Ollama], false},
		{"own", "gw", own("Gateway", "https://gw.test/v1", ""), false},
		{"own, named OpenAI", "gw", own("OpenAI", "https://gw.test/v1", ""), false},
		{"own, said yes", "gw", own("Gateway", "https://gw.test/v1", "v2"), true},
		{"azure by its name", "az", own("Azure", "https://gw.test/v1", ""), true},
		{"azure by its address", "az", own("Ours", "https://Shop.OpenAI.Azure.com/openai/v1", ""), true},
		{"azure, said no", "az", own("Azure", "https://shop.openai.azure.com/openai/v1", "unsupported"), false},
		{"Chat Completions", "gw", provider.Info{Name: "Azure", WireAPI: "chat"}, false},
	} {
		if got := tc.p.Compacts(tc.id); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	if err := (provider.Info{Name: "Gateway", WireAPI: "chat", Capabilities: provider.Capabilities{RemoteCompaction: "v2"}}).Check(); err == nil {
		t.Error("Chat Completions, and it is to make conversations short: nothing said")
	}
}

// TestNotRead: what does the provider's server not read of a conversation from elsewhere? What
// it says goes, also that there is nothing; not said, what is known of the servers known by
// name; of all others, nothing. Lesson 108.
func TestNotRead(t *testing.T) {
	official := dialect.PlainThoughts | dialect.LongCallIDs
	own := func(p provider.Info, says ...string) provider.Info {
		p.Capabilities.CannotRead = says
		return p
	}
	builtIn := provider.BuiltIn("")
	for _, tc := range []struct {
		name string
		id   string
		p    provider.Info
		want dialect.Set
	}{
		{"openai", provider.OpenAI, builtIn[provider.OpenAI], official},
		{"openai over Chat Completions", provider.OpenAI, provider.Info{Name: "OpenAI", WireAPI: "chat"}, official},
		{"azure by its address", "az", provider.Info{Name: "Ours", BaseURL: "https://shop.openai.azure.com/openai/v1"}, official},
		{"ollama", provider.Ollama, builtIn[provider.Ollama], dialect.WebSearches | dialect.Efforts | dialect.ToolLists | dialect.DeveloperRole},
		{"ollama, says more", provider.Ollama, own(builtIn[provider.Ollama], "web_searches", "custom_tools"), dialect.WebSearches | dialect.CustomTools},
		{"ollama over Chat Completions", provider.Ollama, provider.Info{Name: "Ollama", WireAPI: "chat"}, 0}, // model.ChatCompletions says the rest
		{"lmstudio", provider.LMStudio, builtIn[provider.LMStudio], 0},
		{"own", "gw", provider.Info{Name: "Gateway", BaseURL: "https://gw.test/v1"}, 0},
		{"own, over Chat Completions", "gw", provider.Info{Name: "Gateway", WireAPI: "chat"}, 0},
		{"own, says so", "gw", own(provider.Info{Name: "Gateway", WireAPI: "chat"}, "call_ids_over_9"), dialect.CallIDsOver9},
	} {
		if got := tc.p.NotRead(tc.id); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	all := builtIn[provider.OpenAI]
	all.Capabilities.CannotRead = []string{}
	if got := all.NotRead(provider.OpenAI); got != 0 {
		t.Errorf("an empty list: %q", got)
	}
}

// TestCannotReadNames: the names the config takes are dialect's, all of them.
func TestCannotReadNames(t *testing.T) {
	f, _ := reflect.TypeFor[provider.Capabilities]().FieldByName("CannotRead")
	names := strings.Split(f.Tag.Get("enum"), ",")
	if all, ok := dialect.Named(names); !ok || fmt.Sprint(all) != strings.Join(names, ", ") {
		t.Errorf("the config takes %q, dialect knows %q", names, all)
	}
	for k := dialect.Set(1); k.String() != ""; k <<= 1 {
		if !slices.Contains(names, k.String()) {
			t.Errorf("the config does not take %s", k)
		}
	}
}
