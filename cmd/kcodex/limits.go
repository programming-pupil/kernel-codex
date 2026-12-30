package main

import (
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/quota"
)

// Lesson 90: the limits of the account kcodex sends its requests on.

// listen has k hear all that the server says to m: a turn's requests, a
// search's, a picture's, for all of them go out by m's client.
func listen(m model.Model, k *quota.Keeper) {
	c := clientOf(m)
	if chat, ok := m.(model.Chat); ok { // no Responses API, but limits all the same
		c = chat.Client
	}
	if c != nil {
		c.Heard = k.Heard
	}
}
