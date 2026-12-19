package audit

import (
	"encoding/json"
	"time"

	"github.com/ghrushneshr25/querion/internal/common/authorization"
	commonconfig "github.com/ghrushneshr25/querion/internal/common/config"
	"github.com/ghrushneshr25/querion/internal/common/models"
	"github.com/google/uuid"
)

// Input is the provider-agnostic input used to construct common audit events.
type Input struct {
	EventType     EventType
	Timestamp     time.Time
	EventID       uuid.UUID
	InstanceID    uuid.UUID
	Status        Status
	Protocol      string
	RequestID     *uuid.UUID
	ExecutionID   *uuid.UUID
	CorrelationID string
	DurationMS    *int64
	HTTPStatus    int
	ErrorKind     string
	ErrorCode     string
	ErrorMessage  string

	// Actor information.
	ActorType   string
	UserID      string
	Subject     string
	Username    string
	Email       string
	DisplayName string
	ClientID    string
	Roles       []string
	AuthMethod  string

	// Connection information.
	ConnectionID        string
	ConnectionName      string
	IntegrationID       string
	IntegrationCategory string
	IntegrationType     string
	Provider            string

	// Operation information.
	OperationID       string
	OperationName     string
	OperationCategory string
	Resource          string
	Action            string
	Class             string
	Capability        string

	// Request information.
	QueryText        string
	Payload          string
	QueryFingerprint string
	ClientIP         string
	UserAgent        string
	Metadata         Metadata
	Extended         Metadata

	// Authorization information.
	Authorization *AuthorizationInfo
	AllowWrites   bool
}

// Builder constructs canonical audit events independently of persistence.
type Builder struct {
	input Input
}

// NewBuilder returns a fluent common audit event builder.
func NewBuilder() *Builder { return &Builder{} }

// From sets the builder input.
func (b *Builder) From(in Input) *Builder {
	b.input = in
	return b
}

// WithEventType sets the event type.
func (b *Builder) WithEventType(eventType EventType) *Builder {
	b.input.EventType = eventType
	return b
}

// WithStatus sets and normalizes the status.
func (b *Builder) WithStatus(status Status) *Builder {
	b.input.Status = status
	return b
}

// WithOperation sets operation identifiers.
func (b *Builder) WithOperation(id, name string) *Builder {
	b.input.OperationID = id
	b.input.OperationName = name
	return b
}

// WithConnection sets connection metadata.
func (b *Builder) WithConnection(id, name, integrationType, provider string) *Builder {
	b.input.ConnectionID = id
	b.input.ConnectionName = name
	b.input.IntegrationType = integrationType
	b.input.Provider = provider
	return b
}

// WithAuthorization attaches an authorization decision.
func (b *Builder) WithAuthorization(info AuthorizationInfo) *Builder {
	b.input.Authorization = &info
	return b
}

// WithMetadata attaches extension metadata.
func (b *Builder) WithMetadata(meta Metadata) *Builder {
	b.input.Metadata = meta
	return b
}

// Build constructs, normalizes, sanitizes, and validates the event.
func (b *Builder) Build() (Event, error) {
	ev, err := b.input.Event()
	if err != nil {
		return Event{}, err
	}
	ev = Sanitize(ev)
	ev = Normalize(ev)
	if err := Validate(ev); err != nil {
		return Event{}, err
	}
	return ev, nil
}

// Event converts a generic Input into a canonical Event.
func (in Input) Event() (Event, error) {
	state := string(in.Status)
	if in.Status == "" {
		state = string(StatusSuccess)
	}
	meta := in.Metadata
	if meta == nil {
		meta = Metadata{}
	}
	if in.HTTPStatus != 0 {
		meta["http_status"] = in.HTTPStatus
	}
	if in.ErrorKind != "" {
		meta["error_kind"] = in.ErrorKind
	}
	if in.ErrorCode != "" {
		meta["error_code"] = in.ErrorCode
	}
	if in.ErrorMessage != "" {
		meta["error"] = in.ErrorMessage
	}
	if in.Class != "" {
		meta["class"] = in.Class
	}
	if in.Capability != "" {
		meta["capability"] = in.Capability
	}
	meta["allow_writes"] = in.AllowWrites
	rawMeta := MarshalMetadata(meta)

	ev := Event{
		EventID:             in.EventID,
		Timestamp:           in.Timestamp,
		EventType:           string(in.EventType),
		Status:              state,
		DurationMS:          in.DurationMS,
		Protocol:            in.Protocol,
		ActorType:           in.ActorType,
		Subject:             in.Subject,
		ClientID:            in.ClientID,
		InstanceID:          in.InstanceID,
		SourceIP:            in.ClientIP,
		UserAgent:           in.UserAgent,
		RequestID:           in.RequestID,
		ExecutionID:         in.ExecutionID,
		ConnectionID:        in.ConnectionID,
		Metadata:            rawMeta,
		AuditSchemaVersion:  SchemaVersion,
		EventVersion:        EventVersion,
		CorrelationID:       in.CorrelationID,
		IntegrationCategory: in.IntegrationCategory,
		IntegrationType:     in.IntegrationType,
		Provider:            in.Provider,
		ConnectionName:      in.ConnectionName,
		OperationID:         in.OperationID,
		OperationName:       in.OperationName,
		OperationCategory:   in.OperationCategory,
		Resource:            in.Resource,
		Action:              in.Action,
		ErrorCode:           in.ErrorCode,
		ErrorMessage:        in.ErrorMessage,
		ErrorKind:           in.ErrorKind,
		Error:               in.ErrorMessage,
		Class:               in.Class,
		Capability:          in.Capability,
		AllowWrites:         in.AllowWrites,
		HTTPStatus:          in.HTTPStatus,
		Path:                in.Resource,
		Extended:            in.Extended,
		Actor: &ActorInfo{
			UserID: in.UserID, Subject: in.Subject, Username: in.Username, Email: in.Email,
			DisplayName: in.DisplayName, ClientID: in.ClientID, Roles: in.Roles,
			AuthContext: in.AuthMethod, Type: in.ActorType,
		},
		Connection: &ConnectionInfo{
			ConnectionID: in.ConnectionID, ConnectionName: in.ConnectionName,
			IntegrationCategory: in.IntegrationCategory, IntegrationType: in.IntegrationType, Provider: in.Provider,
		},
		OperationInfo: &OperationInfo{
			OperationID: in.OperationID, OperationName: in.OperationName,
			OperationCategory: in.OperationCategory, Resource: in.Resource, Action: in.Action,
			Status: state, DurationMS: in.DurationMS, ErrorCode: in.ErrorCode, ErrorMessage: in.ErrorMessage,
		},
		Request: &RequestInfo{
			QueryText: in.QueryText, Payload: in.Payload, Metadata: meta,
			QueryFingerprint: in.QueryFingerprint, ClientIP: in.ClientIP, UserAgent: in.UserAgent,
		},
		Authorization: in.Authorization,
	}
	if in.OperationName == "" {
		ev.OperationName = in.OperationID
	}
	if in.OperationID == "" {
		ev.OperationID = in.OperationName
	}
	ev.Operation = ev.OperationName
	if ev.Authorization == nil {
		mode := authorization.AccessModeFromAllowWrites(in.AllowWrites)
		ev.Authorization = &AuthorizationInfo{
			ConfiguredAccessMode: string(mode),
			RequestedOperation:   in.Capability,
			Decision:             state,
			Allowed:              state == string(StatusSuccess) || state == string(StatusFailure) || state == string(StatusPending),
			Mutating:             models.NormalizeOperationClass(in.Class).IsStateMutating(),
			ErrorCode:            in.ErrorCode,
		}
	}
	return ev, nil
}

// BuildEvent constructs, normalizes, sanitizes, and validates a canonical
// event from generic input.
func BuildEvent(in Input) (Event, error) {
	ev, err := in.Event()
	if err != nil {
		return Event{}, err
	}
	ev = Sanitize(Normalize(ev))
	if err := Validate(ev); err != nil {
		return Event{}, err
	}
	return ev, nil
}

// Sanitize removes secret-bearing values from metadata and extension fields.
func Sanitize(ev Event) Event {
	if len(ev.Metadata) > 0 {
		ev.Metadata = RedactRawMetadata(ev.Metadata)
	}
	if ev.Request != nil {
		ev.Request.QueryText = commonconfig.RedactText(ev.Request.QueryText)
		ev.Request.Payload = commonconfig.RedactText(ev.Request.Payload)
		if len(ev.Request.Metadata) > 0 {
			ev.Request.Metadata = commonconfig.RedactMetadata(ev.Request.Metadata)
		}
	}
	ev.ErrorMessage = commonconfig.RedactText(ev.ErrorMessage)
	ev.Error = commonconfig.RedactText(ev.Error)
	if len(ev.Extended) > 0 {
		ev.Extended = commonconfig.RedactMetadata(ev.Extended)
	}
	if len(ev.Metadata) == 0 {
		ev.Metadata = json.RawMessage(`{}`)
	}
	return ev
}

// AuthorizationFromDecision converts a common evaluator decision into the
// audit authorization block.
func AuthorizationFromDecision(decision authorization.Decision) *AuthorizationInfo {
	allowed := decision.Allowed
	info := &AuthorizationInfo{
		ConfiguredAccessMode: string(decision.ConfiguredAccessMode),
		RequestedOperation:   decision.RequestedOperation,
		Allowed:              allowed,
		Mutating:             decision.Mutating,
		Reason:               decision.Reason,
		ErrorCode:            decision.Code,
	}
	if allowed {
		info.Decision = "allowed"
	} else {
		info.Decision = "denied"
	}
	return info
}

// FromAuthorizationContext builds a common Event from the existing platform
// context types via small local interfaces to avoid an import cycle.
type AuthContextInput struct {
	Protocol                     string
	RequestID                    *uuid.UUID
	ExecutionID                  *uuid.UUID
	ActorType, Subject, ClientID string
	Operation                    string
	Status                       string
	ConnectionID                 string
	Metadata                     json.RawMessage
	DurationMS                   *int64
}

// EnsureTimestamps returns a normalized UTC time for event builders.
func EnsureTimestamps(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now().UTC()
	}
	return t.UTC()
}

// NewDeniedEvent creates a standardized operation.denied audit event.
func NewDeniedEvent(in Input) Event {
	in.EventType = EventOperationDenied
	if in.Status == "" {
		in.Status = StatusDenied
	}
	ev, _ := BuildEvent(in)
	return Normalize(ev)
}

// NewExecutedEvent creates a standardized operation.executed/failed event.
func NewExecutedEvent(in Input) Event {
	if in.Status == StatusFailure {
		in.EventType = EventOperationFailed
	} else {
		in.EventType = EventOperationExecuted
	}
	ev, _ := BuildEvent(in)
	return Normalize(ev)
}
