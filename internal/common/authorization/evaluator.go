package authorization

import (
	"context"
	"fmt"
	"strings"

	"github.com/ghrushneshr25/querion/internal/common/models"
)

// Request is the common authorization evaluation input.
type Request struct {
	Principal  Principal
	Capability Capability
	Resource   Resource
	Operation  *Operation
}

// Decision is the auditable result of an authorization evaluation.
type Decision struct {
	Allowed              bool
	Error                error
	Reason               string
	Code                 string
	ConfiguredAccessMode AccessMode
	RequestedOperation   string
	OperationClass       OperationClass
	Mutating             bool
	RequiredLevel        AccessLevel
	PrincipalSubject     string
}

// Evaluator is the single authorization policy implementation shared by all
// integrations. It checks role scopes, connection ACLs, enabled state,
// allow_writes/access-mode, and operation classification.
type Evaluator struct{}

// Evaluate returns a full authorization decision without side effects.
func (Evaluator) Evaluate(_ context.Context, req Request) Decision {
	res := req.Resource
	mode := AccessModeFromAllowWrites(res.AllowWrites)
	class := OperationUnknown
	mutating := IsMutationCapability(req.Capability)
	if req.Operation != nil {
		op := req.Operation.Normalize()
		class = op.Class
		if IsMutating(op) {
			mutating = true
		}
	}
	decision := Decision{
		ConfiguredAccessMode: mode,
		RequestedOperation:   string(req.Capability),
		OperationClass:       class,
		Mutating:             mutating,
		RequiredLevel:        RequiredLevel(req.Capability),
		PrincipalSubject:     req.Principal.Subject,
	}
	deny := func(err error, code, reason string) Decision {
		decision.Allowed = false
		decision.Error = fmt.Errorf("%w: %s", err, reason)
		decision.Code = code
		decision.Reason = reason
		return decision
	}
	if !req.Principal.Authenticated {
		return deny(ErrUnauthenticated, "unauthenticated", "authentication is required")
	}
	// A connection-scoped full ACL delegates management of that connection even
	// when the role does not carry the global management scope.
	if res.ConnectionID != "" && res.AccessLevel == AccessFull &&
		(req.Capability == CapConnectionManage || req.Capability == CapOpenSearchConnectionManage) {
		decision.Allowed = true
		decision.Reason = "full connection ACL delegates management"
		return decision
	}
	if !req.Principal.HasScope(req.Capability) {
		return deny(ErrForbidden, "missing_scope", "missing scope "+string(req.Capability))
	}
	if res.ConnectionID != "" && IsConnectionScoped(req.Capability) {
		if !req.Principal.IsAdmin() && !res.AccessLevel.AtLeast(RequiredLevel(req.Capability)) {
			return deny(ErrForbidden, "insufficient_access", "connection access requires "+string(RequiredLevel(req.Capability)))
		}
		if req.Capability == CapConnectionExecuteRead || req.Capability == CapConnectionExecuteWrite ||
			strings.HasPrefix(string(req.Capability), "opensearch.") {
			if !res.Enabled {
				return deny(ErrForbidden, "connection_disabled", "connection is disabled")
			}
		}
	}
	// Unknown operation classes are denied by default, and any mutation is
	// blocked before reaching a provider when the connection is read-only.
	if req.Operation != nil && req.Operation.Class == models.OperationUnknown {
		return deny(ErrPolicy, "unclassified_operation", "operation cannot be safely classified; denied by default")
	}
	if mutating && !res.AllowWrites {
		return deny(ErrPolicy, "read_only_connection", "connection is read-only")
	}
	if class != OperationUnknown && !mode.AllowsOperationClass(class) && req.Operation != nil {
		return deny(ErrPolicy, "read_only_connection", "connection is read-only")
	}
	decision.Allowed = true
	decision.Reason = "authorized"
	return decision
}

// Authorize evaluates the request and converts a denial to its sentinel error.
func (e Evaluator) Authorize(ctx context.Context, req Request) error {
	decision := e.Evaluate(ctx, req)
	if decision.Allowed {
		return nil
	}
	if decision.Error != nil {
		return decision.Error
	}
	return ErrForbidden
}
