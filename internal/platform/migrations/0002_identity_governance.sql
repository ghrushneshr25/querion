CREATE TABLE roles (
  name text PRIMARY KEY,
  description text NOT NULL DEFAULT '',
  built_in boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE scopes (
  name text PRIMARY KEY,
  description text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE role_scopes (
  role_name text NOT NULL REFERENCES roles(name) ON DELETE CASCADE,
  scope text NOT NULL REFERENCES scopes(name) ON DELETE CASCADE,
  granted_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (role_name, scope)
);

INSERT INTO scopes (name, description) VALUES
  ('*', 'Wildcard matching every endpoint/action scope'),
  ('connection.read', 'View connections the actor can access'),
  ('connection.manage', 'Create and manage connection configuration'),
  ('connection.execute_read', 'Run read queries and schema inspection'),
  ('connection.execute_write', 'Run DML queries when allow_writes is enabled'),
  ('activity.read', 'View request, execution, and audit activity'),
  ('activity.query_text.read', 'View stored raw query text'),
  ('activity.export', 'Export activity/audit data'),
  ('retention.manage', 'Manage global and connection retention policy'),
  ('access.manage', 'Manage connection-level ACL grants'),
  ('roles.manage', 'Manage roles, scopes, and role-scope mappings'),
  ('platform.manage', 'Manage platform settings')
ON CONFLICT (name) DO NOTHING;

INSERT INTO roles (name, description, built_in) VALUES
  ('admin', 'Full platform administration', true),
  ('developer', 'Access to permitted connections and allowed operations', true),
  ('read_only', 'View permitted connections and execute read-only operations', true)
ON CONFLICT (name) DO NOTHING;

INSERT INTO role_scopes (role_name, scope) VALUES
  ('admin', '*'),
  ('developer', 'connection.read'),
  ('developer', 'connection.execute_read'),
  ('developer', 'connection.execute_write'),
  ('developer', 'activity.read'),
  ('developer', 'activity.query_text.read'),
  ('read_only', 'connection.read'),
  ('read_only', 'connection.execute_read'),
  ('read_only', 'activity.read')
ON CONFLICT (role_name, scope) DO NOTHING;

CREATE TABLE users (
  id uuid PRIMARY KEY,
  username text NOT NULL,
  email text NOT NULL DEFAULT '',
  display_name text NOT NULL DEFAULT '',
  password_hash text,
  enabled boolean NOT NULL DEFAULT true,
  failed_login_count integer NOT NULL DEFAULT 0,
  locked_until timestamptz,
  last_login_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_username_lower_idx ON users (lower(username));
CREATE UNIQUE INDEX users_email_lower_idx ON users (lower(email)) WHERE email <> '';

CREATE TABLE user_roles (
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  role_name text NOT NULL REFERENCES roles(name) ON DELETE CASCADE,
  assigned_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, role_name)
);

CREATE TABLE user_identities (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  provider_slug text NOT NULL,
  subject text NOT NULL,
  email text NOT NULL DEFAULT '',
  email_verified boolean NOT NULL DEFAULT false,
  last_login_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (provider_slug, subject),
  UNIQUE (user_id, provider_slug)
);

CREATE TABLE mcp_credentials (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  label text NOT NULL DEFAULT '',
  client_id text NOT NULL UNIQUE,
  secret_hash text NOT NULL,
  expires_at timestamptz,
  revoked_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  last_used_at timestamptz
);
CREATE INDEX mcp_credentials_user_idx ON mcp_credentials (user_id);

CREATE TABLE sessions (
  id uuid PRIMARY KEY,
  token_hash text NOT NULL UNIQUE,
  subject text NOT NULL,
  username text NOT NULL DEFAULT '',
  email text,
  display_name text,
  roles text[] NOT NULL DEFAULT '{}',
  auth_method text NOT NULL DEFAULT 'session',
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL,
  last_seen_at timestamptz NOT NULL DEFAULT now(),
  revoked_at timestamptz,
  ip inet,
  user_agent text
);
CREATE INDEX sessions_subject_idx ON sessions (subject);

CREATE TABLE auth_states (
  state_hash text PRIMARY KEY,
  provider_slug text NOT NULL,
  nonce text NOT NULL,
  pkce_verifier_encrypted bytea NOT NULL,
  redirect_uri text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL,
  consumed_at timestamptz
);

CREATE TABLE connection_access (
  connection_id text NOT NULL REFERENCES connection_profiles(id) ON DELETE CASCADE,
  principal_type text NOT NULL CHECK (principal_type IN ('user','service_account')),
  principal_id text NOT NULL,
  access_level text NOT NULL CHECK (access_level IN ('read','write','full')),
  granted_by text,
  granted_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (connection_id, principal_type, principal_id)
);
