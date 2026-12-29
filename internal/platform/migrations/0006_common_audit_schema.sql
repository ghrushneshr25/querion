-- Common integration audit schema (v0.3.0 architecture refactor).
-- Adds normalized fields alongside the legacy audit_events columns so existing
-- records and APIs remain compatible and historical data is never dropped.
ALTER TABLE audit_events
  ADD COLUMN IF NOT EXISTS audit_schema_version text NOT NULL DEFAULT '1.0',
  ADD COLUMN IF NOT EXISTS event_version integer NOT NULL DEFAULT 1,
  ADD COLUMN IF NOT EXISTS correlation_id text,
  ADD COLUMN IF NOT EXISTS integration_category text,
  ADD COLUMN IF NOT EXISTS integration_type text,
  ADD COLUMN IF NOT EXISTS provider text,
  ADD COLUMN IF NOT EXISTS connection_name text,
  ADD COLUMN IF NOT EXISTS operation_id text,
  ADD COLUMN IF NOT EXISTS operation_name text,
  ADD COLUMN IF NOT EXISTS operation_category text,
  ADD COLUMN IF NOT EXISTS resource text,
  ADD COLUMN IF NOT EXISTS action text,
  ADD COLUMN IF NOT EXISTS error_code text,
  ADD COLUMN IF NOT EXISTS error_message text,
  ADD COLUMN IF NOT EXISTS "authorization" jsonb NOT NULL DEFAULT '{}'::jsonb,
  ADD COLUMN IF NOT EXISTS extended jsonb NOT NULL DEFAULT '{}'::jsonb;

ALTER TABLE audit_events DROP CONSTRAINT IF EXISTS audit_events_status_check;
ALTER TABLE audit_events
  ADD CONSTRAINT audit_events_status_check
  CHECK (status IN ('success', 'failure', 'denied', 'pending'));
