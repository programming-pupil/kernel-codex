//go:build darwin || linux

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/pluginhost"
)

// uiPlugin is the config of a plugin in sh, that does DO for each question,
// which is in $ask, and answers with $text.
func uiPlugin(t *testing.T, name, do string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(strings.Replace(`#!/bin/sh
of() { v=${ask#*"\"$1\":"}; echo "${v%%[,\}]*}"; }
echo '{"type":"ready","protocol":1}'
while read -r ask; do
	DO
	echo '{"type":"line","id":'"$(of id)"',"text":"'"$text"'"}'
done
`, "DO", do, 1)), 0o755); err != nil {
		t.Fatal(err)
	}
	return "[ui_plugins." + name + "]\ncommand = '" + path + "'\n"
}

// patientPlugins gives them all the time there is: these tests start real
// programs, on a machine that may have a lot else to do.
func patientPlugins(t *testing.T) {
	t.Helper()
	limits, wait := pluginhost.DefaultLimits, uiPluginWait
	pluginhost.DefaultLimits.Start, pluginhost.DefaultLimits.Answer, uiPluginWait = time.Minute, time.Minute, 2*time.Minute
	t.Cleanup(func() { pluginhost.DefaultLimits, uiPluginWait = limits, wait })
}

// TestExecUIPlugins: a plugin is told of each step, its line is printed, and
// the model hears nothing of it.
func TestExecUIPlugins(t *testing.T) {
	patientPlugins(t)
	configHome(t, uiPlugin(t, "sums", `text="$(of running) $(of requests) $(of input_tokens)+$(of output_tokens) $(of model | tr -d '"')"`), "")
	workDir(t)
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("call_1", "list_dir", `{"path":"."}`)), modeltest.Answer("好了。"))
	useModel(t, m)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-m", "gpt-6-luna", "-enable", "ui_plugins", "看看"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "\nui plugins: sums\n") {
		t.Errorf("the header does not name it:\n%s", stderr.String())
	}
	// What came while it was busy, it was not asked about; the last is there.
	if !strings.Contains(stderr.String(), "\n[sums] false 2 0+0 gpt-6-luna\ncost: ") {
		t.Errorf("stderr:\n%s", stderr.String())
	}
	if stdout.String() != "好了。\n" {
		t.Errorf("stdout: %q", stdout.String())
	}
	if sent := fmt.Sprintf("%+v", m.Prompts()); strings.Contains(sent, "sums") || !strings.Contains(sent, "call_1") {
		t.Error("the model is told of the plugin")
	}
}

// TestExecUIPluginHangs: exec says so, and is not held up for longer than a
// plugin may take.
func TestExecUIPluginHangs(t *testing.T) {
	configHome(t, uiPlugin(t, "hangs", "sleep 60"), "")
	workDir(t)
	useModel(t, modeltest.New(t, modeltest.Answer("好了。")))
	var stdout, stderr bytes.Buffer
	start := time.Now()
	if code := run([]string{"exec", "-enable", "ui_plugins", "看看"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if took := time.Since(start); took > 30*time.Second {
		t.Errorf("it took %v", took)
	}
	if !strings.Contains(stderr.String(), "\n[hangs] plugin: ") || stdout.String() != "好了。\n" {
		t.Errorf("stdout: %q, stderr:\n%s", stdout.String(), stderr.String())
	}
}

// TestSerial: a plugin that is late says so while exec prints what the turn
// cost. No line is lost, and none is cut into by the other's; run with -race.
func TestSerial(t *testing.T) {
	var b bytes.Buffer
	p := &execPrinter{w: &serial{w: &b}}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 50 {
				p.pluginSays(pluginhost.Line{Plugin: "late", Text: "好了"}) // holds p.mu
			}
		})
		wg.Go(func() {
			for range 50 {
				p.interrupted() // does not
			}
		})
	}
	wg.Wait()
	got := map[string]int{}
	for l := range strings.Lines(b.String()) {
		got[l]++
	}
	if len(got) != 2 || got["[late] 好了\n"] != 200 || got["turn interrupted\n"] != 200 {
		t.Errorf("%v", got)
	}
}

// TestExecUIPluginsOff: registered and not turned on, a plugin is not
// started, and that is said. A project cannot register one.
func TestExecUIPluginsOff(t *testing.T) {
	note := filepath.Join(t.TempDir(), "started")
	table := uiPlugin(t, "x", ": >'"+note+"'")
	for name, tc := range map[string]struct {
		user, project, want string
		args                []string
	}{
		"off":        {table, "", "[ui_plugins] is set, but not used: the feature ui_plugins is off", nil},
		"by project": {"", table, "ui_plugins", []string{"-enable", "ui_plugins", "-trust"}},
	} {
		t.Run(name, func(t *testing.T) {
			configHome(t, tc.user, "")
			workDir(t)
			if tc.project != "" {
				if err := os.MkdirAll(".kcodex", 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(".kcodex/config.toml", []byte(tc.project), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			useModel(t, modeltest.New(t, modeltest.Answer("好了。")))
			var stdout, stderr bytes.Buffer
			if code := run(append(append([]string{"exec"}, tc.args...), "看看"), &stdout, &stderr); code != 0 {
				t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), "warning: ") || !strings.Contains(stderr.String(), tc.want) || strings.Contains(stderr.String(), "ui plugins:") {
				t.Errorf("stderr:\n%s", stderr.String())
			}
			if _, err := os.Stat(note); err == nil {
				t.Error("it was started")
			}
		})
	}
}
