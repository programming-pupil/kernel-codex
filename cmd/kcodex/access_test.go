package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecAccessProgramStop: the server stops the reply, inside the
// stream, for the access program, or by the workspace's hook, with no
// message. exec sends one request, not six, and says Codex's words.
// Lesson 37.
func TestExecAccessProgramStop(t *testing.T) {
	for code, words := range map[string]string{
		"access_program_not_enabled": "The requested access program is not enabled.",
		"unsupported_access_program": "The requested access program cannot be used with this model.",
		"inference_hook_denied":      "Your workspace inference hook blocked this request.",
	} {
		t.Run(code, func(t *testing.T) {
			stopped := modeltest.Reply{
				Events: []codexapi.Event{codexapi.Created{ResponseID: "resp_1"}},
				End:    &codexapi.StreamError{Event: "response.failed", Code: code},
			}
			api := apitest.New(t, stopped)
			status, stdout, stderr := execTo(t, strings.Replace(plainProvider, "%s", api.URL(), 1), nil)
			if status == 0 || stdout != "" {
				t.Fatalf("exit %d, stdout %q, stderr: %s", status, stdout, stderr)
			}
			if n := len(api.Requests()); n != 1 {
				t.Errorf("%d requests, want 1:\n%s", n, stderr)
			}
			if !strings.Contains(stderr, code+": "+words) {
				t.Errorf("stderr:\n%s", stderr)
			}
		})
	}
}

// offeringCatalog is corpCatalog, corp-coder offering programs.
func offeringCatalog(programs string) string {
	return strings.Replace(corpCatalog, `"context_window": 64000}`,
		`"context_window": 64000, "available_access_programs": {"cyber": [`+programs+`]}}`, 1)
}

// TestExecAccessProgram: which access program exec's request carries, by
// the flag, the saved choice and the model's entry in the catalog the
// gateway lists, which takes them if its capabilities say so. A turn
// that cannot ask as it should sends nothing, and exec fails with Codex's
// words. Lesson 37.
func TestExecAccessProgram(t *testing.T) {
	const takes = "\n[model_providers.corp.capabilities]\ncyber_access_programs = true\n"
	both := `"standard", "daybreak_blue"`
	for _, tc := range []struct {
		name     string
		offers   string
		config   string // put before corpConfig's tables
		provider string // put after them
		args     []string
		want     string // the program the request carries
		wantErr  string // "": exec succeeds
	}{
		{"Daybreak on: Blue", both, "daybreak = true\n", takes, nil, "daybreak_blue", ""},
		{"Daybreak off: standard", both, "", takes, nil, "standard", ""},
		{"Daybreak on: Red only", `"daybreak_red"`, "daybreak = true\n", takes, nil, "daybreak_red", ""},
		{"Daybreak on: none the model takes", `"standard"`, "daybreak = true\n", takes, nil, "",
			"Daybreak is unavailable for model corp-coder; turn it off or choose a compatible model"},
		{"Daybreak on: the entry lists none", "", "daybreak = true\n", takes, nil, "", ""},
		{"Daybreak on: the provider takes none", both, "daybreak = true\n", "", nil, "",
			"Daybreak requires a model provider with Cyber access program support"},
		{"Daybreak off: the provider takes none", both, "", "", nil, "", ""},
		{"by name, before Daybreak", both, "daybreak = true\n", takes, []string{"-cyber-access-program", "daybreak_red"}, "daybreak_red", ""},
		{"by name, the provider takes none", both, "", "", []string{"-cyber-access-program", "daybreak_blue"}, "", ""},
		{"by name, the key may not", both, "", takes + "\n[features]\napi_key_cyber_access_programs = false\n",
			[]string{"-cyber-access-program", "standard"}, "", "Cyber access programs are disabled for this API-key session."},
		{"cli_daybreak off", both, "daybreak = true\n", takes + "\n[features]\ncli_daybreak = false\n", nil, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var replies []modeltest.Reply // none for a turn that sends nothing
			if tc.wantErr == "" {
				replies = append(replies, modeltest.Answer("好。"))
			}
			api := apitest.New(t, replies...)
			api.ServeModels("/corp/models", func(int) apitest.ModelsReply {
				return apitest.ModelsReply{Catalog: []byte(offeringCatalog(tc.offers))}
			})
			configHome(t, tc.config+corpConfig(api)+tc.provider, "")
			workDir(t)
			var stdout, stderr bytes.Buffer
			code := run(append(append([]string{"exec"}, tc.args...), "说好"), &stdout, &stderr)
			var sent []apitest.Request
			for _, r := range api.Requests() {
				if r.Path != "/corp/models" {
					sent = append(sent, r)
				}
			}
			if tc.wantErr != "" {
				if code != 1 || len(sent) != 0 || !strings.Contains(stderr.String(), tc.wantErr) {
					t.Fatalf("exit %d, %d requests, stderr:\n%s", code, len(sent), &stderr)
				}
				return
			}
			if code != 0 || len(sent) != 1 || sent[0].AccessProgram != tc.want {
				t.Fatalf("exit %d, %d requests %+v, stderr:\n%s", code, len(sent), sent, &stderr)
			}
		})
	}
}

// TestExecAccessProgramUsage: a program exec does not know is a usage
// error; Daybreak on with -oss is an error before anything is sent, in
// Codex's words.
func TestExecAccessProgramUsage(t *testing.T) {
	configHome(t, "", "")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-cyber-access-program", "daybreak_green", "说好"}, &stdout, &stderr); code != 2 ||
		!strings.Contains(stderr.String(), "-cyber-access-program daybreak_green: want one of standard, daybreak_blue, daybreak_red") {
		t.Errorf("exit %d, stderr:\n%s", code, &stderr)
	}
	configHome(t, "daybreak = true\n", "")
	stderr.Reset()
	if code := run([]string{"exec", "-oss", "-local-provider", "ollama", "说好"}, &stdout, &stderr); code != 1 ||
		stderr.String() != "kcodex: Daybreak requires the OpenAI model provider\n" {
		t.Errorf("exit %d, stderr:\n%s", code, &stderr)
	}
}
