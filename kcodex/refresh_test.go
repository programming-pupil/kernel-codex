package kcodex

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// table is a load that reads t.
func table(t map[string]bool) func() (map[string]bool, error) {
	return func() (map[string]bool, error) { return maps.Clone(t), nil }
}

// TestRefresh: the features read are in force; what is no feature's
// stays as the session started; the retries keep to Config.MaxRetries.
func TestRefresh(t *testing.T) {
	a, err := New(Config{Model: modeltest.New(t), ModelName: "gpt-6-luna", Effort: "high", Instructions: "简短。"})
	if err != nil {
		t.Fatal(err)
	}
	s := start(t, a)
	if err := s.Refresh(table(map[string]bool{"instant_interrupt": false, "unbounded_connection_retries": false})); err != nil {
		t.Fatal(err)
	}
	c := s.s.Config()
	if c.InstantInterrupt || c.Engine.Retry.Offline != nil || c.Engine.Retry.Max != DefaultMaxRetries {
		t.Errorf("InstantInterrupt %t, Offline set %t, Max %d", c.InstantInterrupt, c.Engine.Retry.Offline != nil, c.Engine.Retry.Max)
	}
	if c.Engine.ModelName != "gpt-6-luna" || c.Engine.Reasoning.Effort != "high" || c.Instructions != "简短。" || len(c.Engine.Tools) != 0 {
		t.Errorf("what is no feature's changed: %+v", c)
	}
	// An empty table: each feature at its default again.
	if err := s.Refresh(table(nil)); err != nil {
		t.Fatal(err)
	}
	if c := s.s.Config(); !c.InstantInterrupt || c.Engine.Retry.Offline == nil {
		t.Errorf("the defaults: InstantInterrupt %t, Offline set %t", c.InstantInterrupt, c.Engine.Retry.Offline != nil)
	}

	never, err := New(Config{Model: modeltest.New(t), ModelName: "m", MaxRetries: -1})
	if err != nil {
		t.Fatal(err)
	}
	s = start(t, never)
	if err := s.Refresh(table(map[string]bool{"unbounded_connection_retries": true})); err != nil {
		t.Fatal(err)
	}
	if r := s.s.Config().Engine.Retry; r.Max != 0 || r.Offline != nil {
		t.Errorf("MaxRetries -1: the retries are %+v, want none", r)
	}
}

// TestRefreshKeeps: a load that fails, or reads a key that is no feature's,
// leaves the config in force as it was.
func TestRefreshKeeps(t *testing.T) {
	a, err := New(Config{Model: modeltest.New(t), ModelName: "m"})
	if err != nil {
		t.Fatal(err)
	}
	s := start(t, a)
	before := s.s.Config()
	broken := errors.New("config.toml:3:9: expected a value")
	for _, c := range []struct {
		load func() (map[string]bool, error)
		want string
	}{
		{func() (map[string]bool, error) { return nil, broken }, "kcodex: the features stay as they were: config.toml:3:9"},
		{table(map[string]bool{"instant_interrupts": false}), `no feature is called "instant_interrupts"`},
	} {
		if err := s.Refresh(c.load); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("err = %v, want %q", err, c.want)
		}
		if s.s.Config() != before {
			t.Error("the config in force changed")
		}
	}
}

// TestRefreshRaced: two settings changed one right after the other. A
// wrote unbounded_connection_retries = false, and read the file; before
// A puts what it read in force, B writes instant_interrupt = false, reads
// the file, both lines, and puts it in force. A's is stale: it reads the
// file again, and the session has both. Had A put its own in force, B's
// line, in the file, would not be in force.
func TestRefreshRaced(t *testing.T) {
	a, err := New(Config{Model: modeltest.New(t), ModelName: "m"})
	if err != nil {
		t.Fatal(err)
	}
	s := start(t, a)
	file := map[string]bool{"unbounded_connection_retries": false} // A wrote it
	reads := 0
	loadA := func() (map[string]bool, error) {
		reads++
		read := maps.Clone(file)
		if reads == 1 { // B, while A reads
			file["instant_interrupt"] = false
			if err := s.Refresh(table(file)); err != nil {
				t.Fatal(err)
			}
		}
		return read, nil
	}
	if err := s.Refresh(loadA); err != nil {
		t.Fatal(err)
	}
	if c := s.s.Config(); c.InstantInterrupt || c.Engine.Retry.Offline != nil || reads != 2 {
		t.Errorf("InstantInterrupt %t, Offline set %t, after %d reads; want both off, after 2",
			c.InstantInterrupt, c.Engine.Retry.Offline != nil, reads)
	}
}

// TestRefreshGivesUp: another config is put in force every time Refresh
// reads: after RefreshAttempts, it gives up, and says so.
func TestRefreshGivesUp(t *testing.T) {
	a, err := New(Config{Model: modeltest.New(t), ModelName: "m"})
	if err != nil {
		t.Fatal(err)
	}
	s := start(t, a)
	reads := 0
	err = s.Refresh(func() (map[string]bool, error) {
		reads++
		if err := s.Refresh(table(map[string]bool{"instant_interrupt": reads%2 == 0})); err != nil {
			t.Fatal(err)
		}
		return nil, nil
	})
	if !errors.Is(err, ErrConfigChanging) || reads != RefreshAttempts {
		t.Errorf("err = %v after %d reads", err, reads)
	}
}

// TestRefreshFromFile: what a program does once the user turns a feature
// off in its settings: write it to the config file, then have each
// session read the file again. A file the user broke meanwhile, by hand,
// keeps the flags in force as they were.
func TestRefreshFromFile(t *testing.T) {
	home := t.TempDir()
	o := config.Options{Home: home, SystemFile: filepath.Join(home, "no-system.toml")}
	load := func() (map[string]bool, error) {
		stack, err := config.Load(o)
		if err != nil {
			return nil, err
		}
		v, _, err := stack.Enforce()
		return v.Features, err
	}
	a, err := New(Config{Model: modeltest.New(t), ModelName: "m"})
	if err != nil {
		t.Fatal(err)
	}
	s := start(t, a)

	stack, err := config.Load(o)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stack.Write("", config.Edit{Path: []string{"features", "instant_interrupt"}, Value: false}); err != nil {
		t.Fatal(err)
	}
	if err := s.Refresh(load); err != nil {
		t.Fatal(err)
	}
	if s.s.Config().InstantInterrupt {
		t.Error("instant_interrupt is still on")
	}

	file := filepath.Join(home, config.FileName)
	if err := os.WriteFile(file, []byte("[features]\ninstant_interrupt = tru\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := s.s.Config()
	if err := s.Refresh(load); err == nil || !strings.Contains(err.Error(), file+":2:") {
		t.Errorf("err = %v", err)
	}
	if s.s.Config() != before {
		t.Error("the config in force changed")
	}
}
