package config

import (
	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/internal/projectroot"
)

// AgentsMD says which AGENTS.md files the model is told, as the config has it:
// the user's own, in home, and those of the project a session works in, unless
// project_doc_max_bytes is 0 or the user said not to trust it. The project is
// looked for by the markers Load found this one by. Lesson 81.
func (s *Stack) AgentsMD(v Values, home string) agentsmd.Config {
	c := agentsmd.Config{Home: home, Fallbacks: v.ProjectDocFallbackFilenames, RootMarkers: s.Project.markers, Untrusted: s.Project.said("untrusted"), Trusted: s.Project.said("trusted")}
	if c.RootMarkers == nil {
		c.RootMarkers = []string{} // the config's list is empty: no root is looked for
	}
	if n := v.ProjectDocMaxBytes; n != nil {
		c.MaxBytes, c.NoProject = *n, *n == 0
	}
	return c
}

// said makes the func that says whether the user said level of the project dir is in: not
// the one Load was given, for a session may move. A project nobody said
// anything of is not untrusted: its config is not used, for that can have
// programs run, and its AGENTS.md is told. Codex does the same (PR 39837).
// Nor is it trusted, and whoever is asked about a command that is in its AGENTS.md hears
// so (Lesson 114).
func (p ProjectInfo) said(level string) func(dir string) bool {
	return func(dir string) bool {
		root, _ := projectroot.Find(dir, p.markers)
		if root == "" {
			root = dir
		}
		return trustOf(p.projects, dir, root).Level == level
	}
}
