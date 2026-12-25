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
// A script can still get the better of its engine: goja is a lot of Go, and
// what of it goes wrong goes wrong in the process it is in. So a script can
// have a process to itself (Host, Lesson 74): its engine is there, and here
// are its calls, and what it has shown and stored (run, engine, world). That
// is how kcodex exec runs them, and any program that calls Serve first thing
// can. Without, a script runs in this process. What that costs is said at
// Limits.
//
// Codex runs its scripts in V8, in a process that is there for all of them
// (code-mode-runtime, code-mode-host).
package codemode
