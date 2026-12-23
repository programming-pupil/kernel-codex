package kcodex

import (
	"errors"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// The sessions an Agent keeps: listed, searched, named, archived,
// deleted. Lesson 44.

// TestAgentSessions: whatever the store, a session run is listed and
// found by what was said; named, it is listed by its name; archived while
// open, it is closed first; deleted, it is gone.
func TestAgentSessions(t *testing.T) {
	for name, open := range stores {
		t.Run(name, func(t *testing.T) {
			m := modeltest.New(t, modeltest.Answer("登录页的表单发到 /api/session。"), modeltest.Answer("好。"))
			a, err := New(Config{Model: m, ModelName: "gpt-6-luna", Store: open(t)})
			if err != nil {
				t.Fatal(err)
			}
			s := a.Start(t.Context())
			if _, err := s.Run(t.Context(), "登录页的表单发到哪？", nil); err != nil {
				t.Fatal(err)
			}
			id := s.ID()
			page, err := a.List(threadstore.ListParams{})
			if err != nil || len(page.Items) != 1 || page.Items[0].ID != id || page.Items[0].Title() != "登录页的表单发到哪？" {
				t.Fatalf("List = %+v, %v; want the session, open, by its first message", page, err)
			}
			hits, err := a.Search(threadstore.SearchParams{Term: "/API/session"})
			if err != nil || len(hits.Items) != 1 || hits.Items[0].Snippet != "登录页的表单发到 /api/session。" {
				t.Fatalf("Search = %+v, %v; want the model's answer", hits, err)
			}
			if err := a.SetName(id, "登录页"); err != nil {
				t.Fatal(err)
			}

			if err := a.Archive(id); err != nil {
				t.Fatal(err)
			}
			if _, ok := a.Session(id); ok {
				t.Error("archived, and still open on the Agent")
			}
			page, _ = a.List(threadstore.ListParams{Archived: true})
			if len(page.Items) != 1 || page.Items[0].Title() != "登录页" {
				t.Errorf("archived: %+v, want it, by its name", page.Items)
			}
			if err := a.Unarchive(id); err != nil {
				t.Fatal(err)
			}
			s2, err := a.ResumeID(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s2.Run(t.Context(), "接着说", nil); err != nil {
				t.Fatal(err)
			}
			if err := a.Delete(id); err != nil {
				t.Fatal(err)
			}
			if _, ok := a.Session(id); ok {
				t.Error("deleted, and still open on the Agent")
			}
			if _, err := a.ResumeID(t.Context(), id); !errors.Is(err, ErrNoSession) {
				t.Errorf("ResumeID of the session deleted: %v, want ErrNoSession", err)
			}
		})
	}
}

// TestAgentSessionsNoStore: with no store, each says so.
func TestAgentSessionsNoStore(t *testing.T) {
	a, err := New(Config{Model: modeltest.New(t), ModelName: "gpt-6-luna"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.List(threadstore.ListParams{}); err == nil {
		t.Error("List with no store: no error")
	}
	if err := a.Delete("019b4a2e-0000-7000-8000-000000000044"); err == nil {
		t.Error("Delete with no store: no error")
	}
}
