package kcodex

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/session"
)

// TestAccessProgramConfig: the facade's access programs, checked as New
// takes them, and what the features make of them, again on Refresh.
// Lesson 37.
func TestAccessProgramConfig(t *testing.T) {
	for _, cfg := range []Config{
		{AccessProgram: "daybreak_green"},
		{RequiredAccessPrograms: []string{"daybreak_blue", ""}},
	} {
		cfg.Model, cfg.ModelName = modeltest.New(t), "gpt-6-luna"
		if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "want one of standard, daybreak_blue, daybreak_red") {
			t.Errorf("%+v: %v", cfg, err)
		}
	}

	a, err := New(Config{Model: modeltest.New(t), ModelName: "gpt-6-luna", AccessProgram: "daybreak_blue", Daybreak: true,
		RequiredAccessPrograms: []string{"daybreak_blue"}})
	if err != nil {
		t.Fatal(err)
	}
	s := start(t, a)
	want := session.AccessPrograms{Program: "daybreak_blue", Auto: true, Daybreak: true, Provider: session.ProgramsEnabled}
	if got := s.s.Config().Access; got.Program != want.Program || got.Auto != want.Auto || got.Daybreak != want.Daybreak ||
		got.Provider != want.Provider || len(got.Required) != 1 {
		t.Errorf("Access %+v", got)
	}
	if err := s.Refresh(table(map[string]bool{"cli_daybreak": false, "api_key_cyber_access_programs": false})); err != nil {
		t.Fatal(err)
	}
	if got := s.s.Config().Access; got.Auto || got.Provider != session.ProgramsDisabled || got.Program != "daybreak_blue" {
		t.Errorf("features off: Access %+v", got)
	}

	a, err = New(Config{Model: modeltest.New(t), ModelName: "gpt-6-luna", NoAccessPrograms: true})
	if err != nil {
		t.Fatal(err)
	}
	s = start(t, a)
	if err := s.Refresh(table(nil)); err != nil {
		t.Fatal(err)
	}
	if got := s.s.Config().Access; got.Provider != session.ProgramsUnsupported {
		t.Errorf("NoAccessPrograms: Access %+v", got)
	}
}
