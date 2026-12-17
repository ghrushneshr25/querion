package apperrors

import "fmt"

type Kind string

const (
	KindUnknownProfile Kind = "unknown_profile"
	KindValidation     Kind = "validation"
	KindPolicy         Kind = "policy"
	KindTunnel         Kind = "tunnel"
	KindCredentials    Kind = "credentials"
	KindDatabase       Kind = "database"
	KindConflict       Kind = "conflict"
)

type Error struct {
	Kind    Kind
	Profile string
	Msg     string
}

func (e *Error) Error() string {
	if e.Profile != "" {
		return fmt.Sprintf("%s (profile %q): %s", e.Kind, e.Profile, e.Msg)
	}
	return fmt.Sprintf("%s: %s", e.Kind, e.Msg)
}

func New(kind Kind, profile, msg string) *Error {
	return &Error{Kind: kind, Profile: profile, Msg: msg}
}
