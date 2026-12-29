package platform

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/ghrushneshr25/querion/internal/common/audit"
	"github.com/google/uuid"
)

type AuthMeta struct {
	SourceIP  string
	UserAgent string
	Protocol  string
	ClientID  string
	RequestID *uuid.UUID
}

type ExecutionFinish struct {
	Status       string
	RowsReturned *int64
	RowsAffected *int64
	ErrorCode    string
	ErrorDetails string
	TimedOut     bool
	Cancelled    bool
	Metadata     json.RawMessage
}

type RetentionResult struct {
	RunID             uuid.UUID `json:"run_id"`
	DeletedRequests   int64     `json:"deleted_requests"`
	DeletedExecutions int64     `json:"deleted_executions"`
	DeletedAudit      int64     `json:"deleted_audit_events"`
	Batches           int       `json:"batches"`
}

// AppendAudit inserts an append-only audit event using the common audit
// schema. It implements audit.Persister and preserves compatibility with the
// original flat columns while recording normalized fields.
func (a *App) AppendAudit(ctx context.Context, ev AuditEvent) error {
	if ev.EventID == uuid.Nil {
		ev.EventID = uuid.New()
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	if ev.InstanceID == uuid.Nil {
		ev.InstanceID = a.S.Instance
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
	authRaw := json.RawMessage(`{}`)
	if ev.Authorization != nil {
		if b, err := json.Marshal(ev.Authorization); err == nil {
			authRaw = b
		}
	}
	extRaw := json.RawMessage(`{}`)
	if len(ev.Extended) > 0 {
		if b, err := json.Marshal(ev.Extended); err == nil {
			extRaw = b
		}
	}
	var reqID, execID any
	if ev.RequestID != nil {
		reqID = *ev.RequestID
	}
	if ev.ExecutionID != nil {
		execID = *ev.ExecutionID
	}
	_, err := a.S.Pool.Exec(ctx, `INSERT INTO audit_events
		(event_id, timestamp, event_type, operation, status, duration_ms, protocol, actor_type, subject, client_id,
		 instance_id, source_ip, user_agent, client_fingerprint, request_id, execution_id, connection_id, metadata,
		 audit_schema_version, event_version, correlation_id, integration_category, integration_type, provider,
		 connection_name, operation_id, operation_name, operation_category, resource, action, error_code,
		 error_message, "authorization", extended)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,NULLIF($12,'')::inet,$13,$14,$15,$16,NULLIF($17,''),$18,
		 $19,$20,NULLIF($21,''),NULLIF($22,''),NULLIF($23,''),NULLIF($24,''),NULLIF($25,''),NULLIF($26,''),
		 NULLIF($27,''),NULLIF($28,''),NULLIF($29,''),NULLIF($30,''),NULLIF($31,''),NULLIF($32,''),$33,$34)`,
		ev.EventID, ev.Timestamp, ev.EventType, ev.Operation, ev.Status, ev.DurationMS, ev.Protocol,
		ev.ActorType, ev.Subject, ev.ClientID, ev.InstanceID, ev.SourceIP, ev.UserAgent, ev.ClientFingerprint,
		reqID, execID, ev.ConnectionID, ev.Metadata,
		ev.AuditSchemaVersion, ev.EventVersion, ev.CorrelationID, ev.IntegrationCategory, ev.IntegrationType, ev.Provider,
		ev.ConnectionName, ev.OperationID, ev.OperationName, ev.OperationCategory, ev.Resource, ev.Action, ev.ErrorCode,
		ev.ErrorMessage, authRaw, extRaw)
	return err
}

// Persist implements the common audit.Persister interface.
func (a *App) Persist(ctx context.Context, ev audit.Event) error {
	return a.AppendAudit(ctx, ev)
}

func (a *App) AuditActor(ctx context.Context, actor Actor, protocol, eventType, operation, status, requestID string, connectionID, metadata string) {
	var req *uuid.UUID
	if requestID != "" {
		if id, err := uuid.Parse(requestID); err == nil {
			req = &id
		}
	}
	at := string(actor.Type)
	subject := actor.Subject
	client := actor.ClientID
	if at == "" || at == "anonymous" {
		at = "service_account"
		subject = "anonymous"
		client = "anonymous"
	}
	ev := AuditEvent{
		EventType: eventType, Operation: operation, Status: status, Protocol: protocol,
		ActorType: at, Subject: subject, ClientID: client, RequestID: req, ConnectionID: connectionID,
	}
	if metadata != "" {
		if json.Valid([]byte(metadata)) {
			ev.Metadata = json.RawMessage(metadata)
		} else {
			b, _ := json.Marshal(map[string]string{"detail": metadata})
			ev.Metadata = b
		}
	}
	if err := a.AppendAudit(ctx, ev); err != nil {
		// Callers for mandatory events check returned errors via AppendAudit directly;
		// this helper is for secondary/observational events.
		return
	}
}

// StartRequest creates a request history row and returns its correlation ID.
func (a *App) StartRequest(ctx context.Context, protocol, operation, endpoint string, meta AuthMeta) (uuid.UUID, error) {
	id := uuid.New()
	now := time.Now().UTC()
	_, err := a.S.Pool.Exec(ctx, `INSERT INTO requests
		(request_id, started_at, protocol, operation, endpoint, actor_type, client_id, instance_id, source_ip, user_agent, status)
		VALUES($1,$2,$3,$4,NULLIF($5,''),'anonymous',NULLIF($6,''),$7,NULLIF($8,'')::inet,$9,'in_progress')`,
		id, now, protocol, operation, endpoint, meta.ClientID, a.S.Instance, meta.SourceIP, meta.UserAgent)
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

// FinishRequest updates request completion state and actor metadata.
func (a *App) FinishRequest(ctx context.Context, id uuid.UUID, actor Actor, status string, httpStatus int, connectionID, errorCode, errorDetails string) error {
	if actor.Type == "" || actor.Type == ActorAnonymous {
		actor.Type = ActorAnonymous
		actor.Subject = ""
		actor.ClientID = ""
	}
	var subject, client any
	if actor.Subject != "" {
		subject = actor.Subject
	}
	if actor.ClientID != "" {
		client = actor.ClientID
	}
	var hs any
	if httpStatus > 0 {
		hs = httpStatus
	}
	_, err := a.S.Pool.Exec(ctx, `UPDATE requests SET
		completed_at=now(), duration_ms=GREATEST(0, (extract(epoch FROM (now() - started_at)) * 1000)::bigint),
		actor_type=$2, subject=$3, client_id=$4, status=$5, http_status=$6,
		connection_id=COALESCE(NULLIF($7,''), connection_id), error_code=NULLIF($8,''), error_details=NULLIF($9,'')
		WHERE request_id=$1`,
		id, string(actor.Type), subject, client, status, hs, connectionID, errorCode, errorDetails)
	return err
}

// StartExecution inserts a running query execution before target DB access.
func (a *App) StartExecution(ctx context.Context, actor Actor, requestID uuid.UUID, protocol, connectionID, connectionName, databaseName, operationType, sql string) (uuid.UUID, error) {
	mode := QueryTextFull
	if settings, err := a.GetSettings(ctx); err == nil {
		mode = QueryTextMode(settings.QueryTextMode)
	}
	text, applied := RedactQueryText(sql, mode)
	fp := FingerprintOperation(operationType, sql)
	if strings.TrimSpace(sql) != "" && !strings.HasPrefix(operationType, "schema:") {
		fp = FingerprintSQL(sql)
	}
	id := uuid.New()
	actorType := string(actor.Type)
	if actorType != "user" && actorType != "service_account" {
		actorType = "service_account"
	}
	_, err := a.S.Pool.Exec(ctx, `INSERT INTO query_executions
		(execution_id, request_id, started_at, protocol, actor_type, subject, client_id, instance_id,
		 connection_id, connection_name, database_name, operation_type, query_text, query_fingerprint,
		 redaction_applied, status)
		VALUES($1,$2,now(),$3,$4,$5,$6,$7,$8,NULLIF($9,''),NULLIF($10,''),$11,$12,$13,$14,'running')`,
		id, requestID, protocol, actorType, nullString(actor.Subject), nullString(actor.ClientID), a.S.Instance,
		connectionID, connectionName, databaseName, operationType, text, fp, applied)
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// FinishExecution finalizes a query execution row.
func (a *App) FinishExecution(ctx context.Context, id uuid.UUID, fin ExecutionFinish) error {
	if fin.Status == "" {
		fin.Status = "success"
	}
	meta := fin.Metadata
	if len(meta) == 0 {
		meta = json.RawMessage(`{}`)
	}
	_, err := a.S.Pool.Exec(ctx, `UPDATE query_executions SET
		completed_at=now(), duration_ms=GREATEST(0, (extract(epoch FROM (now() - started_at)) * 1000)::bigint),
		status=$2, rows_returned=$3, rows_affected=$4, error_code=NULLIF($5,''), error_details=NULLIF($6,''),
		timed_out=$7, cancelled=$8, metadata=$9
		WHERE execution_id=$1`,
		id, fin.Status, fin.RowsReturned, fin.RowsAffected, fin.ErrorCode, fin.ErrorDetails, fin.TimedOut, fin.Cancelled, meta)
	return err
}

// RecordDeniedExecution records an authorization/policy-denied SQL attempt.
func (a *App) RecordDeniedExecution(ctx context.Context, actor Actor, requestID uuid.UUID, protocol, connectionID, connectionName, operationType, sql, errorCode, errorDetails string) (uuid.UUID, error) {
	mode := QueryTextFull
	if settings, err := a.GetSettings(ctx); err == nil {
		mode = QueryTextMode(settings.QueryTextMode)
	}
	text, applied := RedactQueryText(sql, mode)
	fp := FingerprintSQL(sql)
	if strings.TrimSpace(sql) == "" {
		fp = FingerprintOperation(operationType)
	}
	id := uuid.New()
	actorType := string(actor.Type)
	if actorType != "user" && actorType != "service_account" {
		actorType = "service_account"
	}
	_, err := a.S.Pool.Exec(ctx, `INSERT INTO query_executions
		(execution_id, request_id, started_at, completed_at, duration_ms, protocol, actor_type, subject, client_id,
		 instance_id, connection_id, connection_name, operation_type, query_text, query_fingerprint,
		 redaction_applied, status, error_code, error_details)
		VALUES($1,$2,now(),now(),0,$3,$4,$5,$6,$7,$8,NULLIF($9,''),$10,$11,$12,$13,'denied',NULLIF($14,''),NULLIF($15,''))`,
		id, requestID, protocol, actorType, nullString(actor.Subject), nullString(actor.ClientID), a.S.Instance,
		connectionID, connectionName, operationType, text, fp, applied, errorCode, errorDetails)
	return id, err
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
	return time.Unix(0, ns).UTC(), id, err
}

func (f *RequestFilter) normalize() {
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
		t := now.Add(-24 * time.Hour)
		f.From = &t
	}
}

func (a *App) ListRequests(ctx context.Context, f RequestFilter) (Page[RequestRecord], error) {
	f.normalize()
	where := []string{"started_at >= $1", "started_at <= $2"}
	args := []any{*f.From, *f.To}
	add := func(cond string, val any) {
		args = append(args, val)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.Subject != "" {
		add("subject = $%d", f.Subject)
	}
	if f.ClientID != "" {
		add("client_id = $%d", f.ClientID)
	}
	if f.ConnectionID != "" {
		add("connection_id = $%d", f.ConnectionID)
	}
	if f.SourceIP != "" {
		add("source_ip = $%d::inet", f.SourceIP)
	}
	if f.Operation != "" {
		add("operation = $%d", f.Operation)
	}
	if f.Status != "" {
		add("status = $%d", f.Status)
	}
	if f.Protocol != "" {
		add("protocol = $%d", f.Protocol)
	}
	if f.ToolName != "" {
		add("tool_name = $%d", f.ToolName)
	}
	if f.ActorType != "" {
		add("actor_type = $%d", f.ActorType)
	}
	if f.RequestID != "" {
		add("request_id::text = $%d", f.RequestID)
	}
	if f.AccessibleIDs != nil {
		if len(f.AccessibleIDs) == 0 {
			where = append(where, "connection_id IS NULL")
		} else {
			args = append(args, f.AccessibleIDs)
			where = append(where, fmt.Sprintf("(connection_id IS NULL OR connection_id = ANY($%d))", len(args)))
		}
	}
	if f.Cursor != "" {
		t, id, err := decodeCursor(f.Cursor)
		if err != nil {
			return Page[RequestRecord]{}, errors.New("invalid cursor")
		}
		args = append(args, t, id)
		where = append(where, fmt.Sprintf("(started_at, request_id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	args = append(args, f.Limit+1)
	q := fmt.Sprintf(`SELECT request_id, started_at, completed_at, duration_ms, protocol, operation, COALESCE(endpoint,''),
		COALESCE(tool_name,''), actor_type, COALESCE(subject,''), COALESCE(client_id,''), instance_id, COALESCE(source_ip::text,''),
		COALESCE(user_agent,''), COALESCE(client_fingerprint,''), COALESCE(connection_id,''), status, http_status,
		COALESCE(error_code,''), COALESCE(error_details,''), metadata
		FROM requests WHERE %s ORDER BY started_at DESC, request_id DESC LIMIT $%d`, strings.Join(where, " AND "), len(args))
	rows, err := a.S.Pool.Query(ctx, q, args...)
	if err != nil {
		return Page[RequestRecord]{}, err
	}
	defer rows.Close()
	out := Page[RequestRecord]{Items: []RequestRecord{}}
	for rows.Next() {
		var r RequestRecord
		if err := rows.Scan(&r.RequestID, &r.StartedAt, &r.CompletedAt, &r.DurationMS, &r.Protocol, &r.Operation, &r.Endpoint,
			&r.ToolName, &r.ActorType, &r.Subject, &r.ClientID, &r.InstanceID, &r.SourceIP,
			&r.UserAgent, &r.ClientFingerprint, &r.ConnectionID, &r.Status, &r.HTTPStatus,
			&r.ErrorCode, &r.ErrorDetails, &r.Metadata); err != nil {
			return out, err
		}
		out.Items = append(out.Items, r)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > f.Limit {
		out.Items = out.Items[:f.Limit]
		last := out.Items[len(out.Items)-1]
		out.NextCursor = encodeCursor(last.StartedAt, last.RequestID)
	}
	return out, nil
}

func (a *App) ListExecutions(ctx context.Context, f RequestFilter) (Page[ExecutionRecord], error) {
	f.normalize()
	where := []string{"e.started_at >= $1", "e.started_at <= $2"}
	args := []any{*f.From, *f.To}
	add := func(cond string, val any) {
		args = append(args, val)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.Subject != "" {
		add("e.subject = $%d", f.Subject)
	}
	if f.ClientID != "" {
		add("e.client_id = $%d", f.ClientID)
	}
	if f.ConnectionID != "" {
		add("e.connection_id = $%d", f.ConnectionID)
	}
	if f.Status != "" {
		add("e.status = $%d", f.Status)
	}
	if f.Operation != "" {
		add("e.operation_type = $%d", f.Operation)
	}
	if f.RequestID != "" {
		add("e.request_id::text = $%d", f.RequestID)
	}
	if f.ExecutionID != "" {
		add("e.execution_id::text = $%d", f.ExecutionID)
	}
	if f.QueryFingerprint != "" {
		add("e.query_fingerprint = $%d", f.QueryFingerprint)
	}
	if f.ToolName != "" {
		add("e.operation_type = $%d", f.ToolName)
	}
	if f.ActorType != "" {
		add("e.actor_type = $%d", f.ActorType)
	}
	if f.AccessibleIDs != nil {
		if len(f.AccessibleIDs) == 0 {
			where = append(where, "false")
		} else {
			args = append(args, f.AccessibleIDs)
			where = append(where, fmt.Sprintf("e.connection_id = ANY($%d)", len(args)))
		}
	}
	if f.Cursor != "" {
		t, id, err := decodeCursor(f.Cursor)
		if err != nil {
			return Page[ExecutionRecord]{}, errors.New("invalid cursor")
		}
		args = append(args, t, id)
		where = append(where, fmt.Sprintf("(e.started_at, e.execution_id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	args = append(args, f.Limit+1)
	q := fmt.Sprintf(`SELECT e.execution_id, e.request_id, e.started_at, e.completed_at, e.duration_ms, e.protocol, e.actor_type,
		COALESCE(e.subject,''), COALESCE(e.client_id,''), e.instance_id, e.connection_id, COALESCE(e.connection_name,''),
		COALESCE(e.database_name,''), COALESCE(e.schema_name,''), e.operation_type, e.query_text, e.query_fingerprint,
		e.fingerprint_version, e.redaction_applied, e.status, e.rows_returned, e.rows_affected, COALESCE(e.error_code,''),
		COALESCE(e.error_details,''), e.timed_out, e.cancelled, e.metadata
		FROM query_executions e WHERE %s ORDER BY e.started_at DESC, e.execution_id DESC LIMIT $%d`, strings.Join(where, " AND "), len(args))
	rows, err := a.S.Pool.Query(ctx, q, args...)
	if err != nil {
		return Page[ExecutionRecord]{}, err
	}
	defer rows.Close()
	out := Page[ExecutionRecord]{Items: []ExecutionRecord{}}
	for rows.Next() {
		var r ExecutionRecord
		if err := rows.Scan(&r.ExecutionID, &r.RequestID, &r.StartedAt, &r.CompletedAt, &r.DurationMS, &r.Protocol, &r.ActorType,
			&r.Subject, &r.ClientID, &r.InstanceID, &r.ConnectionID, &r.ConnectionName,
			&r.DatabaseName, &r.SchemaName, &r.OperationType, &r.QueryText, &r.QueryFingerprint,
			&r.FingerprintVersion, &r.RedactionApplied, &r.Status, &r.RowsReturned, &r.RowsAffected, &r.ErrorCode,
			&r.ErrorDetails, &r.TimedOut, &r.Cancelled, &r.Metadata); err != nil {
			return out, err
		}
		out.Items = append(out.Items, r)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > f.Limit {
		out.Items = out.Items[:f.Limit]
		last := out.Items[len(out.Items)-1]
		out.NextCursor = encodeCursor(last.StartedAt, last.ExecutionID)
	}
	return out, nil
}

func (a *App) GetRequest(ctx context.Context, id uuid.UUID) (*RequestRecord, []ExecutionRecord, error) {
	row := a.S.Pool.QueryRow(ctx, `SELECT request_id, started_at, completed_at, duration_ms, protocol, operation, COALESCE(endpoint,''),
		COALESCE(tool_name,''), actor_type, COALESCE(subject,''), COALESCE(client_id,''), instance_id, COALESCE(source_ip::text,''),
		COALESCE(user_agent,''), COALESCE(client_fingerprint,''), COALESCE(connection_id,''), status, http_status,
		COALESCE(error_code,''), COALESCE(error_details,''), metadata FROM requests WHERE request_id=$1`, id)
	var r RequestRecord
	if err := row.Scan(&r.RequestID, &r.StartedAt, &r.CompletedAt, &r.DurationMS, &r.Protocol, &r.Operation, &r.Endpoint,
		&r.ToolName, &r.ActorType, &r.Subject, &r.ClientID, &r.InstanceID, &r.SourceIP,
		&r.UserAgent, &r.ClientFingerprint, &r.ConnectionID, &r.Status, &r.HTTPStatus,
		&r.ErrorCode, &r.ErrorDetails, &r.Metadata); err != nil {
		return nil, nil, err
	}
	page, err := a.ListExecutions(ctx, RequestFilter{RequestID: id.String(), Limit: 200})
	if err != nil {
		return &r, nil, err
	}
	return &r, page.Items, nil
}

func (a *App) GetExecution(ctx context.Context, id uuid.UUID) (*ExecutionRecord, error) {
	row := a.S.Pool.QueryRow(ctx, `SELECT execution_id, request_id, started_at, completed_at, duration_ms, protocol, actor_type,
		COALESCE(subject,''), COALESCE(client_id,''), instance_id, connection_id, COALESCE(connection_name,''),
		COALESCE(database_name,''), COALESCE(schema_name,''), operation_type, query_text, query_fingerprint,
		fingerprint_version, redaction_applied, status, rows_returned, rows_affected, COALESCE(error_code,''),
		COALESCE(error_details,''), timed_out, cancelled, metadata FROM query_executions WHERE execution_id=$1`, id)
	var r ExecutionRecord
	if err := row.Scan(&r.ExecutionID, &r.RequestID, &r.StartedAt, &r.CompletedAt, &r.DurationMS, &r.Protocol, &r.ActorType,
		&r.Subject, &r.ClientID, &r.InstanceID, &r.ConnectionID, &r.ConnectionName,
		&r.DatabaseName, &r.SchemaName, &r.OperationType, &r.QueryText, &r.QueryFingerprint,
		&r.FingerprintVersion, &r.RedactionApplied, &r.Status, &r.RowsReturned, &r.RowsAffected, &r.ErrorCode,
		&r.ErrorDetails, &r.TimedOut, &r.Cancelled, &r.Metadata); err != nil {
		return nil, err
	}
	return &r, nil
}

func (a *App) ListAudit(ctx context.Context, f RequestFilter) (Page[AuditEvent], error) {
	f.normalize()
	where := []string{"timestamp >= $1", "timestamp <= $2"}
	args := []any{*f.From, *f.To}
	add := func(cond string, val any) {
		args = append(args, val)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.Subject != "" {
		add("subject = $%d", f.Subject)
	}
	if f.ClientID != "" {
		add("client_id = $%d", f.ClientID)
	}
	if f.EventType != "" {
		add("event_type = $%d", f.EventType)
	} else if len(f.EventTypes) > 0 {
		add("event_type = ANY($%d)", f.EventTypes)
	}
	if f.Operation != "" {
		add("operation = $%d", f.Operation)
	}
	if f.Status != "" {
		add("status = $%d", f.Status)
	}
	if f.ConnectionID != "" {
		add("connection_id = $%d", f.ConnectionID)
	}
	if f.RequestID != "" {
		add("request_id::text = $%d", f.RequestID)
	}
	if f.ExecutionID != "" {
		add("execution_id::text = $%d", f.ExecutionID)
	}
	if f.ActorType != "" {
		add("actor_type = $%d", f.ActorType)
	}
	if f.AccessibleIDs != nil {
		if len(f.AccessibleIDs) == 0 {
			where = append(where, "connection_id IS NULL")
		} else {
			args = append(args, f.AccessibleIDs)
			where = append(where, fmt.Sprintf("(connection_id IS NULL OR connection_id = ANY($%d))", len(args)))
		}
	}
	if f.Cursor != "" {
		t, id, err := decodeCursor(f.Cursor)
		if err != nil {
			return Page[AuditEvent]{}, errors.New("invalid cursor")
		}
		args = append(args, t, id)
		where = append(where, fmt.Sprintf("(timestamp, event_id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	args = append(args, f.Limit+1)
	q := fmt.Sprintf(`SELECT event_id, timestamp, event_type, operation, status, duration_ms, protocol, actor_type,
		COALESCE(subject,''), COALESCE(client_id,''), instance_id, COALESCE(source_ip::text,''), COALESCE(user_agent,''),
		COALESCE(client_fingerprint,''), request_id, execution_id, COALESCE(connection_id,''), metadata,
		COALESCE(audit_schema_version,'1.0'), COALESCE(event_version,1), COALESCE(correlation_id,''),
		COALESCE(integration_category,''), COALESCE(integration_type,''), COALESCE(provider,''),
		COALESCE(connection_name,''), COALESCE(operation_id,''), COALESCE(operation_name,''),
		COALESCE(operation_category,''), COALESCE(resource,''), COALESCE(action,''), COALESCE(error_code,''),
		COALESCE(error_message,''), COALESCE("authorization",'{}'::jsonb), COALESCE(extended,'{}'::jsonb)
		FROM audit_events WHERE %s ORDER BY timestamp DESC, event_id DESC LIMIT $%d`, strings.Join(where, " AND "), len(args))
	rows, err := a.S.Pool.Query(ctx, q, args...)
	if err != nil {
		return Page[AuditEvent]{}, err
	}
	defer rows.Close()
	out := Page[AuditEvent]{Items: []AuditEvent{}}
	for rows.Next() {
		var r AuditEvent
		var authRaw, extRaw json.RawMessage
		if err := rows.Scan(&r.EventID, &r.Timestamp, &r.EventType, &r.Operation, &r.Status, &r.DurationMS, &r.Protocol,
			&r.ActorType, &r.Subject, &r.ClientID, &r.InstanceID, &r.SourceIP, &r.UserAgent,
			&r.ClientFingerprint, &r.RequestID, &r.ExecutionID, &r.ConnectionID, &r.Metadata,
			&r.AuditSchemaVersion, &r.EventVersion, &r.CorrelationID, &r.IntegrationCategory, &r.IntegrationType, &r.Provider,
			&r.ConnectionName, &r.OperationID, &r.OperationName, &r.OperationCategory, &r.Resource, &r.Action, &r.ErrorCode,
			&r.ErrorMessage, &authRaw, &extRaw); err != nil {
			return out, err
		}
		if len(authRaw) > 0 {
			var auth audit.AuthorizationInfo
			if json.Unmarshal(authRaw, &auth) == nil && (auth.Decision != "" || auth.RequestedOperation != "" || auth.ConfiguredAccessMode != "" || auth.Allowed) {
				r.Authorization = &auth
			}
		}
		if len(extRaw) > 0 && string(extRaw) != "{}" {
			var ext map[string]any
			if json.Unmarshal(extRaw, &ext) == nil && len(ext) > 0 {
				r.Extended = ext
			}
		}
		r = audit.Normalize(r)
		out.Items = append(out.Items, r)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > f.Limit {
		out.Items = out.Items[:f.Limit]
		last := out.Items[len(out.Items)-1]
		out.NextCursor = encodeCursor(last.Timestamp, last.EventID)
	}
	return out, nil
}

func (a *App) Overview(ctx context.Context, f RequestFilter, accessible []string) (Overview, error) {
	f.normalize()
	ov := Overview{RecentActivity: []map[string]any{}}
	settings, err := a.GetSettings(ctx)
	if err != nil {
		return Overview{}, fmt.Errorf("load settings: %w", err)
	}
	threshold := settings.SlowQueryThresholdMS

	scope := ""
	args := []any{*f.From, *f.To}
	if accessible != nil {
		if len(accessible) == 0 {
			scope = " AND connection_id IS NULL"
		} else {
			args = append(args, accessible)
			scope = fmt.Sprintf(" AND (connection_id IS NULL OR connection_id = ANY($%d))", len(args))
		}
	}
	if err := a.S.Pool.QueryRow(ctx, `SELECT count(*),
		count(*) FILTER (WHERE status IN ('failure','cancelled')),
		count(*) FILTER (WHERE status='denied')
		FROM requests WHERE started_at >= $1 AND started_at <= $2`+scope, args...).
		Scan(&ov.TotalRequests, &ov.FailedRequests, &ov.DeniedOperations); err != nil {
		return Overview{}, fmt.Errorf("request overview: %w", err)
	}

	execArgs := []any{*f.From, *f.To, threshold}
	execScope := ""
	if accessible != nil {
		if len(accessible) == 0 {
			execScope = " AND false"
		} else {
			execArgs = append(execArgs, accessible)
			execScope = fmt.Sprintf(" AND connection_id = ANY($%d)", len(execArgs))
		}
	}
	if err := a.S.Pool.QueryRow(ctx, `SELECT count(*),
		count(*) FILTER (WHERE status IN ('failure','timeout','cancelled')),
		count(*) FILTER (WHERE duration_ms >= $3)
		FROM query_executions WHERE started_at >= $1 AND started_at <= $2`+execScope, execArgs...).
		Scan(&ov.TotalExecutions, &ov.FailedExecutions, &ov.SlowQueries); err != nil {
		return Overview{}, fmt.Errorf("execution overview: %w", err)
	}
	if err := a.S.Pool.QueryRow(ctx, `SELECT count(DISTINCT subject) FROM requests WHERE actor_type='user' AND started_at >= $1 AND started_at <= $2`, *f.From, *f.To).Scan(&ov.ActiveUsers); err != nil {
		return Overview{}, fmt.Errorf("active users: %w", err)
	}
	if err := a.S.Pool.QueryRow(ctx, `SELECT count(DISTINCT subject) FROM requests WHERE actor_type='service_account' AND started_at >= $1 AND started_at <= $2`, *f.From, *f.To).Scan(&ov.ActiveServiceAccounts); err != nil {
		return Overview{}, fmt.Errorf("active service accounts: %w", err)
	}
	if accessible == nil {
		if err := a.S.Pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE enabled=false) FROM connection_profiles`).Scan(&ov.TotalConnections, &ov.UnhealthyConnections); err != nil {
			return Overview{}, fmt.Errorf("connection overview: %w", err)
		}
	} else if len(accessible) > 0 {
		if err := a.S.Pool.QueryRow(ctx, `SELECT count(*) FROM connection_profiles WHERE id = ANY($1)`, accessible).Scan(&ov.TotalConnections); err != nil {
			return Overview{}, fmt.Errorf("connection overview: %w", err)
		}
	}
	ov.UnknownConnections = ov.TotalConnections - ov.HealthyConnections - ov.UnhealthyConnections
	page, err := a.ListRequests(ctx, RequestFilter{From: f.From, To: f.To, Limit: 10, AccessibleIDs: accessible})
	if err != nil {
		return Overview{}, fmt.Errorf("recent activity: %w", err)
	}
	for _, r := range page.Items {
		ov.RecentActivity = append(ov.RecentActivity, map[string]any{
			"type": "request", "id": r.RequestID, "operation": r.Operation, "status": r.Status,
			"subject": r.Subject, "client_id": r.ClientID, "connection_id": r.ConnectionID, "timestamp": r.StartedAt,
		})
	}
	return ov, nil
}

// RunRetention executes one advisory-locked, batched retention and auth-state cleanup pass.
func (a *App) RunRetention(ctx context.Context) (RetentionResult, error) {
	res := RetentionResult{RunID: uuid.New()}
	conn, err := a.S.Pool.Acquire(ctx)
	if err != nil {
		return res, err
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, int64(0x726574656e74696f)).Scan(&locked); err != nil {
		return res, err
	}
	if !locked {
		return res, nil
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, int64(0x726574656e74696f))
	}()
	runID := res.RunID
	if _, err := a.S.Pool.Exec(ctx, `INSERT INTO retention_runs(run_id, started_at, status, instance_id) VALUES($1,now(),'running',$2)`, runID, a.S.Instance); err != nil {
		return res, err
	}
	batch := a.Cfg.RetentionBatchSize
	if batch <= 0 {
		batch = 5000
	}
	fail := func(err error) (RetentionResult, error) {
		_, _ = a.S.Pool.Exec(context.Background(), `UPDATE retention_runs SET completed_at=now(), status='failure', error_details=$2 WHERE run_id=$1`, runID, sanitizeError(err.Error()))
		return res, err
	}
	// Reconcile stale running rows.
	_, _ = a.S.Pool.Exec(ctx, `UPDATE query_executions SET status='failure', error_code='interrupted', completed_at=now()
		WHERE status='running' AND started_at < now() - interval '10 minutes'`)
	_, _ = a.S.Pool.Exec(ctx, `UPDATE requests SET status='failure', error_code='interrupted', completed_at=now()
		WHERE status='in_progress' AND started_at < now() - interval '10 minutes'`)
	// Executions
	for {
		tag, err := a.S.Pool.Exec(ctx, `DELETE FROM query_executions WHERE execution_id IN (
			SELECT e.execution_id FROM query_executions e
			LEFT JOIN connection_retention cr ON cr.connection_id=e.connection_id
			CROSS JOIN platform_settings s
			WHERE e.started_at < now() - make_interval(days => COALESCE(cr.retention_days, s.default_retention_days))
			LIMIT $1)`, batch)
		if err != nil {
			return fail(err)
		}
		n := tag.RowsAffected()
		res.DeletedExecutions += n
		res.Batches++
		if n == 0 {
			break
		}
	}
	// Audit events
	for {
		tag, err := a.S.Pool.Exec(ctx, `DELETE FROM audit_events WHERE event_id IN (
			SELECT ae.event_id FROM audit_events ae
			LEFT JOIN connection_retention cr ON cr.connection_id=ae.connection_id
			CROSS JOIN platform_settings s
			WHERE ae.timestamp < now() - make_interval(days => COALESCE(cr.retention_days, s.default_retention_days))
			LIMIT $1)`, batch)
		if err != nil {
			return fail(err)
		}
		n := tag.RowsAffected()
		res.DeletedAudit += n
		res.Batches++
		if n == 0 {
			break
		}
	}
	// Requests (only after linked executions are gone)
	for {
		tag, err := a.S.Pool.Exec(ctx, `DELETE FROM requests WHERE request_id IN (
			SELECT r.request_id FROM requests r CROSS JOIN platform_settings s
			WHERE r.started_at < now() - make_interval(days => s.default_retention_days)
			AND NOT EXISTS (SELECT 1 FROM query_executions e WHERE e.request_id=r.request_id)
			LIMIT $1)`, batch)
		if err != nil {
			return fail(err)
		}
		n := tag.RowsAffected()
		res.DeletedRequests += n
		res.Batches++
		if n == 0 {
			break
		}
	}
	// Auth cleanup
	_, _ = a.S.Pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at < now() - interval '1 day' OR (revoked_at IS NOT NULL AND revoked_at < now() - interval '1 day')`)
	_, _ = a.S.Pool.Exec(ctx, `DELETE FROM auth_states WHERE expires_at < now() - interval '1 day' OR consumed_at IS NOT NULL`)
	_, err = a.S.Pool.Exec(ctx, `UPDATE retention_runs SET completed_at=now(), status='success', deleted_requests=$2,
		deleted_executions=$3, deleted_audit_events=$4, batches=$5 WHERE run_id=$1`,
		runID, res.DeletedRequests, res.DeletedExecutions, res.DeletedAudit, res.Batches)
	if err != nil {
		return res, err
	}
	if err := a.AppendAudit(ctx, AuditEvent{
		EventType: "administrative", Operation: "retention.run", Status: "success", Protocol: "system",
		ActorType: "service_account", Subject: "system:retention", ClientID: "querion",
		Metadata: json.RawMessage(fmt.Sprintf(`{"deleted_requests":%d,"deleted_executions":%d,"deleted_audit_events":%d,"batches":%d}`,
			res.DeletedRequests, res.DeletedExecutions, res.DeletedAudit, res.Batches)),
	}); err != nil {
		log.Printf("retention audit: %v", err)
	}
	return res, nil
}

func sanitizeError(s string) string {
	if len(s) > 1000 {
		s = s[:1000]
	}
	return s
}
