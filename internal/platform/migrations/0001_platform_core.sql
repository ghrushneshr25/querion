CREATE TABLE platform_meta (
  key text PRIMARY KEY,
  value jsonb NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE instances (
  id uuid PRIMARY KEY,
  name text NOT NULL,
  version text NOT NULL,
  started_at timestamptz NOT NULL,
  last_seen_at timestamptz NOT NULL,
  stopped_at timestamptz
);

CREATE TABLE platform_settings (
  singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  default_retention_days integer NOT NULL DEFAULT 180
    CHECK (default_retention_days BETWEEN 1 AND 3650),
  slow_query_threshold_ms integer NOT NULL DEFAULT 1000
    CHECK (slow_query_threshold_ms > 0),
  query_text_mode text NOT NULL DEFAULT 'full'
    CHECK (query_text_mode IN ('full', 'redacted', 'disabled')),
  audit_failure_policy text NOT NULL DEFAULT 'fail_closed'
    CHECK (audit_failure_policy IN ('fail_closed')),
  session_ttl_seconds integer NOT NULL DEFAULT 43200 CHECK (session_ttl_seconds >= 300),
  updated_at timestamptz NOT NULL DEFAULT now(),
  updated_by text
);

INSERT INTO platform_settings (singleton) VALUES (true) ON CONFLICT (singleton) DO NOTHING;

CREATE TABLE config_state (
  singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  revision bigint NOT NULL DEFAULT 1,
  content_hash text NOT NULL DEFAULT '',
  updated_at timestamptz NOT NULL DEFAULT now(),
  updated_by text
);

INSERT INTO config_state (singleton) VALUES (true) ON CONFLICT (singleton) DO NOTHING;

CREATE TABLE connection_profiles (
  id text PRIMARY KEY,
  name text NOT NULL UNIQUE,
  position integer NOT NULL,
  engine text NOT NULL DEFAULT 'postgres',
  database_name text NOT NULL,
  allow_writes boolean NOT NULL DEFAULT false,
  max_rows integer NOT NULL DEFAULT 1000,
  enabled boolean NOT NULL DEFAULT true,
  fingerprint text NOT NULL,
  profile jsonb NOT NULL,
  credentials_encrypted bytea NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  created_by text,
  updated_by text,
  UNIQUE (position) DEFERRABLE INITIALLY DEFERRED
);

CREATE TABLE connection_retention (
  connection_id text PRIMARY KEY
    REFERENCES connection_profiles(id) ON DELETE CASCADE,
  retention_days integer NOT NULL CHECK (retention_days BETWEEN 1 AND 3650),
  updated_at timestamptz NOT NULL DEFAULT now(),
  updated_by text
);
