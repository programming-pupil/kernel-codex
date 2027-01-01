package config

import (
	"strings"
	"testing"
)

// TestAllowedApprovalPolicies: an admin's list keeps the user to it, and says so
// to one who set another; the default gives way without a word. Lesson 110.
func TestAllowedApprovalPolicies(t *testing.T) {
	for _, tt := range []struct{ name, user, required, want, warning string }{
		{"no list", `approval_policy = "never"`, ``, "never", ""},
		{"allowed", `approval_policy = "never"`, `allowed_approval_policies = ["on-request", "never"]`, "never", ""},
		{"not set, and the default is allowed", ``, `allowed_approval_policies = ["never", "on-request"]`, "", ""},
		{"not set, and the default is not allowed", ``, `allowed_approval_policies = ["never"]`, "never", ""},
		{"gives way", `approval_policy = "on-request"`, `allowed_approval_policies = ["never"]`, "never",
			`is not allowed by allowed_approval_policies = ["never"] (requirements, `},
		{"to the first", `approval_policy = "never"`, `allowed_approval_policies = ["untrusted", "on-request"]`, "untrusted", `approval_policy = "never" (`},
	} {
		s, err := Load(adminHome(t, tt.user+"\n", tt.required+"\n"))
		if err != nil {
			t.Fatal(err)
		}
		v, warnings, err := s.Enforce()
		if err != nil {
			t.Fatal(err)
		}
		if v.ApprovalPolicy != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, v.ApprovalPolicy, tt.want)
		}
		text := strings.Join(warnings, "\n")
		if (text == "") != (tt.warning == "") || !strings.Contains(text, tt.warning) || text != "" && !strings.HasSuffix(text, `Using "`+tt.want+`".`) {
			t.Errorf("%s: warnings %q", tt.name, text)
		}
		replaced, err := s.Replaced()
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := replaced["approval_policy"]; ok != (tt.want != "" && !strings.Contains(tt.user, `"`+tt.want+`"`)) || ok && got != tt.want {
			t.Errorf("%s: Replaced %v", tt.name, replaced)
		}
	}
	for required, want := range map[string]string{
		`allowed_approval_policies = []`:         "it must name a policy at least",
		`allowed_approval_policies = ["always"]`: `there is no policy "always"`,
	} {
		s, err := Load(adminHome(t, "", required+"\n"))
		if err == nil {
			_, _, err = s.Enforce()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", required, err)
		}
	}
}

// TestApprovalPolicyValues: there is no value that has everything run, and
// nobody asked: -yolo is a flag, and no file says it.
func TestApprovalPolicyValues(t *testing.T) {
	for _, v := range []string{"yolo", "off", "on-failure"} {
		s, err := Load(adminHome(t, "approval_policy = \""+v+"\"\n", ""))
		if err == nil {
			_, err = s.Values()
		}
		if err == nil || !strings.Contains(err.Error(), "approval_policy") {
			t.Errorf("%q: %v", v, err)
		}
	}
}
