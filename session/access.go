package session

import (
	"fmt"
	"slices"

	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 37: a request may say which access program, which set of the
// server's safety rules, it asks to run under (codexapi.AccessPrograms).
// Which one a turn asks for is worked out as the turn starts, from the
// model it asks (Lesson 24): a program asked for by name, or the saved
// Daybreak choice read against what the model's catalog entry offers.
// Then whether the session may send it at all: the provider, the key, and
// what the host requires. Nothing worked out means no access_programs in
// the request: the server's own treatment, which is the safe default.

// APIKeyPrograms says what happens to a program a request made with the
// session's key asks for. kcodex signs in with a key, never with a
// ChatGPT account: each of its credentials counts as an API key. Codex's
// ApiKeyCyberAccessPrograms (core/src/cyber_access_program.rs).
type APIKeyPrograms int

const (
	// ProgramsUnsupported: the provider takes no access programs
	// (provider.Info.SupportsCyberAccessPrograms). A program is left out
	// of the requests, with no error; the saved Daybreak choice on is an
	// error, as the user asked for what cannot be.
	ProgramsUnsupported APIKeyPrograms = iota
	// ProgramsDisabled: the provider takes them, but the feature
	// api_key_cyber_access_programs is off. A program asked for is an
	// error: the turn sends nothing.
	ProgramsDisabled
	// ProgramsEnabled: a program asked for goes along.
	ProgramsEnabled
)

// AccessPrograms says which access program the session's turns ask for.
// The zero AccessPrograms asks for none: requests go as before Lesson 37.
type AccessPrograms struct {
	// Program, if not "", is the program each turn asks for, by name: one
	// of codexapi.Programs. It comes before the saved Daybreak choice.
	// Codex takes it for one turn (TurnStartOptions.cyber_access_program;
	// exec's --cyber-access-program); a session of kcodex's exec is one
	// turn.
	Program string
	// Auto: without Program, each turn's program is worked out from
	// Daybreak and the model's catalog entry. Off: only Program goes. The
	// feature cli_daybreak.
	Auto bool
	// Daybreak is the saved choice: on, ask for the Daybreak program the
	// model takes (models.AccessPrograms.Daybreak), and say so if it
	// takes none; off, standard, if the model lists it.
	Daybreak bool
	// Provider is what the provider and the key allow.
	Provider APIKeyPrograms
	// Required, if not empty, is what the host requires: each request
	// must ask for one of these programs; asking for none is not one of
	// them. A turn that would ask otherwise sends nothing, and no warmup
	// is sent: it asks for none. Codex's RequiredCyberAccessPrograms,
	// which a host sets before the thread starts, and Codex reads once:
	// so does kcodex, from Config.
	Required []string
}

// For is the program the requests of a turn on model m ask for: "" for
// none. An error means the turn cannot ask as it should: it sends
// nothing, and the error says why, in Codex's words.
func (a AccessPrograms) For(m models.Info) (string, error) {
	p := a.Program
	if p == "" && a.Auto {
		var err error
		if p, err = a.saved(m); err != nil {
			return "", err
		}
	}
	if a.Provider == ProgramsUnsupported {
		p = "" // Codex's for_provider: dropped, no error
	}
	if p != "" && a.Provider == ProgramsDisabled {
		return "", accessError("Cyber access programs are disabled for this API-key session.")
	}
	if len(a.Required) > 0 && !slices.Contains(a.Required, p) {
		return "", accessError("this thread requires an allowed explicit access program")
	}
	return p, nil
}

// saved reads the saved Daybreak choice against what model m's catalog
// entry offers. An entry that offers nothing, or a model the catalog
// does not have, asks for nothing, Daybreak on or off: the server treats
// the request as it would without (Codex: "Missing discovery metadata
// preserves the server's automatic treatment"). Codex's exec does the
// same (program_for_turn, exec/src/daybreak.rs).
func (a AccessPrograms) saved(m models.Info) (string, error) {
	if a.Provider == ProgramsUnsupported {
		if a.Daybreak {
			return "", accessError("Daybreak requires a model provider with Cyber access program support")
		}
		return "", nil
	}
	offers := m.AvailableAccessPrograms
	if offers == nil || len(offers.Cyber) == 0 {
		return "", nil
	}
	if a.Daybreak {
		if p := offers.Daybreak(); p != "" {
			return p, nil
		}
		return "", accessError(fmt.Sprintf("Daybreak is unavailable for model %s; turn it off or choose a compatible model", m.Slug))
	}
	if a.Provider != ProgramsEnabled {
		return "", nil // standard only if the key may ask for it
	}
	return offers.Standard(), nil
}

// accessError is why a turn cannot ask for its access program, in Codex's
// words, capitals and all.
type accessError string

func (e accessError) Error() string { return string(e) }
