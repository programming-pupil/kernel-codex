// Package tty is the two things kcodex wants to know of the terminal it
// asks the user on, besides whether it is one: is anybody there to answer,
// and did they type before they were asked. The standard library has
// neither; each is one ioctl. Lesson 61.
//
// Where the system is not one of those below, both say what costs least to
// be wrong about: nothing was typed ahead, and kcodex is in the
// foreground.
package tty
