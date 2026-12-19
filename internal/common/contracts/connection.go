package contracts

import (
	"context"

	"github.com/ghrushneshr25/querion/internal/common/capabilities"
	"github.com/ghrushneshr25/querion/internal/common/models"
)

// Connection is the common connection lifecycle contract. Provider handles may
// implement additional interfaces such as OperationExecutor.
type Connection interface {
	Metadata() models.Connection
	HealthCheck(ctx context.Context) (models.HealthCheckResult, error)
	Close() error
}

// ConnectionRequest carries the non-secret connection reference and provider
// configuration into a connection factory.
type ConnectionRequest struct {
	ConnectionID string
	Config       models.IntegrationConfig
	Timeout      int
}

// ConnectionFactory creates provider connections from normalized configuration.
type ConnectionFactory interface {
	OpenConnection(ctx context.Context, req ConnectionRequest) (Connection, error)
}

// ConnectionValidator validates connection-level configuration before a
// connection is established.
type ConnectionValidator interface {
	ValidateConnection(ctx context.Context, cfg models.IntegrationConfig) error
}

// HealthChecker is implemented by connections that expose health status.
type HealthChecker interface {
	HealthCheck(ctx context.Context) (models.HealthCheckResult, error)
}

// CapabilityDiscoverer discovers dynamic capabilities for a connection.
type CapabilityDiscoverer interface {
	DiscoverCapabilities(ctx context.Context) (capabilities.Discovery, error)
}

// ConnectionResolver resolves a stored connection reference into secret-free
// common connection metadata without establishing a provider connection.
type ConnectionResolver interface {
	ResolveConnection(ctx context.Context, reference string) (models.Connection, error)
}
