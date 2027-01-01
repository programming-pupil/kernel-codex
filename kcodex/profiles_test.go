package kcodex_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// TestPermissionsGoOn: a fork of a session that is open goes by what it goes by; who opens a closed one is told by
// what name it went, and says what it is to go by; a turn is never run by less than was asked for. Lesson 119.
func TestPermissionsGoOn(t *testing.T) {
	st, err := threadstore.NewLocal(t.TempDir(), threadstore.LocalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	narrow := &kcodex.Permissions{Profile: access.Profile{Name: "narrow", Files: []access.Line{{At: access.Root, Mode: access.Read}}}}
	m := modeltest.New(t, modeltest.Answer("一"), modeltest.Answer("二"), modeltest.Answer("三"))
	agent, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Store: st, Cwd: t.TempDir(), Permissions: &kcodex.Permissions{Profile: kcodex.Workspace()},
		PermissionsFor: func(name string) (*kcodex.Permissions, error) {
			if name == "narrow" {
				return narrow, nil
			}
			return nil, fmt.Errorf("no permissions %s", name)
		}})
	if err != nil {
		t.Fatal(err)
	}
	s := agent.Start(t.Context())
	defer func() { _ = s.Close() }()
	name, none := "narrow", "none"
	if _, err := s.RunWith(t.Context(), "一", kcodex.SettingsUpdate{Permissions: &none}, nil); !errors.Is(err, kcodex.ErrSettings) || !strings.Contains(err.Error(), "no permissions none") {
		t.Errorf("none of that name: %v", err)
	}
	if _, err := s.RunWith(t.Context(), "一", kcodex.SettingsUpdate{Permissions: &name}, nil); err != nil {
		t.Fatal(err)
	}
	f, err := agent.Fork(t.Context(), s.ID(), kcodex.ForkParams{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Run(t.Context(), "二", nil); err != nil || f.Settings().Permissions != "narrow" {
		t.Errorf("the fork goes by %s: %v", f.Settings().Permissions, err)
	}
	_ = f.Close()
	saved, err := st.Load(f.ID())
	if err != nil {
		t.Fatal(err)
	}
	if got := kcodex.SavedPermissions(saved); got != "narrow" {
		t.Errorf("it went by %q", got)
	}
	again, err := agent.Resume(t.Context(), saved)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = again.Close() }()
	if got := again.Settings().Permissions; got != access.Writes { // the program's
		t.Errorf("opened again, it goes by %q", got)
	}
	if _, err := again.Run(t.Context(), "三", nil); err != nil {
		t.Error(err)
	}
}
