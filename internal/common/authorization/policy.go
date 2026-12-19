package authorization

import (
	"context"
	"errors"
	"strings"
)

// Capability is a named authorization scope stored in the scopes table.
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

	// OpenSearch connector permissions.
	CapOpenSearchConnectionView   Capability = "opensearch.connection.view"
	CapOpenSearchConnectionManage Capability = "opensearch.connection.manage"
	CapOpenSearchSearchExecute    Capability = "opensearch.search.execute"
	CapOpenSearchDocumentRead     Capability = "opensearch.document.read"
	CapOpenSearchDocumentWrite    Capability = "opensearch.document.write"
	CapOpenSearchIndexRead        Capability = "opensearch.index.read"
	CapOpenSearchIndexManage      Capability = "opensearch.index.manage"
	CapOpenSearchClusterRead      Capability = "opensearch.cluster.read"
	CapOpenSearchClusterManage    Capability = "opensearch.cluster.manage"
	CapOpenSearchSnapshotRead     Capability = "opensearch.snapshot.read"
	CapOpenSearchSnapshotManage   Capability = "opensearch.snapshot.manage"
	CapOpenSearchSecurityRead     Capability = "opensearch.security.read"
	CapOpenSearchSecurityManage   Capability = "opensearch.security.manage"
	CapOpenSearchAuditRead        Capability = "opensearch.audit.read"
)

// AllCapabilities is the seeded scope catalog.
var AllCapabilities = []Capability{
	CapConnectionRead, CapConnectionManage, CapConnectionExecuteRead, CapConnectionExecuteWrite,
	CapActivityRead, CapQueryTextRead, CapActivityExport, CapRetentionManage,
	CapAccessManage, CapRolesManage, CapPlatformManage,
	CapOpenSearchConnectionView, CapOpenSearchConnectionManage, CapOpenSearchSearchExecute,
	CapOpenSearchDocumentRead, CapOpenSearchDocumentWrite, CapOpenSearchIndexRead, CapOpenSearchIndexManage,
	CapOpenSearchClusterRead, CapOpenSearchClusterManage, CapOpenSearchSnapshotRead, CapOpenSearchSnapshotManage,
	CapOpenSearchSecurityRead, CapOpenSearchSecurityManage, CapOpenSearchAuditRead,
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

// AtLeast reports whether l is at least need.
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

// Resource identifies an optional connection-scoped resource and policy state.
type Resource struct {
	ConnectionID   string
	ConnectionName string
	AccessLevel    AccessLevel
	AllowWrites    bool
	Enabled        bool
}

// Principal is the normalized caller identity used by the common evaluator.
type Principal struct {
	Authenticated bool
	Admin         bool
	Scopes        map[string]bool
	Subject       string
	ClientID      string
	UserID        string
	Username      string
	Roles         []string
	AuthMethod    string
}

// IsAdmin reports whether the principal carries the wildcard/admin scope.
func (p Principal) IsAdmin() bool {
	if p.Admin {
		return true
	}
	return p.Scopes["*"]
}

// HasScope reports whether the principal has a capability scope.
func (p Principal) HasScope(scope Capability) bool {
	if p.Scopes == nil {
		return false
	}
	return p.Scopes["*"] || p.Scopes[string(scope)]
}

// Policy evaluates authorization requests. Implementations must be side-effect
// free so callers can use the decision both for enforcement and auditing.
type Policy interface {
	Evaluate(ctx context.Context, req Request) Decision
}

var (
	ErrUnauthenticated = errors.New("unauthenticated")
	ErrForbidden       = errors.New("forbidden")
	ErrPolicy          = errors.New("policy denied")
)

// IsConnectionScoped reports whether the capability requires a connection ACL.
func IsConnectionScoped(c Capability) bool {
	switch c {
	case CapConnectionRead, CapConnectionExecuteRead, CapConnectionExecuteWrite, CapConnectionManage:
		return true
	}
	return strings.HasPrefix(string(c), "opensearch.")
}

// IsMutationCapability reports whether the capability can mutate external state.
func IsMutationCapability(c Capability) bool {
	switch c {
	case CapConnectionExecuteWrite,
		CapOpenSearchDocumentWrite, CapOpenSearchIndexManage, CapOpenSearchClusterManage,
		CapOpenSearchSnapshotManage, CapOpenSearchSecurityManage:
		return true
	}
	return false
}

// RequiredLevel returns the minimum connection ACL level for a capability.
func RequiredLevel(c Capability) AccessLevel {
	switch c {
	case CapConnectionRead, CapConnectionExecuteRead:
		return AccessRead
	case CapConnectionExecuteWrite:
		return AccessWrite
	case CapConnectionManage, CapOpenSearchConnectionManage:
		return AccessFull
	case CapOpenSearchDocumentWrite, CapOpenSearchIndexManage, CapOpenSearchClusterManage,
		CapOpenSearchSnapshotManage, CapOpenSearchSecurityManage:
		return AccessWrite
	}
	if strings.HasPrefix(string(c), "opensearch.") {
		return AccessRead
	}
	return AccessRead
}
