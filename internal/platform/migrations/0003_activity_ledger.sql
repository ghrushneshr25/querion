CREATE TABLE requests (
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
);
CREATE INDEX requests_started_idx ON requests (started_at DESC, request_id DESC);
CREATE INDEX requests_connection_idx ON requests (connection_id, started_at DESC) WHERE connection_id IS NOT NULL;
CREATE INDEX requests_status_idx ON requests (status, started_at DESC);
CREATE INDEX requests_client_idx ON requests (client_id, started_at DESC);
CREATE INDEX requests_subject_idx ON requests (subject, started_at DESC) WHERE subject IS NOT NULL;

CREATE TABLE query_executions (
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
);
CREATE INDEX query_executions_started_idx ON query_executions (started_at DESC, execution_id DESC);
CREATE INDEX query_executions_request_idx ON query_executions (request_id);
CREATE INDEX query_executions_connection_idx ON query_executions (connection_id, started_at DESC);
CREATE INDEX query_executions_fingerprint_idx ON query_executions (query_fingerprint, started_at DESC);
CREATE INDEX query_executions_status_idx ON query_executions (status, started_at DESC);
CREATE INDEX query_executions_subject_idx ON query_executions (subject, started_at DESC) WHERE subject IS NOT NULL;

CREATE TABLE audit_events (
  event_id uuid PRIMARY KEY,
  timestamp timestamptz NOT NULL DEFAULT now(),
  event_type text NOT NULL,
  operation text NOT NULL,
  status text NOT NULL CHECK (status IN ('success','failure','denied')),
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
  metadata jsonb NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX audit_events_timestamp_idx ON audit_events (timestamp DESC, event_id DESC);
CREATE INDEX audit_events_type_idx ON audit_events (event_type, timestamp DESC);
CREATE INDEX audit_events_connection_idx ON audit_events (connection_id, timestamp DESC) WHERE connection_id IS NOT NULL;
CREATE INDEX audit_events_request_idx ON audit_events (request_id) WHERE request_id IS NOT NULL;
CREATE INDEX audit_events_execution_idx ON audit_events (execution_id) WHERE execution_id IS NOT NULL;
CREATE INDEX audit_events_status_idx ON audit_events (status, timestamp DESC);
CREATE INDEX audit_events_subject_idx ON audit_events (subject, timestamp DESC) WHERE subject IS NOT NULL;
