// Package handoff is what one session gives another that the user opens for
// the next job: where things stand, for one who has read nothing of it.
// Lesson 109.
//
// There were three ways to go on until now, and none of them is this. A fork
// (Lesson 45) takes all that was said along, and pays for all of it again. A
// summary (Lesson 95) is written by the model for itself, to go on with what it
// is at. A new session has nothing. Here the user says first what is to be done
// next, and what they need for that is picked out of what was said.
//
// Four voices speak in what the new session starts with, and the whole package
// is about keeping them apart (Brief):
//
//   - the job, which the user says now, word for word: their message;
//   - what the user said before, and still holds: their words too, copied by
//     kcodex. The model that hands off only says which (prompt.go, said.go);
//   - what kcodex knows by itself: which session this comes from, which files
//     were changed there;
//   - what the model wrote down. It has read files and web pages, and a line in
//     one of those may be in it by now. It is told as the output of a tool that
//     nobody called, which is in nobody's voice (codexapi.ContextOutput).
//
// Before any of it is sent, it is a text for the user to read and to change
// (markdown.go).
//
// Codex has two hand-offs of its own. After a plan it offers to start over with
// the plan alone (tui/src/chatwidget/plan_implementation.rs,
// core/src/session/approved_plan.rs), and its TUI's model can open a task and
// say what it is to do (tui/src/dynamic_tools.rs). At first both put the model's
// words in the user's mouth, and both were changed for that
// (openai/codex#17499 and #60763, #40308 and #41046). Amp has the one where the
// user says what is next: "Instead of summarizing a thread, you're extracting
// from it what matters for your next task."
package handoff
