package platform

import (
	"context"

	"github.com/ghrushneshr25/querion/internal/common/authorization"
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
// SSO JWT. Scopes are resolved from role_scopes in PostgreSQL.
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

// Principal converts the platform actor into the common authorization model.
func (a Actor) Principal() authorization.Principal {
	return authorization.Principal{
		Authenticated: a.Type != "" && a.Type != ActorAnonymous,
		Admin:         a.IsAdmin(),
		Scopes:        a.Scopes,
		Subject:       a.Subject,
		ClientID:      a.ClientID,
		Username:      a.Username,
		Roles:         a.Roles,
		AuthMethod:    a.AuthMethod,
	}
}

// Capability is a named endpoint/action scope stored in the scopes table. The
// common authorization package owns the capability catalog.
type Capability = authorization.Capability

const (
	CapConnectionRead         = authorization.CapConnectionRead
	CapConnectionManage       = authorization.CapConnectionManage
	CapConnectionExecuteRead  = authorization.CapConnectionExecuteRead
	CapConnectionExecuteWrite = authorization.CapConnectionExecuteWrite
	CapActivityRead           = authorization.CapActivityRead
	CapQueryTextRead          = authorization.CapQueryTextRead
	CapActivityExport         = authorization.CapActivityExport
	CapRetentionManage        = authorization.CapRetentionManage
	CapAccessManage           = authorization.CapAccessManage
	CapRolesManage            = authorization.CapRolesManage
	CapPlatformManage         = authorization.CapPlatformManage

	CapOpenSearchConnectionView   = authorization.CapOpenSearchConnectionView
	CapOpenSearchConnectionManage = authorization.CapOpenSearchConnectionManage
	CapOpenSearchSearchExecute    = authorization.CapOpenSearchSearchExecute
	CapOpenSearchDocumentRead     = authorization.CapOpenSearchDocumentRead
	CapOpenSearchDocumentWrite    = authorization.CapOpenSearchDocumentWrite
	CapOpenSearchIndexRead        = authorization.CapOpenSearchIndexRead
	CapOpenSearchIndexManage      = authorization.CapOpenSearchIndexManage
	CapOpenSearchClusterRead      = authorization.CapOpenSearchClusterRead
	CapOpenSearchClusterManage    = authorization.CapOpenSearchClusterManage
	CapOpenSearchSnapshotRead     = authorization.CapOpenSearchSnapshotRead
	CapOpenSearchSnapshotManage   = authorization.CapOpenSearchSnapshotManage
	CapOpenSearchSecurityRead     = authorization.CapOpenSearchSecurityRead
	CapOpenSearchSecurityManage   = authorization.CapOpenSearchSecurityManage
	CapOpenSearchAuditRead        = authorization.CapOpenSearchAuditRead
)

// AllCapabilities is the seeded scope catalog from the common authorization layer.
var AllCapabilities = authorization.AllCapabilities

// AccessLevel is a connection-scoped ACL grant.
type AccessLevel = authorization.AccessLevel

const (
	AccessNone  = authorization.AccessNone
	AccessRead  = authorization.AccessRead
	AccessWrite = authorization.AccessWrite
	AccessFull  = authorization.AccessFull
)

// ParseAccessLevel canonicalizes ACL levels.
func ParseAccessLevel(s string) (AccessLevel, bool) {
	return authorization.ParseAccessLevel(s)
}

// Resource identifies an optional connection-scoped resource.
type Resource = authorization.Resource

// Authorizer is a thin adapter over the common authorization evaluator. All
// policy decisions are made by authorization.Evaluator.
type Authorizer struct{}

// Authorize evaluates role scopes, connection ACLs, enabled state, and
// allow_writes policy through the centralized common evaluator.
func (Authorizer) Authorize(actor Actor, capability Capability, res Resource) error {
	decision := authorization.Evaluator{}.Evaluate(context.Background(), authorization.Request{
		Principal:  actor.Principal(),
		Capability: capability,
		Resource:   res,
	})
	if decision.Allowed {
		return nil
	}
	if decision.Error != nil {
		return decision.Error
	}
	return ErrForbidden
}

var (
	ErrUnauthenticated = authorization.ErrUnauthenticated
	ErrForbidden       = authorization.ErrForbidden
	ErrPolicy          = authorization.ErrPolicy
)
