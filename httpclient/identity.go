package httpclient

import (
	"net/http"
	"runtime"
	"strings"
)

// Lesson 30: every request kcodex sends says who sends it, in two
// headers. originator names the program; User-Agent adds its version,
// the system and the terminal. A server's logs, a gateway's rules, a
// count of who calls with which version: all read these. Codex sets
// both on its default client, so that every request has them
// (default_headers in login/src/auth/default_client.rs).

// OriginatorHeader is the header that names the program. The name is
// Codex's; its value is "codex_cli_rs", or "codex_exec" for codex exec.
const OriginatorHeader = "originator"

// Identity is who sends the requests of a Factory's clients.
type Identity struct {
	// Originator names the program: "kcodex". Not Codex's: a server
	// reads it to tell Codex's requests from others', and kcodex is not
	// Codex.
	Originator string
	// UserAgent is the User-Agent header, as UserAgent makes it.
	UserAgent string
}

// UserAgent is the User-Agent of program originator at version, run on
// this system from the terminal env says, as Codex writes its own
// (get_codex_user_agent):
//
//	kcodex/0.1.0 (macOS 26.5; arm64) iTerm.app/3.5.0
//
// The terminal is TERM_PROGRAM, with TERM_PROGRAM_VERSION if set; else
// TERM; else "unknown". Its characters other than letters, digits and
// "-_./" become "_", as in Codex (terminal-detection): it comes from the
// environment, and a header may not hold just anything. The whole is
// made printable ASCII the same way, for originator and version too.
func UserAgent(originator, version string, env LookupEnv) string {
	ua := originator + "/" + version + " (" + system() + "; " + runtime.GOARCH + ") " + terminal(env)
	return strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return '_'
		}
		return r
	}, ua)
}

// terminal is the terminal's part of the User-Agent.
func terminal(env LookupEnv) string {
	get := func(name string) string {
		if env == nil {
			return ""
		}
		v, _ := env(name)
		return strings.TrimSpace(v)
	}
	t := get("TERM_PROGRAM")
	if t != "" {
		if v := get("TERM_PROGRAM_VERSION"); v != "" {
			t += "/" + v
		}
	} else if t = get("TERM"); t == "" {
		t = "unknown"
	}
	return strings.Map(func(r rune) rune {
		if r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./", r)) {
			return r
		}
		return '_'
	}, t)
}

// system is the system's name and version: "macOS 26.5", "Linux
// 6.8.0-45-generic". Where kcodex cannot tell the version, the name
// alone, as Go calls it.
func system() string {
	name, version := osName(), osVersion()
	if version == "" {
		return name
	}
	return name + " " + version
}

// identified is a RoundTripper that puts id's headers on each request
// that has none of its own: a provider's User-Agent, say, stays.
type identified struct {
	rt interface {
		http.RoundTripper
		CloseIdleConnections()
	}
	id Identity
}

func (t identified) RoundTrip(r *http.Request) (*http.Response, error) {
	var add [][2]string
	if t.id.Originator != "" && r.Header.Get(OriginatorHeader) == "" {
		add = append(add, [2]string{OriginatorHeader, t.id.Originator})
	}
	if t.id.UserAgent != "" && r.Header.Get("User-Agent") == "" {
		add = append(add, [2]string{"User-Agent", t.id.UserAgent})
	}
	if len(add) > 0 {
		r = r.Clone(r.Context()) // a RoundTripper may not change the request it is given
		for _, h := range add {
			r.Header.Set(h[0], h[1])
		}
	}
	return t.rt.RoundTrip(r)
}

// CloseIdleConnections lets http.Client's close the Transport's.
func (t identified) CloseIdleConnections() { t.rt.CloseIdleConnections() }
