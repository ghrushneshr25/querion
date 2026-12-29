package activity

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ghrushneshr25/querion/internal/common/audit"
	"github.com/ghrushneshr25/querion/internal/platform"
	"github.com/google/uuid"
)

// Recorder is the subset of activity recording used by MCP tool handlers.
// *platform.App and *Store both implement it.
type Recorder interface {
	StartExecution(ctx context.Context, actor platform.Actor, requestID uuid.UUID, protocol, connectionID, connectionName, databaseName, operationType, sql string) (uuid.UUID, error)
	FinishExecution(ctx context.Context, id uuid.UUID, fin platform.ExecutionFinish) error
	RecordDeniedExecution(ctx context.Context, actor platform.Actor, requestID uuid.UUID, protocol, connectionID, connectionName, operationType, sql, errorCode, errorDetails string) (uuid.UUID, error)
	AppendAudit(ctx context.Context, ev platform.AuditEvent) error
}

type ctxKey int

const ctxRecorder ctxKey = iota + 1

// WithRecorder attaches a recorder to ctx for non-platform Personal mode.
func WithRecorder(ctx context.Context, r Recorder) context.Context {
	return context.WithValue(ctx, ctxRecorder, r)
}

// FromContext returns the Personal activity recorder attached to ctx.
func FromContext(ctx context.Context) (Recorder, bool) {
	r, ok := ctx.Value(ctxRecorder).(Recorder)
	return r, ok && r != nil
}

type fileData struct {
	Requests   []platform.RequestRecord   `json:"requests"`
	Executions []platform.ExecutionRecord `json:"executions"`
	Audits     []platform.AuditEvent      `json:"audits"`
}

// Store is a database-backed activity log for Personal edition.
type Store struct {
	mu              sync.Mutex
	backend         backend
	instance        uuid.UUID
	queryTextMode   platform.QueryTextMode
	slowThresholdMS int
	requests        []platform.RequestRecord
	executions      []platform.ExecutionRecord
	audits          []platform.AuditEvent
}

const (
	maxRequests   = 2000
	maxExecutions = 5000
	maxAudits     = 5000
)

func newStore(b backend) (*Store, error) {
	if b == nil {
		b = memoryBackend{}
	}
	s := &Store{
		backend:         b,
		instance:        uuid.New(),
		queryTextMode:   platform.QueryTextFull,
		slowThresholdMS: 1000,
	}
	data, err := b.Load()
	if err != nil {
		return nil, err
	}
	s.requests = append(s.requests, data.Requests...)
	s.executions = append(s.executions, data.Executions...)
	s.audits = append(s.audits, data.Audits...)
	return s, nil
}

// Open opens the SQLite-backed Personal activity database at path. An empty
// path creates an in-memory store (used by tests).
func Open(path string) (*Store, error) {
	if path == "" {
		return newStore(memoryBackend{})
	}
	b, err := openSQLiteBackend(path)
	if err != nil {
		return nil, err
	}
	s, err := newStore(b)
	if err != nil {
		_ = b.Close()
		return nil, err
	}
	return s, nil
}

// OpenPostgres opens the PostgreSQL-backed Personal activity store.
func OpenPostgres(ctx context.Context, dsn string) (*Store, error) {
	b, err := openPostgresBackend(ctx, dsn)
	if err != nil {
		return nil, err
	}
	s, err := newStore(b)
	if err != nil {
		_ = b.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the underlying database connection.
func (s *Store) Close() error {
	if s == nil || s.backend == nil {
		return nil
	}
	return s.backend.Close()
}

// ImportLegacyJSON migrates activity records from the old JSON file when the
// database is still empty.
func (s *Store) ImportLegacyJSON(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var data fileData
	if err := json.Unmarshal(raw, &data); err != nil {
		return fmt.Errorf("parse legacy activity log: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.requests)+len(s.executions)+len(s.audits) > 0 {
		return nil
	}
	s.requests = append(s.requests, data.Requests...)
	s.executions = append(s.executions, data.Executions...)
	s.audits = append(s.audits, data.Audits...)
	s.trimLocked()
	for i := range s.executions {
		if err := s.backend.UpsertRequest(s.requestsForExecutionLocked(&s.executions[i])); err != nil {
			return err
		}
		if err := s.backend.UpsertExecution(s.executions[i]); err != nil {
			return err
		}
	}
	for i := range s.requests {
		if err := s.backend.UpsertRequest(s.requests[i]); err != nil {
			return err
		}
	}
	for i := range s.audits {
		if err := s.backend.UpsertAudit(s.audits[i]); err != nil {
			return err
		}
	}
	return nil
}

// SetQueryTextMode updates the query text capture mode.
func (s *Store) SetQueryTextMode(mode string) {
	m := platform.QueryTextMode(strings.ToLower(strings.TrimSpace(mode)))
	if m != platform.QueryTextFull && m != platform.QueryTextRedacted && m != platform.QueryTextDisabled {
		return
	}
	s.mu.Lock()
	s.queryTextMode = m
	s.mu.Unlock()
}

// SetSlowQueryThresholdMS updates the slow query threshold.
func (s *Store) SetSlowQueryThresholdMS(ms int) {
	if ms <= 0 {
		return
	}
	s.mu.Lock()
	s.slowThresholdMS = ms
	s.mu.Unlock()
}

// SlowQueryThresholdMS returns the configured slow query threshold.
func (s *Store) SlowQueryThresholdMS() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.slowThresholdMS
}

func (s *Store) trimLocked() {
	if excess := len(s.requests) - maxRequests; excess > 0 {
		for i := 0; i < excess; i++ {
			_ = s.backend.DeleteRequest(s.requests[i].RequestID.String())
		}
		s.requests = append([]platform.RequestRecord(nil), s.requests[excess:]...)
	}
	if excess := len(s.executions) - maxExecutions; excess > 0 {
		for i := 0; i < excess; i++ {
			_ = s.backend.DeleteExecution(s.executions[i].ExecutionID.String())
		}
		s.executions = append([]platform.ExecutionRecord(nil), s.executions[excess:]...)
	}
	if excess := len(s.audits) - maxAudits; excess > 0 {
		for i := 0; i < excess; i++ {
			_ = s.backend.DeleteAudit(s.audits[i].EventID.String())
		}
		s.audits = append([]platform.AuditEvent(nil), s.audits[excess:]...)
	}
}

// ensureRequestLocked guarantees the execution's request_id satisfies the
// shared requests foreign key when no matching request row exists.
func (s *Store) ensureRequestLocked(requestID uuid.UUID, protocol string, actor platform.Actor, now time.Time) (platform.RequestRecord, bool, error) {
	if requestID == uuid.Nil {
		requestID = uuid.New()
	}
	for i := range s.requests {
		if s.requests[i].RequestID == requestID {
			return platform.RequestRecord{}, false, nil
		}
	}
	actorType := string(actor.Type)
	if actorType != "user" && actorType != "service_account" {
		actorType = "service_account"
	}
	rec := platform.RequestRecord{
		RequestID: requestID, StartedAt: now, Protocol: protocol, Operation: "mcp",
		ActorType: actorType, Subject: actor.Subject, ClientID: actor.ClientID,
		InstanceID: s.instance, Status: "success", CompletedAt: &now,
	}
	zero := int64(0)
	rec.DurationMS = &zero
	s.requests = append(s.requests, rec)
	s.trimLocked()
	return rec, true, s.backend.UpsertRequest(rec)
}

func (s *Store) requestsForExecutionLocked(e *platform.ExecutionRecord) platform.RequestRecord {
	for i := range s.requests {
		if s.requests[i].RequestID == e.RequestID {
			return s.requests[i]
		}
	}
	now := e.StartedAt
	actorType := e.ActorType
	if actorType == "" {
		actorType = "service_account"
	}
	rec := platform.RequestRecord{
		RequestID: e.RequestID, StartedAt: now, Protocol: e.Protocol, Operation: "mcp",
		ActorType: actorType, Subject: e.Subject, ClientID: e.ClientID,
		InstanceID: s.instance, Status: "success", CompletedAt: &now,
	}
	zero := int64(0)
	rec.DurationMS = &zero
	s.requests = append(s.requests, rec)
	return rec
}

// StartRequest records an in-progress request.
func (s *Store) StartRequest(_ context.Context, protocol, operation, endpoint string, meta platform.AuthMeta) (uuid.UUID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	id := uuid.New()
	rec := platform.RequestRecord{
		RequestID: id, StartedAt: now, Protocol: protocol, Operation: operation,
		Endpoint: endpoint, ActorType: "anonymous", ClientID: meta.ClientID,
		InstanceID: s.instance, SourceIP: meta.SourceIP, UserAgent: meta.UserAgent,
		Status: "in_progress",
	}
	s.requests = append(s.requests, rec)
	s.trimLocked()
	if err := s.backend.UpsertRequest(rec); err != nil {
		return id, err
	}
	return id, nil
}

// FinishRequest completes a recorded request.
func (s *Store) FinishRequest(_ context.Context, id uuid.UUID, actor platform.Actor, status string, httpStatus int, connectionID, errorCode, errorDetails string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.requests {
		r := &s.requests[i]
		if r.RequestID != id {
			continue
		}
		now := time.Now().UTC()
		duration := now.Sub(r.StartedAt).Milliseconds()
		if duration < 0 {
			duration = 0
		}
		r.CompletedAt = &now
		r.DurationMS = &duration
		at := actor.Type
		if at == "" || at == platform.ActorAnonymous {
			at = platform.ActorAnonymous
			r.Subject = ""
			r.ClientID = ""
		} else {
			r.Subject = actor.Subject
			if actor.ClientID != "" {
				r.ClientID = actor.ClientID
			}
		}
		r.ActorType = string(at)
		if status != "" {
			if status == "timeout" {
				status = "cancelled"
			}
			r.Status = status
		}
		if httpStatus > 0 {
			hs := httpStatus
			r.HTTPStatus = &hs
		}
		if connectionID != "" {
			r.ConnectionID = connectionID
		}
		r.ErrorCode = errorCode
		r.ErrorDetails = errorDetails
		rec := *r
		return s.backend.UpsertRequest(rec)
	}
	return nil
}

// StartExecution records a running query execution.
func (s *Store) StartExecution(_ context.Context, actor platform.Actor, requestID uuid.UUID, protocol, connectionID, connectionName, databaseName, operationType, sql string) (uuid.UUID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	text, applied := platform.RedactQueryText(sql, s.queryTextMode)
	fp := platform.FingerprintOperation(operationType, sql)
	if strings.TrimSpace(sql) != "" && !strings.HasPrefix(operationType, "schema:") {
		fp = platform.FingerprintSQL(sql)
	}
	id := uuid.New()
	actorType := string(actor.Type)
	if actorType != "user" && actorType != "service_account" {
		actorType = "service_account"
	}
	now := time.Now().UTC()
	if requestID == uuid.Nil {
		requestID = uuid.New()
	}
	if _, _, err := s.ensureRequestLocked(requestID, protocol, actor, now); err != nil {
		return uuid.Nil, err
	}
	rec := platform.ExecutionRecord{
		ExecutionID: id, RequestID: requestID, StartedAt: now, Protocol: protocol,
		ActorType: actorType, Subject: actor.Subject, ClientID: actor.ClientID, InstanceID: s.instance,
		ConnectionID: connectionID, ConnectionName: connectionName, DatabaseName: databaseName,
		OperationType: operationType, QueryText: text, QueryFingerprint: fp, FingerprintVersion: 1,
		RedactionApplied: applied, Status: "running",
	}
	s.executions = append(s.executions, rec)
	s.trimLocked()
	if err := s.backend.UpsertExecution(rec); err != nil {
		return id, err
	}
	return id, nil
}

// FinishExecution completes a recorded execution.
func (s *Store) FinishExecution(_ context.Context, id uuid.UUID, fin platform.ExecutionFinish) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.executions {
		e := &s.executions[i]
		if e.ExecutionID != id {
			continue
		}
		now := time.Now().UTC()
		duration := now.Sub(e.StartedAt).Milliseconds()
		if duration < 0 {
			duration = 0
		}
		e.CompletedAt = &now
		e.DurationMS = &duration
		if fin.Status != "" {
			e.Status = fin.Status
		} else {
			e.Status = "success"
		}
		e.RowsReturned = fin.RowsReturned
		e.RowsAffected = fin.RowsAffected
		e.ErrorCode = fin.ErrorCode
		e.ErrorDetails = fin.ErrorDetails
		e.TimedOut = fin.TimedOut
		e.Cancelled = fin.Cancelled
		if len(fin.Metadata) > 0 {
			e.Metadata = append(json.RawMessage(nil), fin.Metadata...)
		}
		rec := *e
		return s.backend.UpsertExecution(rec)
	}
	return nil
}

// RecordDeniedExecution records a denied execution.
func (s *Store) RecordDeniedExecution(_ context.Context, actor platform.Actor, requestID uuid.UUID, protocol, connectionID, connectionName, operationType, sql, errorCode, errorDetails string) (uuid.UUID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	text, applied := platform.RedactQueryText(sql, s.queryTextMode)
	fp := platform.FingerprintOperation(operationType, sql)
	if strings.TrimSpace(sql) != "" && !strings.HasPrefix(operationType, "schema:") {
		fp = platform.FingerprintSQL(sql)
	}
	now := time.Now().UTC()
	zero := int64(0)
	id := uuid.New()
	actorType := string(actor.Type)
	if actorType != "user" && actorType != "service_account" {
		actorType = "service_account"
	}
	if requestID == uuid.Nil {
		requestID = uuid.New()
	}
	if _, _, err := s.ensureRequestLocked(requestID, protocol, actor, now); err != nil {
		return uuid.Nil, err
	}
	rec := platform.ExecutionRecord{
		ExecutionID: id, RequestID: requestID, StartedAt: now, CompletedAt: &now, DurationMS: &zero,
		Protocol: protocol, ActorType: actorType, Subject: actor.Subject, ClientID: actor.ClientID,
		InstanceID: s.instance, ConnectionID: connectionID, ConnectionName: connectionName,
		OperationType: operationType, QueryText: text, QueryFingerprint: fp, FingerprintVersion: 1,
		RedactionApplied: applied, Status: "denied", ErrorCode: errorCode, ErrorDetails: errorDetails,
	}
	s.executions = append(s.executions, rec)
	s.trimLocked()
	if err := s.backend.UpsertExecution(rec); err != nil {
		return id, err
	}
	return id, nil
}

// AppendAudit appends an audit event.
func (s *Store) AppendAudit(_ context.Context, ev platform.AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ev.EventID == uuid.Nil {
		ev.EventID = uuid.New()
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	if ev.InstanceID == uuid.Nil {
		ev.InstanceID = s.instance
	}
	if ev.ActorType == "" {
		ev.ActorType = "service_account"
		ev.Subject = "system"
		ev.ClientID = "querion"
	}
	ev = audit.Normalize(ev)
	if len(ev.Metadata) == 0 {
		ev.Metadata = json.RawMessage(`{}`)
	}
	s.audits = append(s.audits, ev)
	s.trimLocked()
	return s.backend.UpsertAudit(ev)
}

func normalizeFilter(f platform.RequestFilter) platform.RequestFilter {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	now := time.Now().UTC()
	if f.To == nil {
		f.To = &now
	}
	if f.From == nil {
		from := now.Add(-24 * time.Hour)
		f.From = &from
	}
	return f
}

func encodeCursor(t time.Time, id uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d|%s", t.UTC().UnixNano(), id.String())))
}

func decodeCursor(cursor string) (time.Time, uuid.UUID, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 {
		return time.Time{}, uuid.Nil, errors.New("invalid cursor")
	}
	var ns int64
	if _, err := fmt.Sscanf(parts[0], "%d", &ns); err != nil {
		return time.Time{}, uuid.Nil, err
	}
	id, err := uuid.Parse(parts[1])
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	return time.Unix(0, ns).UTC(), id, nil
}

func inRange(t time.Time, f platform.RequestFilter) bool {
	if f.From != nil && t.Before(*f.From) {
		return false
	}
	if f.To != nil && t.After(*f.To) {
		return false
	}
	return true
}

func eqFold(a, b string) bool {
	if b == "" {
		return true
	}
	return strings.EqualFold(a, b)
}

// ListRequests returns filtered requests newest first.
func (s *Store) ListRequests(f platform.RequestFilter) (platform.Page[platform.RequestRecord], error) {
	f = normalizeFilter(f)
	s.mu.Lock()
	items := append([]platform.RequestRecord(nil), s.requests...)
	s.mu.Unlock()
	out := platform.Page[platform.RequestRecord]{Items: []platform.RequestRecord{}}
	var cursorTime time.Time
	var cursorID uuid.UUID
	hasCursor := false
	if f.Cursor != "" {
		t, id, err := decodeCursor(f.Cursor)
		if err != nil {
			return out, errors.New("invalid cursor")
		}
		cursorTime, cursorID, hasCursor = t, id, true
	}
	filtered := make([]platform.RequestRecord, 0, len(items))
	for _, r := range items {
		if !inRange(r.StartedAt, f) ||
			(f.Subject != "" && r.Subject != f.Subject) ||
			(f.ClientID != "" && r.ClientID != f.ClientID) ||
			(f.ConnectionID != "" && r.ConnectionID != f.ConnectionID) ||
			(f.Operation != "" && r.Operation != f.Operation) ||
			(f.Status != "" && !eqFold(r.Status, f.Status)) ||
			(f.Protocol != "" && !eqFold(r.Protocol, f.Protocol)) ||
			(f.ToolName != "" && r.ToolName != f.ToolName) ||
			(f.ActorType != "" && !eqFold(r.ActorType, f.ActorType)) ||
			(f.RequestID != "" && r.RequestID.String() != f.RequestID) {
			continue
		}
		filtered = append(filtered, r)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if !filtered[i].StartedAt.Equal(filtered[j].StartedAt) {
			return filtered[i].StartedAt.After(filtered[j].StartedAt)
		}
		return filtered[i].RequestID.String() > filtered[j].RequestID.String()
	})
	for _, r := range filtered {
		if hasCursor {
			if r.StartedAt.After(cursorTime) || (r.StartedAt.Equal(cursorTime) && r.RequestID.String() >= cursorID.String()) {
				continue
			}
		}
		if len(out.Items) == f.Limit {
			last := out.Items[len(out.Items)-1]
			out.NextCursor = encodeCursor(last.StartedAt, last.RequestID)
			return out, nil
		}
		out.Items = append(out.Items, r)
	}
	return out, nil
}

// ListExecutions returns filtered executions newest first.
func (s *Store) ListExecutions(f platform.RequestFilter) (platform.Page[platform.ExecutionRecord], error) {
	f = normalizeFilter(f)
	s.mu.Lock()
	items := append([]platform.ExecutionRecord(nil), s.executions...)
	s.mu.Unlock()
	out := platform.Page[platform.ExecutionRecord]{Items: []platform.ExecutionRecord{}}
	var cursorTime time.Time
	var cursorID uuid.UUID
	hasCursor := false
	if f.Cursor != "" {
		t, id, err := decodeCursor(f.Cursor)
		if err != nil {
			return out, errors.New("invalid cursor")
		}
		cursorTime, cursorID, hasCursor = t, id, true
	}
	filtered := make([]platform.ExecutionRecord, 0, len(items))
	for _, e := range items {
		if !inRange(e.StartedAt, f) ||
			(f.Subject != "" && e.Subject != f.Subject) ||
			(f.ClientID != "" && e.ClientID != f.ClientID) ||
			(f.ConnectionID != "" && e.ConnectionID != f.ConnectionID) ||
			(f.Status != "" && !eqFold(e.Status, f.Status)) ||
			(f.Operation != "" && e.OperationType != f.Operation) ||
			(f.ToolName != "" && e.OperationType != f.ToolName) ||
			(f.ActorType != "" && !eqFold(e.ActorType, f.ActorType)) ||
			(f.RequestID != "" && e.RequestID.String() != f.RequestID) ||
			(f.ExecutionID != "" && e.ExecutionID.String() != f.ExecutionID) ||
			(f.QueryFingerprint != "" && e.QueryFingerprint != f.QueryFingerprint) {
			continue
		}
		filtered = append(filtered, e)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if !filtered[i].StartedAt.Equal(filtered[j].StartedAt) {
			return filtered[i].StartedAt.After(filtered[j].StartedAt)
		}
		return filtered[i].ExecutionID.String() > filtered[j].ExecutionID.String()
	})
	for _, e := range filtered {
		if hasCursor {
			if e.StartedAt.After(cursorTime) || (e.StartedAt.Equal(cursorTime) && e.ExecutionID.String() >= cursorID.String()) {
				continue
			}
		}
		if len(out.Items) == f.Limit {
			last := out.Items[len(out.Items)-1]
			out.NextCursor = encodeCursor(last.StartedAt, last.ExecutionID)
			return out, nil
		}
		out.Items = append(out.Items, e)
	}
	return out, nil
}

// GetRequest returns one request and its linked executions.
func (s *Store) GetRequest(id uuid.UUID) (*platform.RequestRecord, []platform.ExecutionRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found *platform.RequestRecord
	for i := range s.requests {
		if s.requests[i].RequestID == id {
			cp := s.requests[i]
			found = &cp
			break
		}
	}
	if found == nil {
		return nil, nil, errors.New("request not found")
	}
	execs := []platform.ExecutionRecord{}
	for i := range s.executions {
		if s.executions[i].RequestID == id {
			execs = append(execs, s.executions[i])
		}
	}
	return found, execs, nil
}

// GetExecution returns one execution.
func (s *Store) GetExecution(id uuid.UUID) (*platform.ExecutionRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.executions {
		if s.executions[i].ExecutionID == id {
			cp := s.executions[i]
			return &cp, nil
		}
	}
	return nil, errors.New("execution not found")
}

// ListAudit returns filtered audit events newest first.
func (s *Store) ListAudit(f platform.RequestFilter) (platform.Page[platform.AuditEvent], error) {
	f = normalizeFilter(f)
	s.mu.Lock()
	items := append([]platform.AuditEvent(nil), s.audits...)
	s.mu.Unlock()
	out := platform.Page[platform.AuditEvent]{Items: []platform.AuditEvent{}}
	var cursorTime time.Time
	var cursorID uuid.UUID
	hasCursor := false
	if f.Cursor != "" {
		t, id, err := decodeCursor(f.Cursor)
		if err != nil {
			return out, errors.New("invalid cursor")
		}
		cursorTime, cursorID, hasCursor = t, id, true
	}
	filtered := make([]platform.AuditEvent, 0, len(items))
	for _, ev := range items {
		if !inRange(ev.Timestamp, f) ||
			(f.Subject != "" && ev.Subject != f.Subject) ||
			(f.ClientID != "" && ev.ClientID != f.ClientID) ||
			(f.EventType != "" && !eqFold(ev.EventType, f.EventType)) ||
			(len(f.EventTypes) > 0 && !containsFold(f.EventTypes, ev.EventType)) ||
			(f.Operation != "" && ev.Operation != f.Operation) ||
			(f.Status != "" && !eqFold(ev.Status, f.Status)) ||
			(f.ConnectionID != "" && ev.ConnectionID != f.ConnectionID) ||
			(f.ActorType != "" && !eqFold(ev.ActorType, f.ActorType)) ||
			(f.RequestID != "" && (ev.RequestID == nil || ev.RequestID.String() != f.RequestID)) ||
			(f.ExecutionID != "" && (ev.ExecutionID == nil || ev.ExecutionID.String() != f.ExecutionID)) {
			continue
		}
		filtered = append(filtered, ev)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if !filtered[i].Timestamp.Equal(filtered[j].Timestamp) {
			return filtered[i].Timestamp.After(filtered[j].Timestamp)
		}
		return filtered[i].EventID.String() > filtered[j].EventID.String()
	})
	for _, ev := range filtered {
		if hasCursor {
			if ev.Timestamp.After(cursorTime) || (ev.Timestamp.Equal(cursorTime) && ev.EventID.String() >= cursorID.String()) {
				continue
			}
		}
		if len(out.Items) == f.Limit {
			last := out.Items[len(out.Items)-1]
			out.NextCursor = encodeCursor(last.Timestamp, last.EventID)
			return out, nil
		}
		out.Items = append(out.Items, ev)
	}
	return out, nil
}

func containsFold(list []string, v string) bool {
	for _, item := range list {
		if strings.EqualFold(item, v) {
			return true
		}
	}
	return false
}

// Overview aggregates activity counts for the Personal dashboard.
type Overview struct {
	TotalConnections       int              `json:"total_connections"`
	HealthyConnections     int              `json:"healthy_connections"`
	UnhealthyConnections   int              `json:"unhealthy_connections"`
	UnknownConnections     int              `json:"unknown_connections"`
	TotalRequests          int64            `json:"total_requests"`
	FailedRequests         int64            `json:"failed_requests"`
	DeniedRequests         int64            `json:"denied_requests"`
	DeniedOperations       int64            `json:"denied_operations"`
	TotalExecutions        int64            `json:"total_executions"`
	FailedExecutions       int64            `json:"failed_executions"`
	DeniedExecutions       int64            `json:"denied_executions"`
	SlowQueries            int64            `json:"slow_queries"`
	AvgRequestDurationMS   *int64           `json:"avg_request_duration_ms,omitempty"`
	AvgExecutionDurationMS *int64           `json:"avg_execution_duration_ms,omitempty"`
	ActiveUsers            int64            `json:"active_users"`
	ActiveServiceAccounts  int64            `json:"active_service_accounts"`
	RecentActivity         []map[string]any `json:"recent_activity"`
}

// Overview computes Personal activity metrics in the filter range.
func (s *Store) Overview(f platform.RequestFilter, thresholdMS int) Overview {
	f = normalizeFilter(f)
	if thresholdMS <= 0 {
		s.mu.Lock()
		thresholdMS = s.slowThresholdMS
		s.mu.Unlock()
	}
	ov := Overview{RecentActivity: []map[string]any{}}
	type activityItem struct {
		at    time.Time
		value map[string]any
	}
	var recent []activityItem
	users := map[string]struct{}{}
	services := map[string]struct{}{}

	s.mu.Lock()
	requests := append([]platform.RequestRecord(nil), s.requests...)
	executions := append([]platform.ExecutionRecord(nil), s.executions...)
	audits := append([]platform.AuditEvent(nil), s.audits...)
	s.mu.Unlock()

	var reqDurationSum int64
	var reqDurationCount int64
	for _, r := range requests {
		if !inRange(r.StartedAt, f) {
			continue
		}
		ov.TotalRequests++
		if r.Status == "failure" || r.Status == "cancelled" || r.Status == "timeout" {
			ov.FailedRequests++
		}
		if r.Status == "denied" {
			ov.DeniedRequests++
			ov.DeniedOperations++
		}
		if r.DurationMS != nil {
			reqDurationSum += *r.DurationMS
			reqDurationCount++
		}
		if r.ActorType == "user" && r.Subject != "" {
			users[r.Subject] = struct{}{}
		}
		if r.ActorType == "service_account" && r.Subject != "" {
			services[r.Subject] = struct{}{}
		}
		recent = append(recent, activityItem{at: r.StartedAt, value: map[string]any{
			"type": "request", "request_id": r.RequestID, "id": r.RequestID, "started_at": r.StartedAt,
			"timestamp": r.StartedAt, "operation": r.Operation, "endpoint": r.Endpoint, "status": r.Status,
			"actor_type": r.ActorType, "subject": r.Subject, "client_id": r.ClientID,
			"connection_id": r.ConnectionID,
			"duration_ms":   r.DurationMS, "protocol": r.Protocol,
		}})
	}
	if reqDurationCount > 0 {
		avg := reqDurationSum / reqDurationCount
		ov.AvgRequestDurationMS = &avg
	}
	var execDurationSum int64
	var execDurationCount int64
	for _, e := range executions {
		if !inRange(e.StartedAt, f) {
			continue
		}
		ov.TotalExecutions++
		if e.Status == "failure" || e.Status == "timeout" || e.Status == "cancelled" {
			ov.FailedExecutions++
		}
		if e.Status == "denied" {
			ov.DeniedExecutions++
		}
		if e.DurationMS != nil {
			execDurationSum += *e.DurationMS
			execDurationCount++
			if *e.DurationMS >= int64(thresholdMS) {
				ov.SlowQueries++
			}
		}
		if e.ActorType == "user" && e.Subject != "" {
			users[e.Subject] = struct{}{}
		}
		if e.ActorType == "service_account" && e.Subject != "" {
			services[e.Subject] = struct{}{}
		}
		op := e.OperationType
		recent = append(recent, activityItem{at: e.StartedAt, value: map[string]any{
			"type": "execution", "execution_id": e.ExecutionID, "id": e.ExecutionID,
			"request_id": e.RequestID, "started_at": e.StartedAt, "timestamp": e.StartedAt,
			"operation": op, "operation_type": op, "status": e.Status, "actor_type": e.ActorType,
			"subject": e.Subject, "client_id": e.ClientID, "connection_id": e.ConnectionID,
			"connection_name": e.ConnectionName, "duration_ms": e.DurationMS, "protocol": e.Protocol,
		}})
	}
	if execDurationCount > 0 {
		avg := execDurationSum / execDurationCount
		ov.AvgExecutionDurationMS = &avg
	}
	for _, ev := range audits {
		if !inRange(ev.Timestamp, f) {
			continue
		}
		recent = append(recent, activityItem{at: ev.Timestamp, value: map[string]any{
			"type": "audit", "event_id": ev.EventID, "id": ev.EventID, "timestamp": ev.Timestamp,
			"started_at": ev.Timestamp, "event_type": ev.EventType, "operation": ev.Operation,
			"status": ev.Status, "actor_type": ev.ActorType, "subject": ev.Subject,
			"client_id": ev.ClientID, "connection_id": ev.ConnectionID,
			"connection_name": ev.ConnectionName, "duration_ms": ev.DurationMS,
			"protocol": ev.Protocol,
		}})
	}
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].at.After(recent[j].at) })
	if len(recent) > 20 {
		recent = recent[:20]
	}
	for _, item := range recent {
		ov.RecentActivity = append(ov.RecentActivity, item.value)
	}
	ov.ActiveUsers = int64(len(users))
	ov.ActiveServiceAccounts = int64(len(services))
	return ov
}
