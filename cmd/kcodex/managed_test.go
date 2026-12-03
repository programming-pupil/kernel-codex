package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// managedFile writes the admin's managed_config.toml, next to the system
// file of configHome.
func managedFile(t *testing.T, text string) string {
	t.Helper()
	file := filepath.Join(filepath.Dir(systemConfigFile), "managed_config.toml")
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

// TestExecTrustManaged: the admin's managed file marks the project as
// untrusted: -trust cannot record it, and says who decided.
func TestExecTrustManaged(t *testing.T) {
	configHome(t, "", "")
	root := project(t, "model = \"gpt-6.2-sol\"\n")
	file := managedFile(t, "[projects.\""+root+"\"]\ntrust_level = \"untrusted\"\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-trust", "说好"}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit code = %d, want 1; stderr: %s", code, stderr.String())
	}
	if want := root + " is marked as untrusted by managed " + file + ": only an admin can change that"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr is missing %q:\n%s", want, stderr.String())
	}
}

// TestDebugConfigManaged: debug config lists the managed layer last, above
// the flags, and says which layer decided the trust: here the managed one,
// which trusts the project, so its layer is used.
func TestDebugConfigManaged(t *testing.T) {
	configHome(t, "", "")
	root := project(t, "")
	file := managedFile(t, "model = \"gpt-6-mini\"\n[projects.\""+root+"\"]\ntrust_level = \"trusted\"\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "config", "-c", "model=\"gpt-6.2-sol\""}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	for _, want := range []string{
		"trust: trusted, by projects.\"" + root + "\".trust_level (managed " + file + ")\n",
		"  5. flags\n       model = \"gpt-6.2-sol\"\n  6. managed  " + file + "\n",
		"  model = \"gpt-6-mini\"  ",
		"# 6 managed\n",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout is missing %q:\n%s", want, stdout.String())
		}
	}
}
