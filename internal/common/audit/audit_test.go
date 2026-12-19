package audit

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ghrushneshr25/querion/internal/common/authorization"
	"github.com/google/uuid"
)

type recordingPublisher struct{ events []Event }

func (p *recordingPublisher) Publish(_ context.Context, ev Event) error {
	p.events = append(p.events, ev)
	return nil
}

type failingPersister struct{}

func (failingPersister) Persist(context.Context, Event) error { return errors.New("persist failed") }

func TestBuilderConstructsCanonicalEventAndSerializes(t *testing.T) {
	reqID := uuid.New()
	duration := int64(12)
	ev, err := BuildEvent(Input{
		EventType:           EventTypeOperationDenied,
		Status:              StatusDenied,
		Protocol:            "http",
		RequestID:           &reqID,
		DurationMS:          &duration,
		HTTPStatus:          403,
		ErrorKind:           "read_only_restriction",
		ErrorCode:           "read_only_connection",
		ErrorMessage:        "connection is read-only",
		ActorType:           "user",
		Subject:             "alice",
		Username:            "alice",
		ClientID:            "client-1",
		Roles:               []string{"developer"},
		ConnectionID:        "conn-1",
		ConnectionName:      "logs",
		IntegrationID:       "opensearch",
		IntegrationCategory: "search",
		IntegrationType:     "opensearch",
		Provider:            "opensearch",
		OperationID:         "indices.create",
		OperationName:       "indices.create",
		OperationCategory:   OperationCategoryMutation,
		Resource:            "/newindex",
		Action:              ActionWrite,
		Class:               "MUTATION",
		Capability:          string(authorization.CapOpenSearchIndexManage),
		AllowWrites:         false,
		QueryText:           "PUT /newindex",
		ClientIP:            "127.0.0.1",
		UserAgent:           "test-agent",
		Metadata: Metadata{
			"password": "super-secret",
			"nested":   map[string]any{"api_key": "key-123", "safe": "ok"},
			"path":     "/newindex",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ev.EventType != string(EventOperationDenied) || ev.Status != string(StatusDenied) {
		t.Fatalf("event identity = %+v", ev)
	}
	if ev.AuditSchemaVersion != SchemaVersion || ev.EventVersion != EventVersion || ev.EventID == uuid.Nil {
		t.Fatalf("schema defaults = %+v", ev)
	}
	if ev.CorrelationID != reqID.String() {
		t.Fatalf("correlation = %q", ev.CorrelationID)
	}
	if ev.Actor == nil || ev.Actor.Subject != "alice" || ev.Connection == nil || ev.Connection.Provider != "opensearch" || ev.OperationInfo == nil || ev.OperationInfo.OperationName != "indices.create" || ev.Request == nil || ev.Request.QueryText != "PUT /newindex" || ev.Authorization == nil || ev.Authorization.Allowed {
		t.Fatalf("structured blocks = %+v", ev)
	}
	if ev.ErrorKind != "read_only_restriction" || ev.ErrorCode != "read_only_connection" || ev.Error != "connection is read-only" {
		t.Fatalf("error fields = %+v", ev)
	}

	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, secret := range []string{"super-secret", "key-123"} {
		if strings.Contains(text, secret) {
			t.Fatalf("serialized event leaked secret %q: %s", secret, text)
		}
	}
	if !strings.Contains(text, "[redacted]") || !strings.Contains(text, "audit_schema_version") || !strings.Contains(text, "operation_info") {
		t.Fatalf("serialized event missing expected fields: %s", text)
	}
	if err := Validate(ev); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestValidateAndStatusNormalization(t *testing.T) {
	ev, err := BuildEvent(Input{
		EventType: EventTypeOperationExecuted, Status: Status("running"),
		OperationName: "search.execute", Protocol: "mcp",
	})
	if err != nil {
		t.Fatal(err)
	}
	if ev.Status != string(StatusPending) {
		t.Fatalf("running status normalized to %q, want pending", ev.Status)
	}
	if err := Validate(ev); err != nil {
		t.Fatal(err)
	}
	if err := Validate(Event{}); err == nil {
		t.Fatal("empty event should fail validation")
	}
	bad := ev
	bad.Status = "bogus"
	if err := Validate(bad); err == nil {
		t.Fatal("invalid status should fail validation")
	}
}

func TestRecorderPublishesAndPersistsWithEnrichment(t *testing.T) {
	publisher := &recordingPublisher{}
	calls := 0
	persister := persisterFunc(func(_ context.Context, ev Event) error {
		calls++
		if ev.Extended["deployment"] != "test" {
			return errors.New("missing enrichment")
		}
		return nil
	})
	recorder := NewRecorder(
		[]Publisher{publisher},
		[]Persister{persister},
		MetadataEnricher{Deployment: "test"},
	)
	ev, err := recorder.Record(context.Background(), Input{
		EventType: EventTypeOperationExecuted, Status: StatusSuccess,
		OperationName: "search.execute", Protocol: "mcp",
		ActorType: "service_account", Subject: "svc", ClientID: "client",
	})
	if err != nil {
		t.Fatal(err)
	}
	if ev.EventID == uuid.Nil || len(publisher.events) != 1 || calls != 1 {
		t.Fatalf("recorder results: event=%+v published=%d persisted=%d", ev, len(publisher.events), calls)
	}
	if _, err := recorder.Record(context.Background(), Input{}); err == nil {
		t.Fatal("recorder should reject invalid input")
	}
	failing := NewRecorder(nil, []Persister{failingPersister{}})
	if _, err := failing.Record(context.Background(), Input{EventType: EventTypeOperationExecuted, OperationName: "x", Status: StatusSuccess}); err == nil {
		t.Fatal("persistence errors must be returned")
	}
}

type persisterFunc func(context.Context, Event) error

func (f persisterFunc) Persist(ctx context.Context, ev Event) error { return f(ctx, ev) }

func TestMemoryPersisterBoundsAndOrdersNewestFirst(t *testing.T) {
	mem := NewMemoryPersister(2)
	for _, name := range []string{"one", "two", "three"} {
		ev, err := BuildEvent(Input{EventType: EventTypeOperationExecuted, Status: StatusSuccess, OperationName: name})
		if err != nil {
			t.Fatal(err)
		}
		if err := mem.Persist(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
	}
	events := mem.List()
	if len(events) != 2 || events[0].Operation != "three" || events[1].Operation != "two" {
		t.Fatalf("memory persister = %+v", events)
	}
}

func TestDeniedEventHelperAndAuthorizationConversion(t *testing.T) {
	decision := authorization.Evaluator{}.Evaluate(context.Background(), authorization.Request{
		Principal:  authorization.Principal{Authenticated: true, Scopes: map[string]bool{string(authorization.CapOpenSearchDocumentWrite): true}},
		Capability: authorization.CapOpenSearchDocumentWrite,
		Resource:   authorization.Resource{ConnectionID: "c1", AccessLevel: authorization.AccessWrite, Enabled: true, AllowWrites: false},
	})
	if decision.Allowed {
		t.Fatal("expected denied decision")
	}
	info := AuthorizationFromDecision(decision)
	if info.Decision != "denied" || info.ConfiguredAccessMode != "read_only" || !info.Mutating || info.ErrorCode != "read_only_connection" {
		t.Fatalf("authorization info = %+v", info)
	}
	ev := NewDeniedEvent(Input{OperationName: "indices.create", Class: "MUTATION", AllowWrites: false, Authorization: info})
	if ev.EventType != string(EventOperationDenied) || ev.Status != string(StatusDenied) {
		t.Fatalf("denied event = %+v", ev)
	}
}

func TestSanitizeRedactsPayloadSecrets(t *testing.T) {
	ev := NewDeniedEvent(Input{
		OperationName: "connect",
		Payload:       "https://user:secret@example.com password=topsecret keep-me",
		ErrorMessage:  "token=abc failed",
	})
	if strings.Contains(ev.Request.Payload, "secret") || strings.Contains(ev.Request.Payload, "topsecret") {
		t.Fatalf("payload leaked secret: %q", ev.Request.Payload)
	}
	if strings.Contains(ev.ErrorMessage, "abc") {
		t.Fatalf("error message leaked token: %q", ev.ErrorMessage)
	}
	if !strings.Contains(ev.Request.Payload, "keep-me") {
		t.Fatalf("safe payload content removed: %q", ev.Request.Payload)
	}
}
