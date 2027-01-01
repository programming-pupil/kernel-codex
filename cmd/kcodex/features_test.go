package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestFeaturesList: each feature, its stage, and whether it is on, with
// the config's layers: the user's file, a profile, -c, -enable, -disable.
func TestFeaturesList(t *testing.T) {
	for _, tt := range []struct {
		name       string
		user, deep string
		args       []string
		want       string
	}{
		{"defaults", "", "", nil, `api_key_cyber_access_programs   stable             true
async_compaction                under development  true
auto_compaction                 stable             true
cli_daybreak                    stable             true
code_mode                       under development  false
code_mode_only                  under development  false
command_sessions_world_state    under development  true
current_time_reminder           under development  false
deferred_tool_world_state       stable             true
fitted_outputs                  stable             false
idle_compaction                 under development  false
image_generation                stable             false
incremental_exec_tools          under development  true
incremental_tools               stable             true
instant_interrupt               under development  true
local_thread_store_compression  under development  false
read_only_commands              stable             true
saved_outputs                   stable             true
shell_snapshot                  stable             true
shortened_outputs               stable             true
sleep_tool                      stable             true
terminal_screens                stable             true
token_budget                    under development  false
ui_plugins                      experimental       false
unbounded_connection_retries    stable             true
unified_exec_tty                stable             true
untrusted_as_tool_output        stable             true
view_image                      stable             true
washed_outputs                  stable             true
`},
		{"files", "[features]\nunbounded_connection_retries = false\n", "features.instant_interrupt = false\n",
			[]string{"-p", "deep"}, `api_key_cyber_access_programs   stable             true
async_compaction                under development  true
auto_compaction                 stable             true
cli_daybreak                    stable             true
code_mode                       under development  false
code_mode_only                  under development  false
command_sessions_world_state    under development  true
current_time_reminder           under development  false
deferred_tool_world_state       stable             true
fitted_outputs                  stable             false
idle_compaction                 under development  false
image_generation                stable             false
incremental_exec_tools          under development  true
incremental_tools               stable             true
instant_interrupt               under development  false
local_thread_store_compression  under development  false
read_only_commands              stable             true
saved_outputs                   stable             true
shell_snapshot                  stable             true
shortened_outputs               stable             true
sleep_tool                      stable             true
terminal_screens                stable             true
token_budget                    under development  false
ui_plugins                      experimental       false
unbounded_connection_retries    stable             false
unified_exec_tty                stable             true
untrusted_as_tool_output        stable             true
view_image                      stable             true
washed_outputs                  stable             true
`},
		{"flags", "[features]\ninstant_interrupt = false\n", "",
			[]string{"-enable", "instant_interrupt", "-c", "features.unbounded_connection_retries=false"},
			`api_key_cyber_access_programs   stable             true
async_compaction                under development  true
auto_compaction                 stable             true
cli_daybreak                    stable             true
code_mode                       under development  false
code_mode_only                  under development  false
command_sessions_world_state    under development  true
current_time_reminder           under development  false
deferred_tool_world_state       stable             true
fitted_outputs                  stable             false
idle_compaction                 under development  false
image_generation                stable             false
incremental_exec_tools          under development  true
incremental_tools               stable             true
instant_interrupt               under development  true
local_thread_store_compression  under development  false
read_only_commands              stable             true
saved_outputs                   stable             true
shell_snapshot                  stable             true
shortened_outputs               stable             true
sleep_tool                      stable             true
terminal_screens                stable             true
token_budget                    under development  false
ui_plugins                      experimental       false
unbounded_connection_retries    stable             false
unified_exec_tty                stable             true
untrusted_as_tool_output        stable             true
view_image                      stable             true
washed_outputs                  stable             true
`},
		{"last wins", "", "", []string{"-disable", "instant_interrupt", "-enable", "instant_interrupt"}, `api_key_cyber_access_programs   stable             true
async_compaction                under development  true
auto_compaction                 stable             true
cli_daybreak                    stable             true
code_mode                       under development  false
code_mode_only                  under development  false
command_sessions_world_state    under development  true
current_time_reminder           under development  false
deferred_tool_world_state       stable             true
fitted_outputs                  stable             false
idle_compaction                 under development  false
image_generation                stable             false
incremental_exec_tools          under development  true
incremental_tools               stable             true
instant_interrupt               under development  true
local_thread_store_compression  under development  false
read_only_commands              stable             true
saved_outputs                   stable             true
shell_snapshot                  stable             true
shortened_outputs               stable             true
sleep_tool                      stable             true
terminal_screens                stable             true
token_budget                    under development  false
ui_plugins                      experimental       false
unbounded_connection_retries    stable             true
unified_exec_tty                stable             true
untrusted_as_tool_output        stable             true
view_image                      stable             true
washed_outputs                  stable             true
`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			profileHome(t, tt.user, tt.deep)
			workDir(t)
			var stdout, stderr bytes.Buffer
			if code := run(append([]string{"features", "list"}, tt.args...), &stdout, &stderr); code != 0 {
				t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
			}
			if got := stdout.String(); got != tt.want {
				t.Errorf("stdout =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// TestFeatureFlagUnknown: -enable and -disable take the name of a feature
// kcodex has, or it is a usage error, before any request.
func TestFeatureFlagUnknown(t *testing.T) {
	configHome(t, "", "")
	m := modeltest.New(t)
	useModel(t, m)
	workDir(t)
	for _, flag := range []string{"-enable", "-disable"} {
		code, _, stderr := execIn(t, flag, "fast_mode")
		if code != 2 {
			t.Errorf("%s: exit code = %d, want 2", flag, code)
		}
		if want := `invalid value "fast_mode" for flag ` + flag + `: unknown feature flag: fast_mode`; !strings.Contains(stderr, want) {
			t.Errorf("stderr is missing %q:\n%s", want, stderr)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"features"}, &stdout, &stderr); code != 2 || !strings.HasPrefix(stderr.String(), "Usage: kcodex features list") {
		t.Errorf("kcodex features: exit code %d, stderr %s", code, stderr.String())
	}
	if n := len(m.Prompts()); n != 0 {
		t.Errorf("%d requests, want none", n)
	}
}

// TestExecUnderDevelopment: exec warns when the config turns on a feature
// under development, not when it is on by default, and not once the user
// says to keep still.
func TestExecUnderDevelopment(t *testing.T) {
	const warning = "kcodex: warning: under-development features enabled: instant_interrupt."
	for _, tt := range []struct {
		name string
		user string
		args []string
		warn bool
	}{
		{"default", "", nil, false},
		{"in the file", "[features]\ninstant_interrupt = true\n", nil, true},
		{"-enable", "", []string{"-enable", "instant_interrupt"}, true},
		{"suppressed", "suppress_unstable_features_warning = true\n", []string{"-enable", "instant_interrupt"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			configHome(t, tt.user, "")
			useModel(t, modeltest.New(t, modeltest.Answer("好。")))
			workDir(t)
			code, _, stderr := execIn(t, tt.args...)
			if code != 0 {
				t.Fatalf("exit code = %d, stderr: %s", code, stderr)
			}
			if got := strings.Contains(stderr, warning); got != tt.warn {
				t.Errorf("warned: %t, want %t; stderr:\n%s", got, tt.warn, stderr)
			}
		})
	}
}

// TestExecAgentConfig: what exec hands the facade comes from the config:
// the features in force, and [responses] process_mode. A key in
// [features] that is no feature's is left out, with a warning.
func TestExecAgentConfig(t *testing.T) {
	configHome(t, "[features]\nunbounded_connection_retries = false\nfast_mode = true\n"+
		"[responses]\nprocess_mode = \"after_complete_response\"\n", "")
	workDir(t)
	var c configFlags
	if err := (featureFlag{&c.overrides, false}).Set("instant_interrupt"); err != nil { // -disable
		t.Fatal(err)
	}
	var warnings strings.Builder
	_, vals, err := loadConfig(c, &warnings)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(warnings.String(), "`features.fast_mode` is ignored.") {
		t.Errorf("no warning for features.fast_mode:\n%s", warnings.String())
	}
	ac := agentConfig(vals)
	if ac.ProcessMode != "after_complete_response" || len(ac.Features) != 2 ||
		ac.Features["instant_interrupt"] || ac.Features["unbounded_connection_retries"] {
		t.Errorf("ProcessMode %q, Features %v", ac.ProcessMode, ac.Features)
	}
	if ac.ModelName != "gpt-6-luna" || ac.Effort != "" { // the model's effort (Lesson 24)
		t.Errorf("ModelName %q, Effort %q: want the defaults", ac.ModelName, ac.Effort)
	}
}
