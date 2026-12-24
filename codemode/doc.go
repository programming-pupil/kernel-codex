// Package codemode runs the scripts of the tool exec: a piece of
// JavaScript the model wrote, which calls the other tools itself, a
// hundred times if it has to, and shows the model only what is worth
// reading. Lesson 70 adds it.
//
// A script is code of someone we do not trust: the model wrote it, maybe
// after reading a web page that told it what to write. So it runs in an
// engine of its own, goja, JavaScript written in Go, that comes with
// nothing but the language: no files, no network, no environment, no
// process. What a script can reach is what this package puts there, and
// that is a handful of functions that take and give back text. node, on
// the user's machine, would be the opposite: all of that is there, and
// would have to be taken away.
//
// Codex runs its scripts in V8, in a process of their own
// (code-mode-runtime, code-mode-host). Here they run in kcodex's process:
// an engine that is a Go package needs no other. What that costs is said
// at Limits.
package codemode
