package session

import (
	"context"

	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 60: what the user says may have pictures in it. The calls that
// take a string are these, with nothing but words.
//
// The files are read, and the pictures checked, in the caller's goroutine,
// before the loop hears of the input: reading a file and opening a picture
// take time, which the loop has none of; what happens to the file later,
// while the input waits for the turn's next request, or after, changes
// nothing; and what cannot be read is an error to who is there to do
// something about it: the input goes nowhere. Codex reads them at the same
// point ("before core submission", ResolvedUserInput), off its loop too;
// it goes on with one it cannot read, and tells the model so in its place.

// StartTurnInput is StartTurnWith for input with pictures in it.
func (s *Session) StartTurnInput(ctx context.Context, in userinput.Input, u SettingsUpdate) (TurnStart, error) {
	return s.submitInput(ctx, in, &turnInput{mode: ifIdle, task: regularTask{}, settings: u})
}

// StartOrSteerInput is StartOrSteerWith for input with pictures in it.
func (s *Session) StartOrSteerInput(ctx context.Context, in userinput.Input, u SettingsUpdate) (TurnStart, error) {
	return s.submitInput(ctx, in, &turnInput{mode: orSteer, task: regularTask{}, settings: u})
}

// SteerInput is Steer for input with pictures in it.
func (s *Session) SteerInput(ctx context.Context, in userinput.Input, turnID string) (TurnStart, error) {
	return s.submitInput(ctx, in, &turnInput{mode: steerOnly, turnID: turnID, task: regularTask{}})
}

// submitInput loads what the user says, submits it as t says, and waits
// for the loop's answer.
func (s *Session) submitInput(ctx context.Context, in userinput.Input, t *turnInput) (TurnStart, error) {
	c := s.cfg.Load()
	in, err := in.Load(c.pictureBudget(c.model()))
	if err != nil {
		return TurnStart{}, err
	}
	brought, err := in.Contexts() // Lesson 82
	if err != nil {
		return TurnStart{}, err
	}
	t.said = utterance{in.Message(), brought}
	return s.submitInputAs(ctx, s.nextID(), t)
}
