package models

import (
	"encoding/json"
	"time"
)

// OperationClass is the standardized semantic classification of an operation.
// Unknown operations are denied by default on read-only connections.
type OperationClass string

const (
	OperationRead     OperationClass = "READ"
	OperationMutation OperationClass = "MUTATION"
	OperationUnknown  OperationClass = "UNKNOWN"
)

// NormalizeOperationClass accepts the READ/MUTATION forms used by
// integrations and returns UNKNOWN for anything that cannot be safely
// classified.
func NormalizeOperationClass(value string) OperationClass {
	switch value {
	case "READ", "read", "Read", "read_only":
		return OperationRead
	case "MUTATION", "mutation", "Mutation", "write":
		return OperationMutation
	default:
		return OperationUnknown
	}
}

// IsStateMutating reports whether the operation class may mutate external
// state. UNKNOWN is treated as potentially mutating for safety.
func (c OperationClass) IsStateMutating() bool {
	return c != OperationRead
}

// Operation describes a registered integration operation.
type Operation struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	IntegrationID string         `json:"integration_id,omitempty"`
	Category      string         `json:"category,omitempty"`
	Resource      string         `json:"resource,omitempty"`
	Action        string         `json:"action,omitempty"`
	Class         OperationClass `json:"class"`
	Mutating      bool           `json:"mutating"`
	Capability    string         `json:"capability,omitempty"`
	Requires      string         `json:"requires,omitempty"`
	Description   string         `json:"description,omitempty"`
	Metadata      Metadata       `json:"metadata,omitempty"`
}

// Normalize fills mutating/class fields consistently.
func (o Operation) Normalize() Operation {
	if o.Class == "" {
		o.Class = OperationUnknown
	}
	if o.ID == "" {
		o.ID = o.Name
	}
	if o.Name == "" {
		o.Name = o.ID
	}
	if o.Mutating || o.Class.IsStateMutating() {
		o.Mutating = true
		if o.Class == "" || o.Class == OperationUnknown {
			// Preserve UNKNOWN; it is denied by default in read-only mode.
		}
	}
	return o
}

// OperationRequest is the provider-agnostic request passed to an executor.
type OperationRequest struct {
	ConnectionID string            `json:"connection_id"`
	Operation    string            `json:"operation"`
	Params       map[string]string `json:"params,omitempty"`
	Query        map[string]string `json:"query,omitempty"`
	Body         []byte            `json:"body,omitempty"`
	Parameters   Metadata          `json:"parameters,omitempty"`
}

// OperationResult is the provider-agnostic execution result.
type OperationResult struct {
	Operation      string          `json:"operation"`
	Class          OperationClass  `json:"class"`
	Status         string          `json:"status,omitempty"`
	StatusCode     int             `json:"status_code,omitempty"`
	DurationMS     int64           `json:"duration_ms,omitempty"`
	Body           json.RawMessage `json:"body,omitempty"`
	PartialFailure bool            `json:"partial_failure,omitempty"`
	Metadata       Metadata        `json:"metadata,omitempty"`
	CompletedAt    time.Time       `json:"completed_at,omitempty"`
}
