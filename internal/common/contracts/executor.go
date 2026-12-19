package contracts

import (
	"context"

	"github.com/ghrushneshr25/querion/internal/common/models"
)

// OperationExecutor executes a registered operation against a connection.
type OperationExecutor interface {
	Execute(ctx context.Context, req models.OperationRequest) (*models.OperationResult, error)
}

// OperationClassifier classifies an operation before authorization and
// execution. Unknown operations should return OperationUnknown so read-only
// policy denies them by default.
type OperationClassifier interface {
	ClassifyOperation(operation string) (models.Operation, error)
}

// OperationCatalog lists all registered operations for an integration.
type OperationCatalog interface {
	Operations() []models.Operation
}

// OperationValidator validates an operation request before provider access.
type OperationValidator interface {
	ValidateOperation(ctx context.Context, req models.OperationRequest) error
}

// ConfigurableExecutor is implemented by integrations that expose a single
// common execution entry point (for example OpenSearch's generic operation
// dispatcher).
type ConfigurableExecutor interface {
	OperationExecutor
	OperationClassifier
	OperationCatalog
}
