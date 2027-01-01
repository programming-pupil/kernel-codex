package engine

import (
	"context"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 67: the tools may change while a turn runs, between two of its
// requests.

// Toolset is all a turn knows of its tools: what the model reads of them,
// and what runs the calls it makes. The fields are Config's of the same
// names, and mean what they say there. They are one value because they are
// good only together: descriptions of one set of tools and the functions
// that run another, and a call to a tool the model was shown finds nobody,
// or worse, a tool of the same name that takes something else.
type Toolset struct {
	Tools            []codexapi.Tool
	RunTool          func(ctx context.Context, call codexapi.Item) string
	RunCall          func(ctx context.Context, call codexapi.Item) (output string, success bool)
	RunOutput        func(ctx context.Context, call codexapi.Item) (out codexapi.Result, success bool)
	Parallel         func(tool string) bool
	FinishesOnCancel func(tool string) bool
	MakesCalls       func(tool string) bool // Lesson 72
	Watch            func(tool string) func(piece string) string
	Approval         func(ctx context.Context, call codexapi.Item) approval.Request // Lesson 110
}

// Toolset is the tools cfg has.
func (cfg *Config) Toolset() Toolset {
	return Toolset{
		Tools:            cfg.Tools,
		RunTool:          cfg.RunTool,
		RunCall:          cfg.RunCall,
		RunOutput:        cfg.RunOutput,
		Parallel:         cfg.Parallel,
		FinishesOnCancel: cfg.FinishesOnCancel,
		MakesCalls:       cfg.MakesCalls,
		Watch:            cfg.Watch,
		Approval:         cfg.Approval,
	}
}

// SetToolset puts ts in place of the tools cfg has, all of them.
func (cfg *Config) SetToolset(ts Toolset) {
	cfg.Tools = ts.Tools
	cfg.RunTool = ts.RunTool
	cfg.RunCall = ts.RunCall
	cfg.RunOutput = ts.RunOutput
	cfg.Parallel = ts.Parallel
	cfg.FinishesOnCancel = ts.FinishesOnCancel
	cfg.MakesCalls = ts.MakesCalls
	cfg.Watch = ts.Watch
	cfg.Approval = ts.Approval
}

// retool takes the tools of the next request, if there are others now
// (Retool). A tool_choice they do not fit is an error, as it is when a turn
// starts: the server would refuse the request.
func (cfg *Config) retool() error {
	if cfg.Retool == nil {
		return nil
	}
	ts := cfg.Retool()
	if ts == nil {
		return nil
	}
	cfg.SetToolset(*ts)
	return cfg.ToolChoice.Check(cfg.Tools)
}
