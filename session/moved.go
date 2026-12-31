package session

import (
	"github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/model"
)

// Lesson 108: a conversation that began with one provider goes on with another, whose server
// does not read all that is in it. The history stays as it is, as with the pictures (Lesson
// 60), the thoughts (Lesson 103) and the tools (Lessons 65 and 85), each of which has a view of
// it. Those say what this model, in this turn, is to have of it. What the server can read is
// another question, with one answer for whatever goes to it: a turn's requests, a warmup, a
// summary, the one written on the side. So it is not one more view, in each of the places
// that ask a model, but around the model itself (model.Translated).

// speaks is m as c's requests ask it: what the server does not read is written another way.
func (c *Config) speaks(m model.Model) model.Model {
	server := c.server
	if server == nil { // no session has c yet
		server = dialect.Knowing(c.NotRead)
	}
	return &model.Translated{Model: m, Server: server}
}
