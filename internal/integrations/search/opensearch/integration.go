package opensearch

import (
	"context"
	"fmt"
	"time"

	"github.com/ghrushneshr25/querion/internal/common/capabilities"
	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/contracts"
	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/ghrushneshr25/querion/internal/integrations/search/opensearch/manifest"
)

// IntegrationID is the stable integration identifier used by the registry,
// audit events, and capability discovery.
const IntegrationID = manifest.IntegrationID

func init() {
	manifest.Register()
}

// Metadata implements the common MetadataProvider contract for OpenSearch.
func Metadata() models.Integration { return manifest.Metadata() }

// ValidateConfig validates generic integration configuration through the
// common provider contract.
func ValidateConfig(ctx context.Context, cfg models.IntegrationConfig) []commonconfig.ValidationIssue {
	return manifest.ValidateConfig(ctx, cfg)
}

// ExecuteOperation implements the common contracts.OperationExecutor.
func (m *Manager) ExecuteOperation(ctx context.Context, req models.OperationRequest) (*models.OperationResult, error) {
	resp, err := m.Execute(ctx, Request{
		Connection: req.ConnectionID,
		Operation:  req.Operation,
		Params:     req.Params,
		Query:      req.Query,
		Body:       req.Body,
	})
	if err != nil {
		return nil, err
	}
	return &models.OperationResult{
		Operation:      resp.Operation,
		Class:          resp.Class,
		Status:         "success",
		StatusCode:     resp.StatusCode,
		DurationMS:     resp.DurationMS,
		Body:           resp.Body,
		PartialFailure: resp.PartialFailure,
		CompletedAt:    time.Now().UTC(),
	}, nil
}

// ClassifyOperation implements contracts.OperationClassifier using the
// registered operation registry; unknown operations are explicitly rejected.
func (m *Manager) ClassifyOperation(operation string) (models.Operation, error) {
	op, ok := OperationByName(operation)
	if !ok {
		return models.Operation{}, &Error{Kind: KindUnsupportedOperation, Code: "unsupported_operation", Message: fmt.Sprintf("unknown or unsupported OpenSearch operation %q", operation), HTTPStatus: 404}
	}
	return op.Model(), nil
}

// Operations implements contracts.OperationCatalog.
func (m *Manager) Operations() []models.Operation {
	registered := RegisteredOperations()
	out := make([]models.Operation, 0, len(registered))
	for _, op := range registered {
		out = append(out, op.Model())
	}
	return out
}

// HealthCheck implements contracts.HealthChecker for a stored connection.
func (m *Manager) HealthCheck(ctx context.Context, connection string) (models.HealthCheckResult, error) {
	start := time.Now()
	result, err := m.TestConnection(ctx, connection)
	if err != nil {
		oe := AsError(err)
		return models.HealthCheckResult{Status: models.HealthUnhealthy, LatencyMS: time.Since(start).Milliseconds(), CheckedAt: time.Now().UTC(), Error: oe.Message}, err
	}
	status := models.HealthHealthy
	if !result.OK {
		status = models.HealthUnhealthy
	}
	return models.HealthCheckResult{Status: status, LatencyMS: result.LatencyMS, CheckedAt: time.Now().UTC()}, nil
}

// ResolveConnection implements contracts.ConnectionResolver and returns
// secret-free common connection metadata. AccessMode is derived from
// allow_writes.
func (m *Manager) ResolveConnection(ctx context.Context, reference string) (models.Connection, error) {
	profile, err := m.resolveProfile(reference)
	if err != nil {
		return models.Connection{}, err
	}
	status := models.StatusActive
	if !profile.AllowWrites {
		status = models.StatusActive
	}
	return models.Connection{
		ID:              profile.ID,
		Name:            profile.Name,
		IntegrationID:   IntegrationID,
		IntegrationType: IntegrationID,
		Category:        models.CategorySearch,
		Provider:        IntegrationID,
		Status:          status,
		AccessMode:      models.AccessModeFromAllowWrites(profile.WritesAllowed()),
		AllowWrites:     profile.WritesAllowed(),
		Enabled:         true,
		ConfigRef:       profile.ID,
	}, nil
}

// Metadata exposes the registered OpenSearch integration metadata on Manager.
func (m *Manager) Metadata() models.Integration { return manifest.Metadata() }

// ExecutorAdapter exposes a stored-connection manager through the common
// provider-agnostic OperationExecutor contract.
type ExecutorAdapter struct{ Manager *Manager }

func (a ExecutorAdapter) Execute(ctx context.Context, req models.OperationRequest) (*models.OperationResult, error) {
	return a.Manager.ExecuteOperation(ctx, req)
}

// ConnectionAdapters exposes per-connection common contract views.
type ConnectionAdapters struct {
	Manager    *Manager
	Connection string
}

func (a ConnectionAdapters) HealthCheck(ctx context.Context) (models.HealthCheckResult, error) {
	return a.Manager.HealthCheck(ctx, a.Connection)
}

func (a ConnectionAdapters) DiscoverCapabilities(ctx context.Context) (capabilities.Discovery, error) {
	return a.Manager.DiscoverCapabilities(ctx, a.Connection)
}

// ConnectionContract returns a per-connection view implementing the common
// HealthChecker and CapabilityDiscoverer contracts.
func (m *Manager) ConnectionContract(connection string) ConnectionAdapters {
	return ConnectionAdapters{Manager: m, Connection: connection}
}

// Ensure common contract satisfaction where signatures permit direct use.
var (
	_ contracts.OperationExecutor    = ExecutorAdapter{}
	_ contracts.OperationClassifier  = (*Manager)(nil)
	_ contracts.OperationCatalog     = (*Manager)(nil)
	_ contracts.ConnectionResolver   = (*Manager)(nil)
	_ contracts.HealthChecker        = ConnectionAdapters{}
	_ contracts.CapabilityDiscoverer = ConnectionAdapters{}
)
