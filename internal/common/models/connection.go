package models

import "time"

// AccessMode is the connection-level read-only/read-write policy. Querion
// stores the canonical boolean allow_writes; AccessMode is derived from it and
// is never independently configured or inferred from a query.
type AccessMode string

const (
	AccessModeReadOnly  AccessMode = "read_only"
	AccessModeReadWrite AccessMode = "read_write"
)

// AccessModeFromAllowWrites maps the persisted allow_writes policy to the
// standardized access mode.
func AccessModeFromAllowWrites(allowWrites bool) AccessMode {
	if allowWrites {
		return AccessModeReadWrite
	}
	return AccessModeReadOnly
}

// AllowWrites reports whether mutation operations are permitted by the mode.
func (m AccessMode) AllowWrites() bool { return m == AccessModeReadWrite }

// AllowsOperationClass reports whether the mode permits an operation class.
// Unknown classes are denied by default on read-only connections.
func (m AccessMode) AllowsOperationClass(class OperationClass) bool {
	if class == OperationRead {
		return true
	}
	return m == AccessModeReadWrite
}

// AllowsOperation reports whether the mode permits the given operation.
func (m AccessMode) AllowsOperation(op Operation) bool {
	if op.Class == OperationUnknown || op.Mutating {
		return m == AccessModeReadWrite
	}
	return m.AllowsOperationClass(op.Class)
}

// ConnectionStatus is a standardized connection lifecycle status.
type ConnectionStatus string

const (
	StatusPending      ConnectionStatus = "pending"
	StatusActive       ConnectionStatus = "active"
	StatusDisconnected ConnectionStatus = "disconnected"
	StatusError        ConnectionStatus = "error"
	StatusDisabled     ConnectionStatus = "disabled"
)

// Connection is the secret-free connection metadata exposed by integration
// contracts. Provider-specific credentials and configuration remain in the
// provider integration/config storage and are never copied here.
type Connection struct {
	ID              string           `json:"id"`
	Name            string           `json:"name"`
	IntegrationID   string           `json:"integration_id"`
	IntegrationType string           `json:"integration_type"`
	Category        Category         `json:"category"`
	Provider        string           `json:"provider"`
	Status          ConnectionStatus `json:"status"`
	AccessMode      AccessMode       `json:"access_mode"`
	AllowWrites     bool             `json:"allow_writes"`
	Enabled         bool             `json:"enabled"`
	ConfigRef       string           `json:"config_ref,omitempty"`
	CreatedAt       time.Time        `json:"created_at,omitempty"`
	LastHealthCheck time.Time        `json:"last_health_check_at,omitempty"`
	Metadata        Metadata         `json:"metadata,omitempty"`
}

// HealthStatus classifies a health-check result without exposing provider
// internals.
type HealthStatus string

const (
	HealthHealthy   HealthStatus = "healthy"
	HealthUnhealthy HealthStatus = "unhealthy"
	HealthUnknown   HealthStatus = "unknown"
)

// HealthCheckResult is returned by connection health checks.
type HealthCheckResult struct {
	Status    HealthStatus `json:"status"`
	LatencyMS int64        `json:"latency_ms,omitempty"`
	CheckedAt time.Time    `json:"checked_at"`
	Error     string       `json:"error,omitempty"`
}
