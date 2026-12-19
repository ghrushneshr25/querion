package audit

import (
	"encoding/json"
	"time"

	"github.com/ghrushneshr25/querion/internal/common/authorization"
	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/google/uuid"
)

// ActorInfo is the standardized actor block.
type ActorInfo struct {
	UserID      string   `json:"user_id,omitempty"`
	Subject     string   `json:"subject,omitempty"`
	Username    string   `json:"username,omitempty"`
	Email       string   `json:"email,omitempty"`
	DisplayName string   `json:"display_name,omitempty"`
	ClientID    string   `json:"client_id,omitempty"`
	Roles       []string `json:"roles,omitempty"`
	AuthContext string   `json:"authentication_context,omitempty"`
	Type        string   `json:"type,omitempty"`
}

// ConnectionInfo is the standardized connection block.
type ConnectionInfo struct {
	ConnectionID        string `json:"connection_id,omitempty"`
	ConnectionName      string `json:"connection_name,omitempty"`
	IntegrationCategory string `json:"integration_category,omitempty"`
	IntegrationType     string `json:"integration_type,omitempty"`
	Provider            string `json:"provider,omitempty"`
}

// OperationInfo is the standardized operation execution block.
type OperationInfo struct {
	OperationID       string `json:"operation_id,omitempty"`
	OperationName     string `json:"operation_name,omitempty"`
	OperationCategory string `json:"operation_category,omitempty"`
	Resource          string `json:"resource,omitempty"`
	Action            string `json:"action,omitempty"`
	Status            string `json:"status,omitempty"`
	DurationMS        *int64 `json:"duration_ms,omitempty"`
	ErrorCode         string `json:"error_code,omitempty"`
	ErrorMessage      string `json:"error_message,omitempty"`
}

// RequestInfo is the standardized request context block.
type RequestInfo struct {
	QueryText        string   `json:"query_text,omitempty"`
	Payload          string   `json:"payload,omitempty"`
	Metadata         Metadata `json:"metadata,omitempty"`
	QueryFingerprint string   `json:"query_fingerprint,omitempty"`
	ClientIP         string   `json:"client_ip,omitempty"`
	UserAgent        string   `json:"user_agent,omitempty"`
}

// AuthorizationInfo is the standardized authorization decision block.
type AuthorizationInfo struct {
	ConfiguredAccessMode string `json:"configured_access_mode,omitempty"`
	RequestedOperation   string `json:"requested_operation,omitempty"`
	Decision             string `json:"decision,omitempty"`
	Reason               string `json:"reason,omitempty"`
	Allowed              bool   `json:"allowed"`
	Mutating             bool   `json:"potentially_state_mutating"`
	ErrorCode            string `json:"error_code,omitempty"`
}

// Event is the single common audit schema used by every integration. The
// flat fields preserve compatibility with the existing PostgreSQL audit column
// layout and activity API; the structured blocks carry the normalized common
// schema.
type Event struct {
	// Legacy-compatible flat columns.
	EventID           uuid.UUID       `json:"event_id"`
	Timestamp         time.Time       `json:"timestamp"`
	EventType         string          `json:"event_type"`
	Operation         string          `json:"operation"`
	Status            string          `json:"status"`
	DurationMS        *int64          `json:"duration_ms,omitempty"`
	Protocol          string          `json:"protocol"`
	ActorType         string          `json:"actor_type"`
	Subject           string          `json:"subject,omitempty"`
	ClientID          string          `json:"client_id,omitempty"`
	InstanceID        uuid.UUID       `json:"instance_id"`
	SourceIP          string          `json:"source_ip,omitempty"`
	UserAgent         string          `json:"user_agent,omitempty"`
	ClientFingerprint string          `json:"client_fingerprint,omitempty"`
	RequestID         *uuid.UUID      `json:"request_id,omitempty"`
	ExecutionID       *uuid.UUID      `json:"execution_id,omitempty"`
	ConnectionID      string          `json:"connection_id,omitempty"`
	Metadata          json.RawMessage `json:"metadata,omitempty"`

	// Canonical common schema fields (also persisted in dedicated columns).
	AuditSchemaVersion  string `json:"audit_schema_version,omitempty"`
	EventVersion        int    `json:"event_version,omitempty"`
	CorrelationID       string `json:"correlation_id,omitempty"`
	IntegrationCategory string `json:"integration_category,omitempty"`
	IntegrationType     string `json:"integration_type,omitempty"`
	Provider            string `json:"provider,omitempty"`
	ConnectionName      string `json:"connection_name,omitempty"`
	OperationID         string `json:"operation_id,omitempty"`
	OperationName       string `json:"operation_name,omitempty"`
	OperationCategory   string `json:"operation_category,omitempty"`
	Resource            string `json:"resource,omitempty"`
	Action              string `json:"action,omitempty"`
	ErrorCode           string `json:"error_code,omitempty"`
	ErrorMessage        string `json:"error_message,omitempty"`
	ErrorKind           string `json:"error_kind,omitempty"`
	Error               string `json:"error,omitempty"`
	Class               string `json:"class,omitempty"`
	Capability          string `json:"capability,omitempty"`
	AllowWrites         bool   `json:"allow_writes,omitempty"`
	HTTPStatus          int    `json:"http_status,omitempty"`
	Path                string `json:"path,omitempty"`

	Actor         *ActorInfo         `json:"actor,omitempty"`
	Connection    *ConnectionInfo    `json:"connection,omitempty"`
	OperationInfo *OperationInfo     `json:"operation_info,omitempty"`
	Request       *RequestInfo       `json:"request,omitempty"`
	Authorization *AuthorizationInfo `json:"authorization,omitempty"`
	Extended      Metadata           `json:"extended,omitempty"`
}

// Normalize applies schema defaults, derives structured blocks from legacy flat
// fields (and vice versa), redacts sensitive metadata, and sanitizes secrets.
func Normalize(ev Event) Event {
	if ev.AuditSchemaVersion == "" {
		ev.AuditSchemaVersion = SchemaVersion
	}
	if ev.EventVersion == 0 {
		ev.EventVersion = EventVersion
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	if ev.EventID == uuid.Nil {
		ev.EventID = uuid.New()
	}
	if ev.Status != "" {
		ev.Status = NormalizeStatus(ev.Status)
	}
	if ev.CorrelationID == "" && ev.RequestID != nil {
		ev.CorrelationID = ev.RequestID.String()
	}
	if ev.Operation == "" {
		if ev.OperationName != "" {
			ev.Operation = ev.OperationName
		} else if ev.OperationID != "" {
			ev.Operation = ev.OperationID
		} else if ev.OperationInfo != nil {
			ev.Operation = ev.OperationInfo.OperationName
		}
	}
	if ev.OperationName == "" {
		ev.OperationName = ev.Operation
	}
	if ev.OperationID == "" {
		ev.OperationID = ev.Operation
	}
	if ev.Subject == "" && ev.Actor != nil {
		ev.Subject = ev.Actor.Subject
	}
	if ev.ClientID == "" && ev.Actor != nil {
		ev.ClientID = ev.Actor.ClientID
	}
	if ev.ActorType == "" && ev.Actor != nil {
		ev.ActorType = ev.Actor.Type
	}
	if ev.SourceIP == "" && ev.Request != nil {
		ev.SourceIP = ev.Request.ClientIP
	}
	if ev.UserAgent == "" && ev.Request != nil {
		ev.UserAgent = ev.Request.UserAgent
	}
	if ev.ConnectionID == "" && ev.Connection != nil {
		ev.ConnectionID = ev.Connection.ConnectionID
	}
	if ev.ConnectionName == "" && ev.Connection != nil {
		ev.ConnectionName = ev.Connection.ConnectionName
	}
	if ev.IntegrationCategory == "" && ev.Connection != nil {
		ev.IntegrationCategory = ev.Connection.IntegrationCategory
	}
	if ev.IntegrationType == "" && ev.Connection != nil {
		ev.IntegrationType = ev.Connection.IntegrationType
	}
	if ev.Provider == "" && ev.Connection != nil {
		ev.Provider = ev.Connection.Provider
	}
	if ev.ErrorCode == "" && ev.OperationInfo != nil {
		ev.ErrorCode = ev.OperationInfo.ErrorCode
	}
	if ev.ErrorMessage == "" && ev.OperationInfo != nil {
		ev.ErrorMessage = ev.OperationInfo.ErrorMessage
	}
	if ev.OperationInfo == nil && (ev.OperationID != "" || ev.OperationCategory != "" || ev.Resource != "" || ev.Action != "" || ev.ErrorCode != "" || ev.ErrorMessage != "") {
		ev.OperationInfo = &OperationInfo{
			OperationID: ev.OperationID, OperationName: ev.OperationName, OperationCategory: ev.OperationCategory,
			Resource: ev.Resource, Action: ev.Action, Status: ev.Status, DurationMS: ev.DurationMS,
			ErrorCode: ev.ErrorCode, ErrorMessage: ev.ErrorMessage,
		}
	}
	if ev.Actor == nil && (ev.ActorType != "" || ev.Subject != "" || ev.ClientID != "") {
		ev.Actor = &ActorInfo{Type: ev.ActorType, Subject: ev.Subject, ClientID: ev.ClientID, Username: ev.Subject}
	}
	if ev.Connection == nil && (ev.ConnectionID != "" || ev.ConnectionName != "" || ev.IntegrationType != "" || ev.Provider != "") {
		ev.Connection = &ConnectionInfo{ConnectionID: ev.ConnectionID, ConnectionName: ev.ConnectionName, IntegrationCategory: ev.IntegrationCategory, IntegrationType: ev.IntegrationType, Provider: ev.Provider}
	}
	if ev.Request == nil && (ev.SourceIP != "" || ev.UserAgent != "" || ev.Metadata != nil) {
		ev.Request = &RequestInfo{ClientIP: ev.SourceIP, UserAgent: ev.UserAgent}
	}
	if len(ev.Metadata) > 0 {
		ev.Metadata = RedactRawMetadata(ev.Metadata)
	}
	if ev.Authorization != nil {
		if ev.Authorization.ConfiguredAccessMode == "" && ev.AllowWrites {
			ev.Authorization.ConfiguredAccessMode = string(authorization.AccessModeReadWrite)
		}
	}
	if ev.Authorization == nil && (ev.Capability != "" || ev.AllowWrites) {
		ev.Authorization = &AuthorizationInfo{
			ConfiguredAccessMode: string(models.AccessModeFromAllowWrites(ev.AllowWrites)),
			RequestedOperation:   ev.Capability,
			Allowed:              ev.Status == string(StatusSuccess) || ev.Status == string(StatusFailure),
			Mutating:             ev.Class == string(models.OperationMutation),
		}
	}
	if ev.Extended != nil {
		ev.Extended = commonconfig.RedactMetadata(ev.Extended)
	}
	return ev
}

// Validate checks the canonical common audit schema invariants.
func Validate(ev Event) error {
	if ev.Timestamp.IsZero() {
		return &ValidationError{Field: "timestamp", Message: "timestamp is required"}
	}
	if ev.EventID == uuid.Nil {
		return &ValidationError{Field: "event_id", Message: "event_id is required"}
	}
	if ev.EventType == "" {
		return &ValidationError{Field: "event_type", Message: "event_type is required"}
	}
	if ev.Operation == "" && ev.OperationID == "" && ev.OperationName == "" {
		return &ValidationError{Field: "operation", Message: "operation is required"}
	}
	if ev.Status == "" {
		return &ValidationError{Field: "status", Message: "status is required"}
	}
	switch ev.Status {
	case string(StatusSuccess), string(StatusFailure), string(StatusDenied), string(StatusPending):
	default:
		return &ValidationError{Field: "status", Message: "invalid status " + ev.Status}
	}
	return nil
}

// ValidationError is returned when an audit event violates the common schema.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	if e.Field != "" {
		return e.Field + ": " + e.Message
	}
	return e.Message
}
