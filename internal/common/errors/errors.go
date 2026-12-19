// Package errors defines Querion's common integration error taxonomy.
//
// Every integration translates provider-native failures into this model. The
// original error is retained as an unwrapped cause for internal debugging while
// Error() and SafeMessage() expose consumer-safe text that never includes
// credentials or provider request details.
package errors

import (
	"errors"
	"fmt"
	"net/http"
)

// Kind identifies a stable, lower-snake-case error category/code. Existing
// application codes are preserved; integration-specific codes are normalized
// to a common category through CategoryOf.
type Kind string

const (
	// Core application kinds (preserved for compatibility).
	KindUnknownProfile Kind = "unknown_profile"
	KindValidation     Kind = "validation"
	KindPolicy         Kind = "policy"
	KindTunnel         Kind = "tunnel"
	KindCredentials    Kind = "credentials"
	KindDatabase       Kind = "database"
	KindConflict       Kind = "conflict"

	// Integration kinds used by OpenSearch and future connectors.
	KindConnectionFailure     Kind = "connection_failure"
	KindAuthenticationFailure Kind = "authentication_failure"
	KindAuthorizationFailure  Kind = "authorization_failure"
	KindReadOnlyRestriction   Kind = "read_only_restriction"
	KindUnsupportedOperation  Kind = "unsupported_operation"
	KindInvalidQuery          Kind = "invalid_query"
	KindIndexNotFound         Kind = "index_not_found"
	KindDocumentNotFound      Kind = "document_not_found"
	KindOpenSearchRequest     Kind = "opensearch_request_failure"
	KindTimeout               Kind = "timeout"
	KindRateLimited           Kind = "rate_limited"
	KindPartialBulkFailure    Kind = "partial_bulk_failure"
	KindSnapshotFailure       Kind = "snapshot_failure"
	KindCapabilityUnavailable Kind = "capability_unavailable"
	KindConnectionNotFound    Kind = "connection_not_found"
	KindConfiguration         Kind = "configuration"
	KindInternal              Kind = "internal"
)

// Category is the standardized error taxonomy required from every integration.
type Category string

const (
	CategoryConnection     Category = "connection"
	CategoryAuthentication Category = "authentication"
	CategoryAuthorization  Category = "authorization"
	CategoryConfiguration  Category = "configuration"
	CategoryValidation     Category = "validation"
	CategoryUnsupported    Category = "unsupported_operation"
	CategoryExecution      Category = "execution"
	CategoryTimeout        Category = "timeout"
	CategoryRateLimit      Category = "rate_limit"
	CategoryInternal       Category = "internal"
)

// Error is the common structured error model.
type Error struct {
	Kind       Kind     `json:"kind"`
	Category   Category `json:"category,omitempty"`
	Profile    string   `json:"profile,omitempty"`
	Code       string   `json:"code,omitempty"`
	Message    string   `json:"message"`
	HTTPStatus int      `json:"http_status,omitempty"`
	StatusCode int      `json:"status_code,omitempty"`
	Cause      error    `json:"-"`
}

// New creates a common error from a kind, optional profile/connection name and
// safe message. The category and default HTTP status are derived from kind.
func New(kind Kind, profile, msg string) *Error {
	return &Error{Kind: kind, Profile: profile, Message: msg, Category: CategoryOf(kind), HTTPStatus: defaultHTTPStatus(kind)}
}

// Newf formats a safe message.
func Newf(kind Kind, profile, format string, args ...any) *Error {
	return New(kind, profile, fmt.Sprintf(format, args...))
}

// Wrap preserves the underlying cause while exposing a safe common error.
func Wrap(kind Kind, profile, msg string, cause error) *Error {
	e := New(kind, profile, msg)
	e.Cause = cause
	return e
}

// WithCode attaches a stable provider/error code.
func (e *Error) WithCode(code string) *Error {
	if e != nil {
		e.Code = code
	}
	return e
}

// WithHTTPStatus overrides the default HTTP mapping.
func (e *Error) WithHTTPStatus(status int) *Error {
	if e != nil {
		e.HTTPStatus = status
		e.StatusCode = status
	}
	return e
}

// Error implements error. The format preserves the legacy application error
// strings for existing callers/tests.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Profile != "" {
		if e.Code != "" {
			return fmt.Sprintf("%s (profile %q): %s (%s)", e.Kind, e.Profile, e.Message, e.Code)
		}
		return fmt.Sprintf("%s (profile %q): %s", e.Kind, e.Profile, e.Message)
	}
	if e.Code != "" {
		return string(e.Kind) + ": " + e.Message + " (" + e.Code + ")"
	}
	return string(e.Kind) + ": " + e.Message
}

// Unwrap returns the original provider error for errors.Is/errors.As.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// SafeMessage returns the sanitized message safe for API/CLI consumers.
func (e *Error) SafeMessage() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// Status maps the error to an HTTP status code.
func (e *Error) Status() int {
	if e == nil {
		return http.StatusInternalServerError
	}
	if e.HTTPStatus > 0 {
		return e.HTTPStatus
	}
	return defaultHTTPStatus(e.Kind)
}

// CategoryOf maps a kind to its standardized category.
func CategoryOf(kind Kind) Category {
	switch kind {
	case KindConnectionFailure, KindTunnel, KindDatabase, KindConnectionNotFound:
		return CategoryConnection
	case KindAuthenticationFailure, KindCredentials:
		return CategoryAuthentication
	case KindAuthorizationFailure, KindPolicy, KindReadOnlyRestriction:
		return CategoryAuthorization
	case KindCapabilityUnavailable:
		return CategoryUnsupported
	case KindValidation, KindInvalidQuery, KindUnknownProfile, KindSnapshotFailure, KindPartialBulkFailure:
		return CategoryValidation
	case KindUnsupportedOperation:
		return CategoryUnsupported
	case KindTimeout:
		return CategoryTimeout
	case KindRateLimited:
		return CategoryRateLimit
	case KindConflict, KindConfiguration:
		return CategoryConfiguration
	case KindIndexNotFound, KindDocumentNotFound:
		return CategoryExecution
	case KindOpenSearchRequest:
		return CategoryExecution
	default:
		return CategoryInternal
	}
}

func defaultHTTPStatus(kind Kind) int {
	switch kind {
	case KindAuthenticationFailure, KindCredentials:
		return http.StatusUnauthorized
	case KindAuthorizationFailure, KindPolicy, KindReadOnlyRestriction, KindCapabilityUnavailable:
		return http.StatusForbidden
	case KindUnsupportedOperation, KindConnectionNotFound, KindUnknownProfile, KindIndexNotFound, KindDocumentNotFound:
		return http.StatusNotFound
	case KindTimeout:
		return http.StatusGatewayTimeout
	case KindRateLimited:
		return http.StatusTooManyRequests
	case KindValidation, KindInvalidQuery, KindConfiguration:
		return http.StatusBadRequest
	case KindConflict:
		return http.StatusConflict
	default:
		return http.StatusBadGateway
	}
}

// As extracts a *Error from an error chain. If err is not already a common
// error, it is wrapped as CategoryExecution/KindInternal with a safe message
// and the original error preserved as Cause.
func As(err error) *Error {
	if err == nil {
		return nil
	}
	var ce *Error
	if errors.As(err, &ce) {
		return ce
	}
	return &Error{Kind: KindInternal, Category: CategoryExecution, Message: "integration operation failed", Cause: err}
}

// IsKind reports whether any error in err's chain is a common Error with the
// given kind.
func IsKind(err error, kind Kind) bool {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Kind == kind
	}
	return false
}

// IsCategory reports whether err belongs to category.
func IsCategory(err error, category Category) bool {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Category == category || (ce.Category == "" && CategoryOf(ce.Kind) == category)
	}
	return false
}

// StatusOf returns the HTTP status for err, defaulting to 500 for unknown
// non-common errors.
func StatusOf(err error) int {
	if err == nil {
		return http.StatusOK
	}
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Status()
	}
	return http.StatusInternalServerError
}
