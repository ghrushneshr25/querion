package cli

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/ghrushneshr25/querion/internal/control"
	"github.com/ghrushneshr25/querion/internal/store"
)

// Stable process exit codes shared with the control contract.
const (
	ExitOK           = 0
	ExitInternal     = 1
	ExitUsage        = 2
	ExitDaemon       = 3
	ExitUnauthorized = 4
	ExitInvalid      = 5
	ExitVersion      = 6
	ExitConflict     = 7
	ExitStore        = 8
)

type cliError struct {
	code int
	err  error
}

func (e *cliError) Error() string { return e.err.Error() }
func (e *cliError) Unwrap() error { return e.err }

// ExitCode maps an error to the documented stable exit code.
func exitCodeForKind(kind string) int {
	switch strings.ToLower(kind) {
	case "unknown_profile", "validation", "credentials", "policy":
		return ExitInvalid
	case "tunnel", "database":
		return ExitInternal
	default:
		return ExitInternal
	}
}

func ExitCode(err error) int {
	if err == nil {
		return ExitOK
	}
	var ce *cliError
	if errors.As(err, &ce) {
		return ce.code
	}
	var api *control.APIError
	if errors.As(err, &api) {
		switch strings.ToLower(api.Kind) {
		case "conflict", "stale":
			return ExitConflict
		case "auth", "unauthorized":
			return ExitUnauthorized
		case "store":
			return ExitStore
		case "version":
			return ExitVersion
		case "validation", "config":
			return ExitInvalid
		}
		if api.StatusCode == 401 {
			return ExitUnauthorized
		}
		return ExitInternal
	}
	if errors.Is(err, store.ErrConflict) {
		return ExitConflict
	}
	if errors.Is(err, store.ErrLocked) || errors.Is(err, store.ErrCorrupt) {
		return ExitStore
	}
	var app *apperrors.Error
	if errors.As(err, &app) {
		switch app.Kind {
		case apperrors.KindConflict:
			return ExitConflict
		case apperrors.KindValidation, apperrors.KindUnknownProfile, apperrors.KindCredentials:
			return ExitInvalid
		}
	}
	var op *net.OpError
	if errors.As(err, &op) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrNotExist) {
		return ExitDaemon
	}
	if strings.Contains(err.Error(), "daemon") || strings.Contains(err.Error(), "no such host") {
		return ExitDaemon
	}
	msg := err.Error()
	if strings.Contains(msg, "unknown flag") || strings.Contains(msg, "unknown command") ||
		strings.Contains(msg, "requires at least") || strings.Contains(msg, "accepts ") ||
		strings.Contains(msg, "mutually exclusive") {
		return ExitUsage
	}
	if strings.Contains(msg, "config:") || strings.Contains(msg, "profile ") ||
		strings.Contains(msg, "credentials") || strings.Contains(msg, "connection.") {
		return ExitInvalid
	}
	return ExitInternal
}
