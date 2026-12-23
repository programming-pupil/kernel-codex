package models

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 37: a catalog fetched from the server may say, for each model,
// which access programs this account may ask for: Info.AvailableAccessPrograms.
// The server works it out for the caller; it grants nothing, and the
// server still decides each request. Codex's ModelAccessPrograms
// (protocol/src/openai_models/access_programs.rs): "Discovery metadata
// does not grant access; inference still enforces authorization."

// AccessPrograms are the access programs one model takes, for one account.
type AccessPrograms struct {
	// Cyber are the programs a request for the model may ask for under
	// access_programs.cyber: some of codexapi.Programs. Empty is not the
	// same as no AccessPrograms at all: the server said, and said none.
	// A program kcodex does not know is left out as the catalog is read:
	// a server with new programs must not keep an older kcodex from
	// reading its catalog. Codex drops them the same way
	// (deserialize_known_cyber_access_programs). It must be there, a
	// list: without it, the catalog is not read, nor is it in Codex.
	Cyber []string `json:"cyber"`
	// DaybreakAvailability is what the server says of Daybreak for this
	// account and model: "available", "enrollment_required",
	// "unavailable_for_model", or "default" when it says nothing more. A
	// client may show it; kcodex only keeps it. Codex's
	// DaybreakAvailability, which takes any other word as "default".
	DaybreakAvailability string `json:"daybreak_availability,omitempty"`
}

// The words of DaybreakAvailability.
var daybreakAvailability = []string{"available", "enrollment_required", "unavailable_for_model", "default"}

// UnmarshalJSON reads a, leaving out the programs kcodex does not know,
// and taking any availability it does not know as "default".
func (a *AccessPrograms) UnmarshalJSON(b []byte) error {
	var raw struct {
		Cyber                *[]string `json:"cyber"`
		DaybreakAvailability string    `json:"daybreak_availability"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	if raw.Cyber == nil {
		return errors.New("available_access_programs: no cyber")
	}
	a.Cyber = slices.DeleteFunc(*raw.Cyber, func(p string) bool { return !slices.Contains(codexapi.Programs, p) })
	a.DaybreakAvailability = "default"
	if slices.Contains(daybreakAvailability, raw.DaybreakAvailability) {
		a.DaybreakAvailability = raw.DaybreakAvailability
	}
	return nil
}

// Daybreak is the Daybreak program to ask for, for this model: Blue if it
// takes Blue, Red if it takes only Red; "" if it takes neither. Blue
// first, whatever the order of Cyber: for a general model the API's guide
// says always to send Blue, even if the project requires Red. Codex's
// ModelAccessPrograms::daybreak.
func (a *AccessPrograms) Daybreak() string {
	for _, p := range []string{codexapi.ProgramDaybreakBlue, codexapi.ProgramDaybreakRed} {
		if slices.Contains(a.Cyber, p) {
			return p
		}
	}
	return ""
}

// Standard is codexapi.ProgramStandard if the model takes it, "" if not.
// Codex's ModelAccessPrograms::standard.
func (a *AccessPrograms) Standard() string {
	if slices.Contains(a.Cyber, codexapi.ProgramStandard) {
		return codexapi.ProgramStandard
	}
	return ""
}
