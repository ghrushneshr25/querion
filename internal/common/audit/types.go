package audit

// SchemaVersion identifies the canonical common audit event schema.
const SchemaVersion = "1.0"

// EventVersion is the monotonically increasing schema version integer.
const EventVersion = 1

// EventType is the standardized audit event type.
type EventType string

const (
	EventConnectionCreated      EventType = "connection.created"
	EventConnectionUpdated      EventType = "connection.updated"
	EventConnectionDeleted      EventType = "connection.deleted"
	EventConnectionValidated    EventType = "connection.validated"
	EventConnectionEstablished  EventType = "connection.established"
	EventConnectionDisconnected EventType = "connection.disconnected"
	EventOperationRequested     EventType = "operation.requested"
	EventOperationExecuted      EventType = "operation.executed"
	EventOperationFailed        EventType = "operation.failed"
	EventOperationDenied        EventType = "operation.denied"
	EventAuthorizationEvaluated EventType = "authorization.evaluated"
	EventConfigurationChanged   EventType = "configuration.changed"

	// Legacy event categories retained for existing activity records and API
	// filters. New integration operations should use the standardized types
	// above.
	EventTypeAuth                 EventType = "auth"
	EventTypeAuthorization        EventType = "authorization"
	EventTypeConfiguration        EventType = "configuration"
	EventTypeConnectionManagement EventType = "connection_management"
	EventTypeAdministrative       EventType = "administrative"
	EventTypeIntegrationOperation EventType = "integration.operation"

	// Standardized aliases using the EventType prefix convention.
	EventTypeConnectionCreated      = EventConnectionCreated
	EventTypeConnectionUpdated      = EventConnectionUpdated
	EventTypeConnectionDeleted      = EventConnectionDeleted
	EventTypeConnectionValidated    = EventConnectionValidated
	EventTypeConnectionEstablished  = EventConnectionEstablished
	EventTypeConnectionDisconnected = EventConnectionDisconnected
	EventTypeOperationRequested     = EventOperationRequested
	EventTypeOperationExecuted      = EventOperationExecuted
	EventTypeOperationFailed        = EventOperationFailed
	EventTypeOperationDenied        = EventOperationDenied
	EventTypeAuthorizationEvaluated = EventAuthorizationEvaluated
	EventTypeConfigurationChanged   = EventConfigurationChanged
)

// Status is the standardized audit execution status.
type Status string

const (
	StatusSuccess Status = "success"
	StatusFailure Status = "failure"
	StatusDenied  Status = "denied"
	StatusPending Status = "pending"
)

// NormalizeStatus maps runtime statuses into the canonical audit status set.
func NormalizeStatus(status string) string {
	switch status {
	case string(StatusSuccess):
		return string(StatusSuccess)
	case string(StatusFailure), "error":
		return string(StatusFailure)
	case string(StatusDenied):
		return string(StatusDenied)
	case string(StatusPending), "running", "in_progress", "in-progress":
		return string(StatusPending)
	default:
		return status
	}
}

// OperationCategory values describe the functional class of an operation.
const (
	OperationCategoryRead       = "read"
	OperationCategoryMutation   = "mutation"
	OperationCategoryConnection = "connection"
	OperationCategoryAdmin      = "admin"
	OperationCategoryAuth       = "auth"
	OperationCategoryConfig     = "configuration"
)

// Action values used by audit metadata.
const (
	ActionRead    = "read"
	ActionWrite   = "write"
	ActionExecute = "execute"
	ActionManage  = "manage"
)
