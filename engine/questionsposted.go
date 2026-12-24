package engine

import "github.com/programming-pupil/kernel-codex/ask"

// QuestionsPosted: the model asked the user something with
// request_user_input_async (tools.RequestUserInputAsync), and goes on
// without waiting. The client shows the questions. An answer, whenever it
// comes, is a message of the user's (ask.Message), steered into the turn
// or starting one: the engine keeps no list of who waits for it.
//
// Not written down on its own: the call is in the history, with the same
// in it. Codex's is an AgentMessage item with delivery "async" and the
// questions in it, which Codex does write down. Lesson 62.
type QuestionsPosted struct {
	CallID    string
	Questions []ask.Posted
}

func (QuestionsPosted) isEvent() {}
