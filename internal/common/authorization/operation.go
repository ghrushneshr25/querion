package authorization

import (
	"fmt"

	"github.com/ghrushneshr25/querion/internal/common/models"
)

// Operation and OperationClass are the common model types. This file owns
// operation classification helpers used by authorization and integrations.
type Operation = models.Operation
type OperationClass = models.OperationClass

const (
	OperationRead     = models.OperationRead
	OperationMutation = models.OperationMutation
	OperationUnknown  = models.OperationUnknown
)

// ClassifyOperation normalizes an operation classification string. Anything
// that cannot be safely classified becomes UNKNOWN and is denied by default on
// read-only connections.
func ClassifyOperation(class string) OperationClass {
	return models.NormalizeOperationClass(class)
}

// NewOperation builds a normalized operation descriptor.
func NewOperation(id, name, integrationID string, class OperationClass, capability Capability, mutating bool) Operation {
	op := Operation{
		ID:            id,
		Name:          name,
		IntegrationID: integrationID,
		Class:         class,
		Capability:    string(capability),
		Mutating:      mutating || class.IsStateMutating(),
	}
	return op.Normalize()
}

// ValidateOperation ensures required descriptor fields are present.
func ValidateOperation(op Operation) error {
	if op.ID == "" || op.Name == "" {
		return fmt.Errorf("operation id and name are required")
	}
	if op.Class == "" {
		return fmt.Errorf("operation class is required")
	}
	if op.Class != OperationRead && op.Class != OperationMutation && op.Class != OperationUnknown {
		return fmt.Errorf("invalid operation class %q", op.Class)
	}
	return nil
}

// IsMutating reports whether an operation may change provider state.
func IsMutating(op Operation) bool {
	return op.Mutating || op.Class != OperationRead
}

// UnknownOperationError returns a standardized unsupported-operation error.
func UnknownOperationError(integrationID, operation string) error {
	return fmt.Errorf("unsupported %s operation %q", integrationID, operation)
}
