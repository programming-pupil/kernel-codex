package tools

import (
	"bytes"
	"context"
	_ "embed" // the tool's description and schema
	"encoding/json"
	"errors"
	"net"
	"regexp"
	"slices"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// Lesson 64: a tool that searches the web, run by kcodex. Lesson 63's
// web_search is the server's, and a model asked over Responses Lite does
// not have it. Such a model has been taught another, called the usual
// way: web.run, whose results come back as any tool's do.

// The name of web.run, in two: the namespace, and the function in it.
const (
	WebNamespace = "web"
	WebRunName   = "run"
)

// IsWebRun says whether the tool called name, in namespace, is web.run.
func IsWebRun(namespace, name string) bool { return namespace == WebNamespace && name == WebRunName }

// WebRun is web.run: one tool for everything there is to do on the web,
// each thing a field of its arguments (codexapi.SearchCommands), several
// in one call if need be. It asks the turn for it (Turn.Search), which
// knows the session, the server and what the user allows. It only reads,
// so its calls may run alongside others, as in Codex.
//
// Codex's is an extension (ext/web-search/src/tool.rs).
func WebRun() Tool {
	run := New(webRunSpec, func(ctx context.Context, c codexapi.SearchCommands) (string, error) {
		if c.Empty() {
			// The description says to send an empty query after a call made
			// by mistake: answered here, for nothing. Codex sends it.
			return "Nothing was asked for, so nothing was looked up.", nil
		}
		search := TurnOf(ctx).Search
		if search == nil {
			return "", errors.New("there is no web search in this session")
		}
		return search(ctx, c)
	})
	return Namespaced(WebNamespace, "Tools in the web namespace.", Parallel(webRun{run}))[0]
}

// webRun says which calls of web.run somebody has to agree to: those that have a page
// fetched at an address the model made up. All the rest asks the server that has the
// conversation anyway, and nobody else. Codex asks about none (ext/web-search/src/tool.rs).
// Lesson 114.
type webRun struct{ Tool }

func (t webRun) Unwrap() Tool { return t.Tool }

func (webRun) Approval(_ context.Context, call Call) approval.Request {
	var c codexapi.SearchCommands
	r := approval.Request{Need: approval.Free}
	if call.Turn.MadeUp == nil || decodeArguments(call.Arguments, &c) != nil {
		return r
	}
	var sites []string
	for _, a := range call.Turn.MadeUp(c) {
		if noAddress.MatchString(a) {
			continue // the server will tell the model
		}
		site, who := websearch.Site(a), "a site that kcodex cannot make out"
		if siteName.MatchString(site) || net.ParseIP(site) != nil {
			who = site
		} else {
			site = ""
		}
		r.Need, sites = approval.Must, append(sites, site)
		r.Parts = append(r.Parts, readonly.Part{Text: a, Why: who + " gets to read this address, and the model made it up"})
	}
	if r.Need == approval.Must {
		slices.Sort(sites)
		sites = slices.Compact(sites)
		if r.Once = len(sites) > 1 || sites[0] == ""; !r.Once {
			r.Same = "pages of " + sites[0]
		}
		r.Else = "An address that the user gave, or that a search found, is opened without one."
	}
	return r
}

var (
	// noAddress is what cannot be the address of anything, however it is read: "turn0", say.
	// It goes by what is known to be harmless. What the server makes of http://134744072/,
	// of //evil.test or of a dot that is no dot, is not known here, so those are asked about.
	noAddress = regexp.MustCompile(`^[A-Za-z0-9_-]*$`)
	// siteName is the name of a site as anybody would write it, and read it in a question.
	siteName = regexp.MustCompile(`^(?:[a-z0-9_-]+\.)+[a-z][a-z0-9-]*$`)
)

// The description and the schema are Codex's, unchanged: see
// codex/README.md. They are not kcodex's to word: some models keep the
// name web.run for the tool they know, and the API was reported to refuse
// every request that declares another by that name ("Function 'web.run' is
// reserved for use by this model and must match the configured schema",
// Codex issues 59782 and 67627). For the same reason the schema is not cut
// to Lesson 48's budget: Codex sends it whole too.
var (
	//go:embed codex/web_run_description.md
	webRunDescription string
	//go:embed codex/web_run_schema.json
	webRunSchema []byte

	webRunSpec = codexapi.Tool{
		Type: "function", Name: WebRunName, Strict: false,
		Description: webRunDescription, Parameters: oneLine(webRunSchema),
	}
)

// oneLine is a schema without the blanks a person reads it with: a request
// pays for them.
func oneLine(schema []byte) json.RawMessage {
	var b bytes.Buffer
	if err := json.Compact(&b, schema); err != nil {
		panic("tools: web_run_schema.json: " + err.Error())
	}
	return b.Bytes()
}
