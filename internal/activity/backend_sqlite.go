package activity

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/ghrushneshr25/querion/internal/common/audit"
	"github.com/ghrushneshr25/querion/internal/platform"
	_ "modernc.org/sqlite"
)

type sqliteBackend struct{ db *sql.DB }

var sqliteActivitySchema = []string{
	`CREATE TABLE IF NOT EXISTS requests (
		request_id TEXT PRIMARY KEY,
		started_at TEXT NOT NULL,
		completed_at TEXT,
		duration_ms INTEGER,
		protocol TEXT NOT NULL,
		operation TEXT NOT NULL,
		endpoint TEXT,
		tool_name TEXT,
		actor_type TEXT NOT NULL DEFAULT 'anonymous',
		subject TEXT,
		client_id TEXT,
		instance_id TEXT NOT NULL,
		source_ip TEXT,
		user_agent TEXT,
		client_fingerprint TEXT,
		connection_id TEXT,
		status TEXT NOT NULL,
		http_status INTEGER,
		error_code TEXT,
		error_details TEXT,
		metadata TEXT NOT NULL DEFAULT '{}'
	)`,
	`CREATE INDEX IF NOT EXISTS requests_started_idx ON requests(started_at DESC, request_id DESC)`,
	`CREATE TABLE IF NOT EXISTS query_executions (
		execution_id TEXT PRIMARY KEY,
		request_id TEXT NOT NULL,
		started_at TEXT NOT NULL,
		completed_at TEXT,
		duration_ms INTEGER,
		protocol TEXT NOT NULL,
		actor_type TEXT NOT NULL,
		subject TEXT,
		client_id TEXT,
		instance_id TEXT NOT NULL,
		connection_id TEXT NOT NULL,
		connection_name TEXT,
		database_name TEXT,
		schema_name TEXT,
		operation_type TEXT NOT NULL,
		query_text TEXT,
		query_fingerprint TEXT NOT NULL,
		fingerprint_version INTEGER NOT NULL DEFAULT 1,
		redaction_applied INTEGER NOT NULL DEFAULT 0,
		status TEXT NOT NULL,
		rows_returned INTEGER,
		rows_affected INTEGER,
		error_code TEXT,
		error_details TEXT,
		timed_out INTEGER NOT NULL DEFAULT 0,
		cancelled INTEGER NOT NULL DEFAULT 0,
		metadata TEXT NOT NULL DEFAULT '{}'
	)`,
	`CREATE INDEX IF NOT EXISTS query_executions_started_idx ON query_executions(started_at DESC, execution_id DESC)`,
	`CREATE INDEX IF NOT EXISTS query_executions_request_idx ON query_executions(request_id)`,
	`CREATE TABLE IF NOT EXISTS audit_events (
		event_id TEXT PRIMARY KEY,
		timestamp TEXT NOT NULL,
		event_type TEXT NOT NULL,
		operation TEXT NOT NULL,
		status TEXT NOT NULL,
		duration_ms INTEGER,
		protocol TEXT NOT NULL,
		actor_type TEXT NOT NULL,
		subject TEXT,
		client_id TEXT,
		instance_id TEXT NOT NULL,
		source_ip TEXT,
		user_agent TEXT,
		client_fingerprint TEXT,
		request_id TEXT,
		execution_id TEXT,
		connection_id TEXT,
		metadata TEXT NOT NULL DEFAULT '{}',
		audit_schema_version TEXT NOT NULL DEFAULT '1.0',
		event_version INTEGER NOT NULL DEFAULT 1,
		correlation_id TEXT,
		integration_category TEXT,
		integration_type TEXT,
		provider TEXT,
		connection_name TEXT,
		operation_id TEXT,
		operation_name TEXT,
		operation_category TEXT,
		resource TEXT,
		action TEXT,
		error_code TEXT,
		error_message TEXT,
		authorization TEXT NOT NULL DEFAULT '{}',
		extended TEXT NOT NULL DEFAULT '{}'
	)`,
	`CREATE INDEX IF NOT EXISTS audit_events_timestamp_idx ON audit_events(timestamp DESC, event_id DESC)`,
}

func openSQLiteBackend(path string) (*sqliteBackend, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.ToSlash(path) + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	for _, stmt := range sqliteActivitySchema {
		if _, err := db.Exec(stmt); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	return &sqliteBackend{db: db}, nil
}

func (b *sqliteBackend) UpsertRequest(r platform.RequestRecord) error {
	_, err := b.db.Exec(`INSERT INTO requests(
		request_id, started_at, completed_at, duration_ms, protocol, operation, endpoint, tool_name,
		actor_type, subject, client_id, instance_id, source_ip, user_agent, client_fingerprint,
		connection_id, status, http_status, error_code, error_details, metadata)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(request_id) DO UPDATE SET
		started_at=excluded.started_at, completed_at=excluded.completed_at, duration_ms=excluded.duration_ms,
		protocol=excluded.protocol, operation=excluded.operation, endpoint=excluded.endpoint, tool_name=excluded.tool_name,
		actor_type=excluded.actor_type, subject=excluded.subject, client_id=excluded.client_id, instance_id=excluded.instance_id,
		source_ip=excluded.source_ip, user_agent=excluded.user_agent, client_fingerprint=excluded.client_fingerprint,
		connection_id=excluded.connection_id, status=excluded.status, http_status=excluded.http_status,
		error_code=excluded.error_code, error_details=excluded.error_details, metadata=excluded.metadata`,
		r.RequestID.String(), formatTS(r.StartedAt), formatTSPtr(r.CompletedAt), r.DurationMS,
		r.Protocol, r.Operation, r.Endpoint, r.ToolName, r.ActorType, r.Subject, r.ClientID,
		r.InstanceID.String(), r.SourceIP, r.UserAgent, r.ClientFingerprint, r.ConnectionID,
		r.Status, r.HTTPStatus, r.ErrorCode, r.ErrorDetails, jsonText(r.Metadata))
	return err
}

func (b *sqliteBackend) UpsertExecution(e platform.ExecutionRecord) error {
	queryText := any(nil)
	if e.QueryText != nil {
		queryText = *e.QueryText
	}
	_, err := b.db.Exec(`INSERT INTO query_executions(
		execution_id, request_id, started_at, completed_at, duration_ms, protocol, actor_type, subject,
		client_id, instance_id, connection_id, connection_name, database_name, schema_name,
		operation_type, query_text, query_fingerprint, fingerprint_version, redaction_applied,
		status, rows_returned, rows_affected, error_code, error_details, timed_out, cancelled, metadata)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(execution_id) DO UPDATE SET
		request_id=excluded.request_id, started_at=excluded.started_at, completed_at=excluded.completed_at,
		duration_ms=excluded.duration_ms, protocol=excluded.protocol, actor_type=excluded.actor_type,
		subject=excluded.subject, client_id=excluded.client_id, instance_id=excluded.instance_id,
		connection_id=excluded.connection_id, connection_name=excluded.connection_name,
		database_name=excluded.database_name, schema_name=excluded.schema_name,
		operation_type=excluded.operation_type, query_text=excluded.query_text,
		query_fingerprint=excluded.query_fingerprint, fingerprint_version=excluded.fingerprint_version,
		redaction_applied=excluded.redaction_applied, status=excluded.status,
		rows_returned=excluded.rows_returned, rows_affected=excluded.rows_affected,
		error_code=excluded.error_code, error_details=excluded.error_details,
		timed_out=excluded.timed_out, cancelled=excluded.cancelled, metadata=excluded.metadata`,
		e.ExecutionID.String(), e.RequestID.String(), formatTS(e.StartedAt), formatTSPtr(e.CompletedAt),
		e.DurationMS, e.Protocol, e.ActorType, e.Subject, e.ClientID, e.InstanceID.String(),
		e.ConnectionID, e.ConnectionName, e.DatabaseName, e.SchemaName, e.OperationType, queryText,
		e.QueryFingerprint, e.FingerprintVersion, boolInt(e.RedactionApplied), e.Status,
		e.RowsReturned, e.RowsAffected, e.ErrorCode, e.ErrorDetails, boolInt(e.TimedOut),
		boolInt(e.Cancelled), jsonText(e.Metadata))
	return err
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (b *sqliteBackend) UpsertAudit(ev platform.AuditEvent) error {
	var reqID, execID any
	if ev.RequestID != nil {
		reqID = ev.RequestID.String()
	}
	if ev.ExecutionID != nil {
		execID = ev.ExecutionID.String()
	}
	auth := "{}"
	if ev.Authorization != nil {
		if raw, err := json.Marshal(ev.Authorization); err == nil {
			auth = string(raw)
		}
	}
	ext := "{}"
	if len(ev.Extended) > 0 {
		if raw, err := json.Marshal(ev.Extended); err == nil {
			ext = string(raw)
		}
	}
	_, err := b.db.Exec(`INSERT INTO audit_events(
		event_id, timestamp, event_type, operation, status, duration_ms, protocol, actor_type,
		subject, client_id, instance_id, source_ip, user_agent, client_fingerprint, request_id,
		execution_id, connection_id, metadata, audit_schema_version, event_version, correlation_id,
		integration_category, integration_type, provider, connection_name, operation_id, operation_name,
		operation_category, resource, action, error_code, error_message, authorization, extended)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(event_id) DO UPDATE SET
		timestamp=excluded.timestamp, event_type=excluded.event_type, operation=excluded.operation,
		status=excluded.status, duration_ms=excluded.duration_ms, protocol=excluded.protocol,
		actor_type=excluded.actor_type, subject=excluded.subject, client_id=excluded.client_id,
		instance_id=excluded.instance_id, source_ip=excluded.source_ip, user_agent=excluded.user_agent,
		client_fingerprint=excluded.client_fingerprint, request_id=excluded.request_id,
		execution_id=excluded.execution_id, connection_id=excluded.connection_id,
		metadata=excluded.metadata, audit_schema_version=excluded.audit_schema_version,
		event_version=excluded.event_version, correlation_id=excluded.correlation_id,
		integration_category=excluded.integration_category, integration_type=excluded.integration_type,
		provider=excluded.provider, connection_name=excluded.connection_name, operation_id=excluded.operation_id,
		operation_name=excluded.operation_name, operation_category=excluded.operation_category,
		resource=excluded.resource, action=excluded.action, error_code=excluded.error_code,
		error_message=excluded.error_message, authorization=excluded.authorization, extended=excluded.extended`,
		ev.EventID.String(), formatTS(ev.Timestamp), ev.EventType, ev.Operation, ev.Status, ev.DurationMS,
		ev.Protocol, ev.ActorType, ev.Subject, ev.ClientID, ev.InstanceID.String(), ev.SourceIP,
		ev.UserAgent, ev.ClientFingerprint, reqID, execID, ev.ConnectionID, jsonText(ev.Metadata),
		ev.AuditSchemaVersion, ev.EventVersion, ev.CorrelationID, ev.IntegrationCategory,
		ev.IntegrationType, ev.Provider, ev.ConnectionName, ev.OperationID, ev.OperationName,
		ev.OperationCategory, ev.Resource, ev.Action, ev.ErrorCode, ev.ErrorMessage, auth, ext)
	return err
}

func (b *sqliteBackend) DeleteRequest(id string) error {
	_, err := b.db.Exec(`DELETE FROM requests WHERE request_id=?`, id)
	return err
}

func (b *sqliteBackend) DeleteExecution(id string) error {
	_, err := b.db.Exec(`DELETE FROM query_executions WHERE execution_id=?`, id)
	return err
}

func (b *sqliteBackend) DeleteAudit(id string) error {
	_, err := b.db.Exec(`DELETE FROM audit_events WHERE event_id=?`, id)
	return err
}

func (b *sqliteBackend) Load() (loadedActivity, error) {
	var out loadedActivity
	reqRows, err := b.db.Query(`SELECT request_id, started_at, completed_at, duration_ms, protocol, operation,
		endpoint, tool_name, actor_type, subject, client_id, instance_id, source_ip, user_agent,
		client_fingerprint, connection_id, status, http_status, error_code, error_details, metadata
		FROM requests ORDER BY started_at ASC, request_id ASC`)
	if err != nil {
		return out, err
	}
	for reqRows.Next() {
		var r platform.RequestRecord
		var id, started, protocol, operation, actorType, instanceID, status string
		var completed, endpoint, toolName, subject, clientID, sourceIP, userAgent, clientFingerprint, connectionID, errorCode, errorDetails, metadata sql.NullString
		var duration, httpStatus sql.NullInt64
		if err := reqRows.Scan(&id, &started, &completed, &duration, &protocol, &operation, &endpoint,
			&toolName, &actorType, &subject, &clientID, &instanceID, &sourceIP, &userAgent,
			&clientFingerprint, &connectionID, &status, &httpStatus, &errorCode, &errorDetails, &metadata); err != nil {
			reqRows.Close()
			return out, err
		}
		r.RequestID = parseUUID(id)
		r.StartedAt = parseTS(started)
		r.CompletedAt = parseTSPtr(completed)
		r.DurationMS = int64Ptr(duration)
		r.Protocol = protocol
		r.Operation = operation
		r.Endpoint = endpoint.String
		r.ToolName = toolName.String
		r.ActorType = actorType
		r.Subject = subject.String
		r.ClientID = clientID.String
		r.InstanceID = parseUUID(instanceID)
		r.SourceIP = sourceIP.String
		r.UserAgent = userAgent.String
		r.ClientFingerprint = clientFingerprint.String
		r.ConnectionID = connectionID.String
		r.Status = status
		r.HTTPStatus = int32Ptr(httpStatus)
		r.ErrorCode = errorCode.String
		r.ErrorDetails = errorDetails.String
		r.Metadata = rawFromNull(metadata)
		out.Requests = append(out.Requests, r)
	}
	if err := reqRows.Err(); err != nil {
		reqRows.Close()
		return out, err
	}
	reqRows.Close()

	execRows, err := b.db.Query(`SELECT execution_id, request_id, started_at, completed_at, duration_ms, protocol,
		actor_type, subject, client_id, instance_id, connection_id, connection_name, database_name,
		schema_name, operation_type, query_text, query_fingerprint, fingerprint_version,
		redaction_applied, status, rows_returned, rows_affected, error_code, error_details,
		timed_out, cancelled, metadata
		FROM query_executions ORDER BY started_at ASC, execution_id ASC`)
	if err != nil {
		return out, err
	}
	for execRows.Next() {
		var e platform.ExecutionRecord
		var id, requestID, started, protocol, actorType, instanceID, connectionID, operationType, fingerprint, status string
		var completed, subject, clientID, connectionName, databaseName, schemaName, queryText, errorCode, errorDetails, metadata sql.NullString
		var duration, fingerprintVersion, rowsReturned, rowsAffected sql.NullInt64
		var redaction, timedOut, cancelled sql.NullInt64
		if err := execRows.Scan(&id, &requestID, &started, &completed, &duration, &protocol,
			&actorType, &subject, &clientID, &instanceID, &connectionID, &connectionName, &databaseName,
			&schemaName, &operationType, &queryText, &fingerprint, &fingerprintVersion,
			&redaction, &status, &rowsReturned, &rowsAffected, &errorCode, &errorDetails,
			&timedOut, &cancelled, &metadata); err != nil {
			execRows.Close()
			return out, err
		}
		e.ExecutionID = parseUUID(id)
		e.RequestID = parseUUID(requestID)
		e.StartedAt = parseTS(started)
		e.CompletedAt = parseTSPtr(completed)
		e.DurationMS = int64Ptr(duration)
		e.Protocol = protocol
		e.ActorType = actorType
		e.Subject = subject.String
		e.ClientID = clientID.String
		e.InstanceID = parseUUID(instanceID)
		e.ConnectionID = connectionID
		e.ConnectionName = connectionName.String
		e.DatabaseName = databaseName.String
		e.SchemaName = schemaName.String
		e.OperationType = operationType
		if queryText.Valid {
			text := queryText.String
			e.QueryText = &text
		}
		e.QueryFingerprint = fingerprint
		e.FingerprintVersion = int(fingerprintVersion.Int64)
		e.RedactionApplied = redaction.Int64 != 0
		e.Status = status
		e.RowsReturned = int64Ptr(rowsReturned)
		e.RowsAffected = int64Ptr(rowsAffected)
		e.ErrorCode = errorCode.String
		e.ErrorDetails = errorDetails.String
		e.TimedOut = timedOut.Int64 != 0
		e.Cancelled = cancelled.Int64 != 0
		e.Metadata = rawFromNull(metadata)
		out.Executions = append(out.Executions, e)
	}
	if err := execRows.Err(); err != nil {
		execRows.Close()
		return out, err
	}
	execRows.Close()

	auditRows, err := b.db.Query(`SELECT event_id, timestamp, event_type, operation, status, duration_ms,
		protocol, actor_type, subject, client_id, instance_id, source_ip, user_agent,
		client_fingerprint, request_id, execution_id, connection_id, metadata,
		audit_schema_version, event_version, correlation_id, integration_category,
		integration_type, provider, connection_name, operation_id, operation_name,
		operation_category, resource, action, error_code, error_message, authorization, extended
		FROM audit_events ORDER BY timestamp ASC, event_id ASC`)
	if err != nil {
		return out, err
	}
	for auditRows.Next() {
		var ev platform.AuditEvent
		var id, timestamp, eventType, operation, status, protocol, actorType, instanceID string
		var duration sql.NullInt64
		var subject, clientID, sourceIP, userAgent, clientFingerprint, requestID, executionID, connectionID sql.NullString
		var metadata, schemaVersion, correlationID, integrationCategory, integrationType, provider sql.NullString
		var connectionName, operationID, operationName, operationCategory, resource, action sql.NullString
		var errorCode, errorMessage, authorization, extended sql.NullString
		var eventVersion sql.NullInt64
		if err := auditRows.Scan(&id, &timestamp, &eventType, &operation, &status, &duration,
			&protocol, &actorType, &subject, &clientID, &instanceID, &sourceIP, &userAgent,
			&clientFingerprint, &requestID, &executionID, &connectionID, &metadata,
			&schemaVersion, &eventVersion, &correlationID, &integrationCategory,
			&integrationType, &provider, &connectionName, &operationID, &operationName,
			&operationCategory, &resource, &action, &errorCode, &errorMessage, &authorization, &extended); err != nil {
			auditRows.Close()
			return out, err
		}
		ev.EventID = parseUUID(id)
		ev.Timestamp = parseTS(timestamp)
		ev.EventType = eventType
		ev.Operation = operation
		ev.Status = status
		ev.DurationMS = int64Ptr(duration)
		ev.Protocol = protocol
		ev.ActorType = actorType
		ev.Subject = subject.String
		ev.ClientID = clientID.String
		ev.InstanceID = parseUUID(instanceID)
		ev.SourceIP = sourceIP.String
		ev.UserAgent = userAgent.String
		ev.ClientFingerprint = clientFingerprint.String
		if requestID.Valid && requestID.String != "" {
			u := parseUUID(requestID.String)
			ev.RequestID = &u
		}
		if executionID.Valid && executionID.String != "" {
			u := parseUUID(executionID.String)
			ev.ExecutionID = &u
		}
		ev.ConnectionID = connectionID.String
		ev.Metadata = rawFromNull(metadata)
		ev.AuditSchemaVersion = schemaVersion.String
		ev.EventVersion = int(eventVersion.Int64)
		ev.CorrelationID = correlationID.String
		ev.IntegrationCategory = integrationCategory.String
		ev.IntegrationType = integrationType.String
		ev.Provider = provider.String
		ev.ConnectionName = connectionName.String
		ev.OperationID = operationID.String
		ev.OperationName = operationName.String
		ev.OperationCategory = operationCategory.String
		ev.Resource = resource.String
		ev.Action = action.String
		ev.ErrorCode = errorCode.String
		ev.ErrorMessage = errorMessage.String
		if authorization.Valid && authorization.String != "" && authorization.String != "{}" {
			var a audit.AuthorizationInfo
			if json.Unmarshal([]byte(authorization.String), &a) == nil {
				ev.Authorization = &a
			}
		}
		if extended.Valid && extended.String != "" && extended.String != "{}" {
			var m map[string]any
			if json.Unmarshal([]byte(extended.String), &m) == nil && len(m) > 0 {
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

func (b *sqliteBackend) Close() error { return b.db.Close() }
