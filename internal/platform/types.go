package platform

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

type Role struct {
	Name        string       `json:"name"`
	Description string       `json:"description"`
	BuiltIn     bool         `json:"built_in"`
	Scopes      []Capability `json:"scopes"`
}

type Scope struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type Session struct {
	ID          uuid.UUID  `json:"id"`
	Subject     string     `json:"subject"`
	Username    string     `json:"username"`
	Email       string     `json:"email,omitempty"`
	DisplayName string     `json:"display_name,omitempty"`
	Roles       []string   `json:"roles"`
	AuthMethod  string     `json:"auth_method"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	LastSeenAt  time.Time  `json:"last_seen_at"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
	IP          string     `json:"ip,omitempty"`
	UserAgent   string     `json:"user_agent,omitempty"`
}

type ConnectionAccessGrant struct {
	ConnectionID  string    `json:"connection_id"`
	PrincipalType string    `json:"principal_type"`
	PrincipalID   string    `json:"principal_id"`
	AccessLevel   string    `json:"access_level"`
	GrantedBy     string    `json:"granted_by,omitempty"`
	GrantedAt     time.Time `json:"granted_at"`
}

type Settings struct {
	DefaultRetentionDays int       `json:"default_retention_days"`
	SlowQueryThresholdMS int       `json:"slow_query_threshold_ms"`
	QueryTextMode        string    `json:"query_text_mode"`
	AuditFailurePolicy   string    `json:"audit_failure_policy"`
	SessionTTLSeconds    int       `json:"session_ttl_seconds"`
	UpdatedAt            time.Time `json:"updated_at"`
}

type RequestRecord struct {
	RequestID         uuid.UUID       `json:"request_id"`
	StartedAt         time.Time       `json:"started_at"`
	CompletedAt       *time.Time      `json:"completed_at,omitempty"`
	DurationMS        *int64          `json:"duration_ms,omitempty"`
	Protocol          string          `json:"protocol"`
	Operation         string          `json:"operation"`
	Endpoint          string          `json:"endpoint,omitempty"`
	ToolName          string          `json:"tool_name,omitempty"`
	ActorType         string          `json:"actor_type"`
	Subject           string          `json:"subject,omitempty"`
	ClientID          string          `json:"client_id,omitempty"`
	InstanceID        uuid.UUID       `json:"instance_id"`
	SourceIP          string          `json:"source_ip,omitempty"`
	UserAgent         string          `json:"user_agent,omitempty"`
	ClientFingerprint string          `json:"client_fingerprint,omitempty"`
	ConnectionID      string          `json:"connection_id,omitempty"`
	Status            string          `json:"status"`
	HTTPStatus        *int            `json:"http_status,omitempty"`
	ErrorCode         string          `json:"error_code,omitempty"`
	ErrorDetails      string          `json:"error_details,omitempty"`
	Metadata          json.RawMessage `json:"metadata,omitempty"`
}

type ExecutionRecord struct {
	ExecutionID         uuid.UUID       `json:"execution_id"`
	RequestID           uuid.UUID       `json:"request_id"`
	StartedAt           time.Time       `json:"started_at"`
	CompletedAt         *time.Time      `json:"completed_at,omitempty"`
	DurationMS          *int64          `json:"duration_ms,omitempty"`
	Protocol            string          `json:"protocol"`
	ActorType           string          `json:"actor_type"`
	Subject             string          `json:"subject,omitempty"`
	ClientID            string          `json:"client_id,omitempty"`
	InstanceID          uuid.UUID       `json:"instance_id"`
	ConnectionID        string          `json:"connection_id"`
	ConnectionName      string          `json:"connection_name,omitempty"`
	DatabaseName        string          `json:"database_name,omitempty"`
	SchemaName          string          `json:"schema_name,omitempty"`
	OperationType       string          `json:"operation_type"`
	QueryText           *string         `json:"query_text"`
	QueryFingerprint    string          `json:"query_fingerprint"`
	FingerprintVersion  int             `json:"fingerprint_version"`
	RedactionApplied    bool            `json:"redaction_applied"`
	Status              string          `json:"status"`
	RowsReturned        *int64          `json:"rows_returned,omitempty"`
	RowsAffected        *int64          `json:"rows_affected,omitempty"`
	ErrorCode           string          `json:"error_code,omitempty"`
	ErrorDetails        string          `json:"error_details,omitempty"`
	TimedOut            bool            `json:"timed_out"`
	Cancelled           bool            `json:"cancelled"`
	Metadata            json.RawMessage `json:"metadata,omitempty"`
	QueryTextRestricted bool            `json:"query_text_restricted,omitempty"`
}

type AuditEvent struct {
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
}

type Overview struct {
	TotalConnections      int              `json:"total_connections"`
	HealthyConnections    int              `json:"healthy_connections"`
	UnhealthyConnections  int              `json:"unhealthy_connections"`
	UnknownConnections    int              `json:"unknown_connections"`
	TotalRequests         int64            `json:"total_requests"`
	FailedRequests        int64            `json:"failed_requests"`
	DeniedOperations      int64            `json:"denied_operations"`
	TotalExecutions       int64            `json:"total_executions"`
	FailedExecutions      int64            `json:"failed_executions"`
	SlowQueries           int64            `json:"slow_queries"`
	ActiveUsers           int64            `json:"active_users"`
	ActiveServiceAccounts int64            `json:"active_service_accounts"`
	RecentActivity        []map[string]any `json:"recent_activity"`
}

type RequestFilter struct {
	From             *time.Time
	To               *time.Time
	Subject          string
	ClientID         string
	ConnectionID     string
	SourceIP         string
	EventType        string
	Operation        string
	Status           string
	RequestID        string
	ExecutionID      string
	QueryFingerprint string
	Protocol         string
	ToolName         string
	Limit            int
	Cursor           string
	AccessibleIDs    []string // nil means unrestricted (Admin)
	ActorType        string
}

type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
}
