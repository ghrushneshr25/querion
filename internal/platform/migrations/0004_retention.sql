CREATE TABLE retention_runs (
  run_id uuid PRIMARY KEY,
  started_at timestamptz NOT NULL,
  completed_at timestamptz,
  status text NOT NULL CHECK (status IN ('running','success','failure')),
  deleted_requests bigint NOT NULL DEFAULT 0,
  deleted_executions bigint NOT NULL DEFAULT 0,
  deleted_audit_events bigint NOT NULL DEFAULT 0,
  batches integer NOT NULL DEFAULT 0,
  error_details text,
  instance_id uuid NOT NULL
);
