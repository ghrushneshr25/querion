package platform

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// ActorType identifies the kind of authenticated caller.
type ActorType string

const (
	ActorAnonymous      ActorType = "anonymous"
	ActorUser           ActorType = "user"
	ActorServiceAccount ActorType = "service_account"
)

// Actor is the authenticated caller resolved from a SSO BFF session or
// SSO JWT. Subject is the SSO sub for users or client_id for service
// accounts. Scopes are resolved from role_scopes in PostgreSQL.
type Actor struct {
	Type        ActorType
	Subject     string
	Username    string
	Email       string
	DisplayName string
	ClientID    string
	Roles       []string
	Scopes      map[string]bool
	AuthMethod  string
	SessionID   *uuid.UUID
}

func (a Actor) IsAdmin() bool { return a.HasScope("*") }

func (a Actor) HasScope(scope Capability) bool {
	if a.Scopes == nil {
		return false
	}
	return a.Scopes["*"] || a.Scopes[string(scope)]
}

// Capability is a named endpoint/action scope stored in the scopes table.
type Capability string

const (
	CapConnectionRead         Capability = "connection.read"
	CapConnectionManage       Capability = "connection.manage"
	CapConnectionExecuteRead  Capability = "connection.execute_read"
	CapConnectionExecuteWrite Capability = "connection.execute_write"
	CapActivityRead           Capability = "activity.read"
	CapQueryTextRead          Capability = "activity.query_text.read"
	CapActivityExport         Capability = "activity.export"
	CapRetentionManage        Capability = "retention.manage"
	CapAccessManage           Capability = "access.manage"
	CapRolesManage            Capability = "roles.manage"
	CapPlatformManage         Capability = "platform.manage"
)

// AllCapabilities is the seeded scope catalog. Future endpoints can add scopes
// to the scopes table without changing code; these constants are used by
// current handlers.
var AllCapabilities = []Capability{
	CapConnectionRead, CapConnectionManage, CapConnectionExecuteRead, CapConnectionExecuteWrite,
	CapActivityRead, CapQueryTextRead, CapActivityExport, CapRetentionManage,
	CapAccessManage, CapRolesManage, CapPlatformManage,
}

// AccessLevel is a connection-scoped ACL grant.
type AccessLevel string

const (
	AccessNone  AccessLevel = ""
	AccessRead  AccessLevel = "read"
	AccessWrite AccessLevel = "write"
	AccessFull  AccessLevel = "full"
)

func accessRank(l AccessLevel) int {
	switch l {
	case AccessRead:
		return 1
	case AccessWrite:
		return 2
	case AccessFull:
		return 3
	default:
		return 0
	}
}

func (l AccessLevel) AtLeast(need AccessLevel) bool { return accessRank(l) >= accessRank(need) }

// ParseAccessLevel canonicalizes ACL levels.
func ParseAccessLevel(s string) (AccessLevel, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "none":
		return AccessNone, true
	case "read":
		return AccessRead, true
	case "write":
		return AccessWrite, true
	case "full":
		return AccessFull, true
	default:
		return AccessNone, false
	}
}

// Resource identifies an optional connection-scoped resource.
type Resource struct {
	ConnectionID string
	AccessLevel  AccessLevel
	AllowWrites  bool
	Enabled      bool
}

// Authorizer enforces table-driven scopes plus connection ACL/profile gates.
type Authorizer struct{}

func isConnectionScoped(c Capability) bool {
	switch c {
	case CapConnectionRead, CapConnectionExecuteRead, CapConnectionExecuteWrite, CapConnectionManage:
		return true
	}
	return false
}

func requiredLevel(c Capability) AccessLevel {
	switch c {
	case CapConnectionRead, CapConnectionExecuteRead:
		return AccessRead
	case CapConnectionExecuteWrite:
		return AccessWrite
	case CapConnectionManage:
		return AccessFull
	}
	return AccessRead
}

// Authorize checks role scopes and (for connection-scoped capabilities) the
// connection ACL level and profile write/disable policy.
func (Authorizer) Authorize(actor Actor, capability Capability, res Resource) error {
	if actor.Type == ActorAnonymous || actor.Type == "" {
		return ErrUnauthenticated
	}
	// A connection-scoped `full` ACL delegates management of that connection
	// even when the role does not carry the global connection.manage scope.
	if capability == CapConnectionManage && res.ConnectionID != "" && res.AccessLevel == AccessFull {
		return nil
	}
	if !actor.HasScope(capability) {
		return fmt.Errorf("%w: missing scope %s", ErrForbidden, capability)
	}
	if res.ConnectionID != "" && isConnectionScoped(capability) {
		if !actor.IsAdmin() && !res.AccessLevel.AtLeast(requiredLevel(capability)) {
			return fmt.Errorf("%w: connection access requires %s", ErrForbidden, requiredLevel(capability))
		}
		if capability == CapConnectionExecuteRead || capability == CapConnectionExecuteWrite {
			if !res.Enabled {
				return fmt.Errorf("%w: connection is disabled", ErrForbidden)
			}
		}
		if capability == CapConnectionExecuteWrite && !res.AllowWrites {
			return fmt.Errorf("%w: profile allow_writes is false", ErrPolicy)
		}
	}
	return nil
}

var (
	ErrUnauthenticated = errors.New("unauthenticated")
	ErrForbidden       = errors.New("forbidden")
	ErrPolicy          = errors.New("policy denied")
)
