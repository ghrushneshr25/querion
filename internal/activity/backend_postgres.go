package activity

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ghrushneshr25/querion/internal/common/audit"
	"github.com/ghrushneshr25/querion/internal/platform"
	"github.com/jackc/pgx/v5/pgxpool"
)

type pgBackend struct{ pool *pgxpool.Pool }

var pgActivitySchema = []string{
	`CREATE TABLE IF NOT EXISTS requests (
		request_id uuid PRIMARY KEY,
		started_at timestamptz NOT NULL,
		completed_at timestamptz,
		duration_ms bigint,
		protocol text NOT NULL,
		operation text NOT NULL,
		endpoint text,
		tool_name text,
		actor_type text NOT NULL DEFAULT 'anonymous'
			CHECK (actor_type IN ('anonymous','user','service_account')),
		subject text,
		client_id text,
		instance_id uuid NOT NULL,
		source_ip inet,
		user_agent text,
		client_fingerprint text,
		connection_id text,
		status text NOT NULL CHECK (status IN ('in_progress','success','failure','denied','cancelled')),
		http_status integer,
		error_code text,
		error_details text,
		metadata jsonb NOT NULL DEFAULT '{}'::jsonb
	)`,
	`CREATE INDEX IF NOT EXISTS requests_started_idx ON requests (started_at DESC, request_id DESC)`,
	`CREATE INDEX IF NOT EXISTS requests_connection_idx ON requests (connection_id, started_at DESC) WHERE connection_id IS NOT NULL`,
	`CREATE INDEX IF NOT EXISTS requests_status_idx ON requests (status, started_at DESC)`,
	`CREATE INDEX IF NOT EXISTS requests_client_idx ON requests (client_id, started_at DESC)`,
	`CREATE INDEX IF NOT EXISTS requests_subject_idx ON requests (subject, started_at DESC) WHERE subject IS NOT NULL`,
	`CREATE TABLE IF NOT EXISTS query_executions (
		execution_id uuid PRIMARY KEY,
		request_id uuid NOT NULL REFERENCES requests(request_id) ON DELETE RESTRICT,
		started_at timestamptz NOT NULL,
		completed_at timestamptz,
		duration_ms bigint,
		protocol text NOT NULL,
		actor_type text NOT NULL CHECK (actor_type IN ('user','service_account')),
		subject text,
		client_id text,
		instance_id uuid NOT NULL,
		connection_id text NOT NULL,
		connection_name text,
		database_name text,
		schema_name text,
		operation_type text NOT NULL,
		query_text text,
		query_fingerprint text NOT NULL,
		fingerprint_version smallint NOT NULL DEFAULT 1,
		redaction_applied boolean NOT NULL DEFAULT false,
		status text NOT NULL CHECK (status IN ('running','success','failure','denied','timeout','cancelled')),
		rows_returned bigint,
		rows_affected bigint,
		error_code text,
		error_details text,
		timed_out boolean NOT NULL DEFAULT false,
		cancelled boolean NOT NULL DEFAULT false,
		metadata jsonb NOT NULL DEFAULT '{}'::jsonb
	)`,
	`CREATE INDEX IF NOT EXISTS query_executions_started_idx ON query_executions (started_at DESC, execution_id DESC)`,
	`CREATE INDEX IF NOT EXISTS query_executions_request_idx ON query_executions (request_id)`,
	`CREATE INDEX IF NOT EXISTS query_executions_connection_idx ON query_executions (connection_id, started_at DESC)`,
	`CREATE INDEX IF NOT EXISTS query_executions_fingerprint_idx ON query_executions (query_fingerprint, started_at DESC)`,
	`CREATE INDEX IF NOT EXISTS query_executions_status_idx ON query_executions (status, started_at DESC)`,
	`CREATE INDEX IF NOT EXISTS query_executions_subject_idx ON query_executions (subject, started_at DESC) WHERE subject IS NOT NULL`,
	`CREATE TABLE IF NOT EXISTS audit_events (
		event_id uuid PRIMARY KEY,
		timestamp timestamptz NOT NULL DEFAULT now(),
		event_type text NOT NULL,
		operation text NOT NULL,
		status text NOT NULL CHECK (status IN ('success', 'failure', 'denied', 'pending')),
		duration_ms bigint,
		protocol text NOT NULL,
		actor_type text NOT NULL CHECK (actor_type IN ('user','service_account')),
		subject text,
		client_id text,
		instance_id uuid NOT NULL,
		source_ip inet,
		user_agent text,
		client_fingerprint text,
		request_id uuid,
		execution_id uuid,
		connection_id text,
		metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
		audit_schema_version text NOT NULL DEFAULT '1.0',
		event_version integer NOT NULL DEFAULT 1,
		correlation_id text,
		integration_category text,
		integration_type text,
		provider text,
		connection_name text,
		operation_id text,
		operation_name text,
		operation_category text,
		resource text,
		action text,
		error_code text,
		error_message text,
		"authorization" jsonb NOT NULL DEFAULT '{}'::jsonb,
		extended jsonb NOT NULL DEFAULT '{}'::jsonb
	)`,
	`CREATE INDEX IF NOT EXISTS audit_events_timestamp_idx ON audit_events (timestamp DESC, event_id DESC)`,
	`CREATE INDEX IF NOT EXISTS audit_events_type_idx ON audit_events (event_type, timestamp DESC)`,
	`CREATE INDEX IF NOT EXISTS audit_events_connection_idx ON audit_events (connection_id, timestamp DESC) WHERE connection_id IS NOT NULL`,
	`CREATE INDEX IF NOT EXISTS audit_events_request_idx ON audit_events (request_id) WHERE request_id IS NOT NULL`,
	`CREATE INDEX IF NOT EXISTS audit_events_execution_idx ON audit_events (execution_id) WHERE execution_id IS NOT NULL`,
	`CREATE INDEX IF NOT EXISTS audit_events_status_idx ON audit_events (status, timestamp DESC)`,
	`CREATE INDEX IF NOT EXISTS audit_events_subject_idx ON audit_events (subject, timestamp DESC) WHERE subject IS NOT NULL`,
}

func openPostgresBackend(ctx context.Context, dsn string) (*pgBackend, error) {
	pc, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse personal activity PostgreSQL URL: %w", err)
	}
	if pc.ConnConfig.RuntimeParams == nil {
		pc.ConnConfig.RuntimeParams = map[string]string{}
	}
	if pc.ConnConfig.RuntimeParams["application_name"] == "" {
		pc.ConnConfig.RuntimeParams["application_name"] = "querion-personal-activity"
	}
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect personal activity PostgreSQL store: %w", err)
	}
	for _, stmt := range pgActivitySchema {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			pool.Close()
			return nil, fmt.Errorf("create personal activity schema: %w", err)
		}
	}
	return &pgBackend{pool: pool}, nil
}

func nullableTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return *t
}

func jsonArg(raw json.RawMessage) []byte {
	return []byte(rawJSONOrEmpty(raw))
}

func (b *pgBackend) UpsertRequest(r platform.RequestRecord) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := b.pool.Exec(ctx, `INSERT INTO requests
		(request_id, started_at, completed_at, duration_ms, protocol, operation, endpoint, tool_name,
		 actor_type, subject, client_id, instance_id, source_ip, user_agent, client_fingerprint,
		 connection_id, status, http_status, error_code, error_details, metadata)
		VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),NULLIF($8,''),$9,NULLIF($10,''),NULLIF($11,''),$12,
		 NULLIF($13,'')::inet,NULLIF($14,''),NULLIF($15,''),NULLIF($16,''),$17,$18,NULLIF($19,''),NULLIF($20,''),$21)
		ON CONFLICT (request_id) DO UPDATE SET
		started_at=EXCLUDED.started_at, completed_at=EXCLUDED.completed_at, duration_ms=EXCLUDED.duration_ms,
		protocol=EXCLUDED.protocol, operation=EXCLUDED.operation, endpoint=EXCLUDED.endpoint, tool_name=EXCLUDED.tool_name,
		actor_type=EXCLUDED.actor_type, subject=EXCLUDED.subject, client_id=EXCLUDED.client_id, instance_id=EXCLUDED.instance_id,
		source_ip=EXCLUDED.source_ip, user_agent=EXCLUDED.user_agent, client_fingerprint=EXCLUDED.client_fingerprint,
		connection_id=EXCLUDED.connection_id, status=EXCLUDED.status, http_status=EXCLUDED.http_status,
		error_code=EXCLUDED.error_code, error_details=EXCLUDED.error_details, metadata=EXCLUDED.metadata`,
		r.RequestID, r.StartedAt, nullableTime(r.CompletedAt), r.DurationMS, r.Protocol, r.Operation,
		r.Endpoint, r.ToolName, r.ActorType, r.Subject, r.ClientID, r.InstanceID, r.SourceIP,
		r.UserAgent, r.ClientFingerprint, r.ConnectionID, r.Status, r.HTTPStatus, r.ErrorCode,
		r.ErrorDetails, jsonArg(r.Metadata))
	return err
}

func (b *pgBackend) UpsertExecution(e platform.ExecutionRecord) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var queryText any
	if e.QueryText != nil {
		queryText = *e.QueryText
	}
	_, err := b.pool.Exec(ctx, `INSERT INTO query_executions
		(execution_id, request_id, started_at, completed_at, duration_ms, protocol, actor_type, subject,
		 client_id, instance_id, connection_id, connection_name, database_name, schema_name,
		 operation_type, query_text, query_fingerprint, fingerprint_version, redaction_applied,
		 status, rows_returned, rows_affected, error_code, error_details, timed_out, cancelled, metadata)
		VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,''),NULLIF($9,''),$10,$11,NULLIF($12,''),NULLIF($13,''),NULLIF($14,''),
		 $15,$16,$17,$18,$19,$20,$21,$22,NULLIF($23,''),NULLIF($24,''),$25,$26,$27)
		ON CONFLICT (execution_id) DO UPDATE SET
		request_id=EXCLUDED.request_id, started_at=EXCLUDED.started_at, completed_at=EXCLUDED.completed_at,
		duration_ms=EXCLUDED.duration_ms, protocol=EXCLUDED.protocol, actor_type=EXCLUDED.actor_type,
		subject=EXCLUDED.subject, client_id=EXCLUDED.client_id, instance_id=EXCLUDED.instance_id,
		connection_id=EXCLUDED.connection_id, connection_name=EXCLUDED.connection_name,
		database_name=EXCLUDED.database_name, schema_name=EXCLUDED.schema_name,
		operation_type=EXCLUDED.operation_type, query_text=EXCLUDED.query_text,
		query_fingerprint=EXCLUDED.query_fingerprint, fingerprint_version=EXCLUDED.fingerprint_version,
		redaction_applied=EXCLUDED.redaction_applied, status=EXCLUDED.status,
		rows_returned=EXCLUDED.rows_returned, rows_affected=EXCLUDED.rows_affected,
		error_code=EXCLUDED.error_code, error_details=EXCLUDED.error_details,
		timed_out=EXCLUDED.timed_out, cancelled=EXCLUDED.cancelled, metadata=EXCLUDED.metadata`,
		e.ExecutionID, e.RequestID, e.StartedAt, nullableTime(e.CompletedAt), e.DurationMS, e.Protocol,
		e.ActorType, e.Subject, e.ClientID, e.InstanceID, e.ConnectionID, e.ConnectionName,
		e.DatabaseName, e.SchemaName, e.OperationType, queryText, e.QueryFingerprint,
		e.FingerprintVersion, e.RedactionApplied, e.Status, e.RowsReturned, e.RowsAffected,
		e.ErrorCode, e.ErrorDetails, e.TimedOut, e.Cancelled, jsonArg(e.Metadata))
	return err
}

func (b *pgBackend) UpsertAudit(ev platform.AuditEvent) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var reqID, execID any
	if ev.RequestID != nil {
		reqID = *ev.RequestID
	}
	if ev.ExecutionID != nil {
		execID = *ev.ExecutionID
	}
	auth := []byte(`{}`)
	if ev.Authorization != nil {
		if raw, err := json.Marshal(ev.Authorization); err == nil {
			auth = raw
		}
	}
	ext := []byte(`{}`)
	if len(ev.Extended) > 0 {
		if raw, err := json.Marshal(ev.Extended); err == nil {
			ext = raw
		}
	}
	_, err := b.pool.Exec(ctx, `INSERT INTO audit_events
		(event_id, timestamp, event_type, operation, status, duration_ms, protocol, actor_type, subject, client_id,
		 instance_id, source_ip, user_agent, client_fingerprint, request_id, execution_id, connection_id, metadata,
		 audit_schema_version, event_version, correlation_id, integration_category, integration_type, provider,
		 connection_name, operation_id, operation_name, operation_category, resource, action, error_code,
		 error_message, "authorization", extended)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''),NULLIF($10,''),$11,NULLIF($12,'')::inet,NULLIF($13,''),NULLIF($14,''),
		 $15,$16,NULLIF($17,''),$18,$19,$20,NULLIF($21,''),NULLIF($22,''),NULLIF($23,''),NULLIF($24,''),
		 NULLIF($25,''),NULLIF($26,''),NULLIF($27,''),NULLIF($28,''),NULLIF($29,''),NULLIF($30,''),NULLIF($31,''),
		 NULLIF($32,''),$33,$34)
		ON CONFLICT (event_id) DO UPDATE SET
		timestamp=EXCLUDED.timestamp, event_type=EXCLUDED.event_type, operation=EXCLUDED.operation,
		status=EXCLUDED.status, duration_ms=EXCLUDED.duration_ms, protocol=EXCLUDED.protocol,
		actor_type=EXCLUDED.actor_type, subject=EXCLUDED.subject, client_id=EXCLUDED.client_id,
		instance_id=EXCLUDED.instance_id, source_ip=EXCLUDED.source_ip, user_agent=EXCLUDED.user_agent,
		client_fingerprint=EXCLUDED.client_fingerprint, request_id=EXCLUDED.request_id,
		execution_id=EXCLUDED.execution_id, connection_id=EXCLUDED.connection_id,
		metadata=EXCLUDED.metadata, audit_schema_version=EXCLUDED.audit_schema_version,
		event_version=EXCLUDED.event_version, correlation_id=EXCLUDED.correlation_id,
		integration_category=EXCLUDED.integration_category, integration_type=EXCLUDED.integration_type,
		provider=EXCLUDED.provider, connection_name=EXCLUDED.connection_name, operation_id=EXCLUDED.operation_id,
		operation_name=EXCLUDED.operation_name, operation_category=EXCLUDED.operation_category,
		resource=EXCLUDED.resource, action=EXCLUDED.action, error_code=EXCLUDED.error_code,
		error_message=EXCLUDED.error_message, "authorization"=EXCLUDED."authorization", extended=EXCLUDED.extended`,
		ev.EventID, ev.Timestamp, ev.EventType, ev.Operation, ev.Status, ev.DurationMS, ev.Protocol,
		ev.ActorType, ev.Subject, ev.ClientID, ev.InstanceID, ev.SourceIP, ev.UserAgent,
		ev.ClientFingerprint, reqID, execID, ev.ConnectionID, jsonArg(ev.Metadata),
		ev.AuditSchemaVersion, ev.EventVersion, ev.CorrelationID, ev.IntegrationCategory,
		ev.IntegrationType, ev.Provider, ev.ConnectionName, ev.OperationID, ev.OperationName,
		ev.OperationCategory, ev.Resource, ev.Action, ev.ErrorCode, ev.ErrorMessage, auth, ext)
	return err
}

func (b *pgBackend) DeleteRequest(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := b.pool.Exec(ctx, `DELETE FROM requests WHERE request_id=$1`, id)
	return err
}

func (b *pgBackend) DeleteExecution(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := b.pool.Exec(ctx, `DELETE FROM query_executions WHERE execution_id=$1`, id)
	return err
}

func (b *pgBackend) DeleteAudit(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := b.pool.Exec(ctx, `DELETE FROM audit_events WHERE event_id=$1`, id)
	return err
}

func (b *pgBackend) Load() (loadedActivity, error) {
	var out loadedActivity
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	reqRows, err := b.pool.Query(ctx, `SELECT request_id, started_at, completed_at, duration_ms, protocol, operation,
		COALESCE(endpoint,''), COALESCE(tool_name,''), actor_type, COALESCE(subject,''), COALESCE(client_id,''),
		instance_id, COALESCE(source_ip::text,''), COALESCE(user_agent,''), COALESCE(client_fingerprint,''),
		COALESCE(connection_id,''), status, http_status, COALESCE(error_code,''), COALESCE(error_details,''), metadata
		FROM requests ORDER BY started_at ASC, request_id ASC`)
	if err != nil {
		return out, err
	}
	for reqRows.Next() {
		var r platform.RequestRecord
		if err := reqRows.Scan(&r.RequestID, &r.StartedAt, &r.CompletedAt, &r.DurationMS, &r.Protocol,
			&r.Operation, &r.Endpoint, &r.ToolName, &r.ActorType, &r.Subject, &r.ClientID,
			&r.InstanceID, &r.SourceIP, &r.UserAgent, &r.ClientFingerprint, &r.ConnectionID,
			&r.Status, &r.HTTPStatus, &r.ErrorCode, &r.ErrorDetails, &r.Metadata); err != nil {
			reqRows.Close()
			return out, err
		}
		out.Requests = append(out.Requests, r)
	}
	if err := reqRows.Err(); err != nil {
		reqRows.Close()
		return out, err
	}
	reqRows.Close()

	execRows, err := b.pool.Query(ctx, `SELECT execution_id, request_id, started_at, completed_at, duration_ms,
		protocol, actor_type, COALESCE(subject,''), COALESCE(client_id,''), instance_id, connection_id,
		COALESCE(connection_name,''), COALESCE(database_name,''), COALESCE(schema_name,''), operation_type,
		query_text, query_fingerprint, fingerprint_version, redaction_applied, status, rows_returned,
		rows_affected, COALESCE(error_code,''), COALESCE(error_details,''), timed_out, cancelled, metadata
		FROM query_executions ORDER BY started_at ASC, execution_id ASC`)
	if err != nil {
		return out, err
	}
	for execRows.Next() {
		var e platform.ExecutionRecord
		if err := execRows.Scan(&e.ExecutionID, &e.RequestID, &e.StartedAt, &e.CompletedAt, &e.DurationMS,
			&e.Protocol, &e.ActorType, &e.Subject, &e.ClientID, &e.InstanceID, &e.ConnectionID,
			&e.ConnectionName, &e.DatabaseName, &e.SchemaName, &e.OperationType, &e.QueryText,
			&e.QueryFingerprint, &e.FingerprintVersion, &e.RedactionApplied, &e.Status,
			&e.RowsReturned, &e.RowsAffected, &e.ErrorCode, &e.ErrorDetails, &e.TimedOut,
			&e.Cancelled, &e.Metadata); err != nil {
			execRows.Close()
			return out, err
		}
		out.Executions = append(out.Executions, e)
	}
	if err := execRows.Err(); err != nil {
		execRows.Close()
		return out, err
	}
	execRows.Close()

	auditRows, err := b.pool.Query(ctx, `SELECT event_id, timestamp, event_type, operation, status, duration_ms,
		protocol, actor_type, COALESCE(subject,''), COALESCE(client_id,''), instance_id, COALESCE(source_ip::text,''),
		COALESCE(user_agent,''), COALESCE(client_fingerprint,''), request_id, execution_id,
		COALESCE(connection_id,''), metadata, COALESCE(audit_schema_version,'1.0'), COALESCE(event_version,1),
		COALESCE(correlation_id,''), COALESCE(integration_category,''), COALESCE(integration_type,''),
		COALESCE(provider,''), COALESCE(connection_name,''), COALESCE(operation_id,''),
		COALESCE(operation_name,''), COALESCE(operation_category,''), COALESCE(resource,''),
		COALESCE(action,''), COALESCE(error_code,''), COALESCE(error_message,''),
		COALESCE("authorization",'{}'::jsonb), COALESCE(extended,'{}'::jsonb)
		FROM audit_events ORDER BY timestamp ASC, event_id ASC`)
	if err != nil {
		return out, err
	}
	for auditRows.Next() {
		var ev platform.AuditEvent
		var authRaw, extRaw json.RawMessage
		if err := auditRows.Scan(&ev.EventID, &ev.Timestamp, &ev.EventType, &ev.Operation, &ev.Status,
			&ev.DurationMS, &ev.Protocol, &ev.ActorType, &ev.Subject, &ev.ClientID, &ev.InstanceID,
			&ev.SourceIP, &ev.UserAgent, &ev.ClientFingerprint, &ev.RequestID, &ev.ExecutionID,
			&ev.ConnectionID, &ev.Metadata, &ev.AuditSchemaVersion, &ev.EventVersion, &ev.CorrelationID,
			&ev.IntegrationCategory, &ev.IntegrationType, &ev.Provider, &ev.ConnectionName,
			&ev.OperationID, &ev.OperationName, &ev.OperationCategory, &ev.Resource, &ev.Action,
			&ev.ErrorCode, &ev.ErrorMessage, &authRaw, &extRaw); err != nil {
			auditRows.Close()
			return out, err
		}
		if len(authRaw) > 0 && string(authRaw) != "{}" {
			var a audit.AuthorizationInfo
			if json.Unmarshal(authRaw, &a) == nil {
				ev.Authorization = &a
			}
		}
		if len(extRaw) > 0 && string(extRaw) != "{}" {
			var m map[string]any
			if json.Unmarshal(extRaw, &m) == nil && len(m) > 0 {
				ev.Extended = audit.Metadata(m)
			}
		}
		out.Audits = append(out.Audits, ev)
	}
	if err := auditRows.Err(); err != nil {
		auditRows.Close()
		return out, err
	}
	auditRows.Close()
	return out, nil
}

func (b *pgBackend) Close() error {
	if b != nil && b.pool != nil {
		b.pool.Close()
	}
	return nil
}
