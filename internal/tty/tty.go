// Package tty is the three things kcodex wants to know of the terminal it
// asks the user on, besides whether it is one: is anybody there to answer,
// did they type before they were asked (Lesson 61), and how wide it is
// (Lesson 110). The standard library has none of them; each is one ioctl.
//
// Where the system is not one of those below, they say what costs least to
// be wrong about: nothing was typed ahead, kcodex is in the foreground, and
// the width is not known.
package tty
