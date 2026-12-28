export type OpenSearchDeploymentType = "self_managed" | "aws_service" | "aws_serverless";
export type OpenSearchAuthType = "none" | "basic" | "api_key" | "aws_sigv4";

export interface Connection {
  engine?: string;
  host: string;
  port: number;
  database: string;
  user: string;
  sslmode?: string;
  sslrootcert?: string;
  sslcert?: string;
  sslkey?: string;
  allow_insecure_tunnel_tls?: boolean;
  endpoint?: string;
  deployment_type?: OpenSearchDeploymentType;
  auth_type?: OpenSearchAuthType;
  request_timeout_seconds?: number;
  connection_timeout_seconds?: number;
  tls_insecure_skip_verify?: boolean;
}

export interface Credentials {
  provider: string;
  password?: string;
  api_key?: string;
  secret_id?: string;
  profile?: string;
  region?: string;
  username_field?: string;
  password_field?: string;
  version_stage?: string;
}

export interface SSMTunnel {
  target: string;
  document_name?: string;
  parameters?: Record<string, unknown>;
}

export interface AWSConfig {
  profile: string;
  region?: string;
  ssm_tunnel?: SSMTunnel;
}

export interface AWSProfile {
  name: string;
  access_key_id?: string;
  has_secret_access_key: boolean;
  has_session_token: boolean;
  region?: string;
  output?: string;
  sts_regional_endpoints?: string;
}

export interface AWSProfileInput {
  name?: string;
  access_key_id?: string;
  secret_access_key?: string;
  session_token?: string;
  region?: string;
  output?: string;
  sts_regional_endpoints?: string;
  clear_session_token?: boolean;
}

export interface AWSProfileListResponse {
  profiles?: AWSProfile[];
  items?: AWSProfile[];
}

export interface AWSProfileResponse {
  profile: AWSProfile;
}

export interface AWSProfileDeleteResponse {
  deleted: boolean;
  name: string;
}

export interface AWSProfileImportResponse {
  profiles: AWSProfile[];
  imported: number;
}

export interface Profile {
  id?: string;
  name: string;
  connection: Connection;
  credentials: Credentials;
  aws?: AWSConfig;
  allow_writes: boolean;
  max_rows: number;
  enabled?: boolean;
}

export interface OpenSearchCapabilities {
  version: string;
  distribution?: string;
  cluster_name?: string;
  cluster_uuid?: string;
  deployment_type?: string;
  features: Record<string, boolean>;
  plugins?: string[];
  discovered_at?: string;
}

export interface FieldCondition {
  field: string;
  operator: "equals" | "not_equals" | "in" | "not_in" | "truthy" | "exists" | string;
  value?: unknown;
}

export interface FieldVisibility {
  all?: FieldCondition[];
  any?: FieldCondition[];
}

export interface FieldOption {
  value: string;
  label: string;
}

export interface FieldSchema {
  key: string;
  label: string;
  type: "text" | "number" | "checkbox" | "select" | "textarea" | "secret" | string;
  section?: string;
  placeholder?: string;
  help?: string;
  default?: unknown;
  options?: FieldOption[];
  value_type?: "boolean" | "string" | "number" | string;
  required?: boolean;
  visible_when?: FieldVisibility;
  required_when?: FieldVisibility;
  secret?: boolean;
  env_ref?: boolean;
  env_placeholder?: string;
  clear_when_hidden?: boolean;
  transform?: string;
}

export interface FormSection {
  id: string;
  title: string;
  description?: string;
  optional_group?: string;
  optional_check?: string;
  toggle_label?: string;
  toggle_help?: string;
}

export interface IntegrationDefinition {
  id: string;
  name: string;
  category: string;
  provider: string;
  version?: string;
  description?: string;
  capabilities?: string[];
  supports_connections?: boolean;
  default_profile?: Record<string, unknown>;
  sections?: FormSection[];
  fields?: FieldSchema[];
}

export interface IntegrationCatalogResponse {
  schema_version?: string;
  integrations: IntegrationDefinition[];
}

export interface OpenSearchOperationResponse {
  operation: string;
  class: "READ" | "MUTATION";
  capability: string;
  allow_writes: boolean;
  method: string;
  path: string;
  status_code: number;
  duration_ms: number;
  partial_failure?: boolean;
  body?: unknown;
}

export interface OpenSearchOperationInfo {
  name: string;
  class: "READ" | "MUTATION";
  capability: string;
  method: string;
  path: string;
  body_format: "none" | "json" | "ndjson";
  requires?: string;
  description: string;
  required?: string[];
  default_query?: Record<string, string>;
}

export interface OpenSearchAuditRecord {
  timestamp: string;
  connection_id: string;
  connection: string;
  operation: string;
  class: string;
  capability: string;
  allow_writes: boolean;
  status: string;
  http_status?: number;
  duration_ms: number;
  error_kind?: string;
  error?: string;
  path?: string;
}

export interface ProfileEntry {
  profile: Profile;
  has_inline_secret: boolean;
  access_level?: AccessLevel;
}

export interface StoreState {
  state: string;
  revision: string;
  content_hash: string;
  encrypted: boolean;
  error?: string;
}

export interface DaemonState {
  ok: boolean;
  generation?: number;
  version?: string;
  store_revision?: string;
  store_state?: string;
  error?: string;
}

export interface StateResponse {
  store: StoreState;
  daemon: DaemonState;
  profiles: ProfileEntry[];
}

export interface TestResult {
  name?: string;
  draft?: boolean;
  ok: boolean;
  latency_ms: number;
  error_kind?: string;
  error?: string;
}

export interface SavedResponse {
  saved: boolean;
  applied: boolean;
  revision: string;
  state: string;
  generation?: number;
  apply_error?: string;
  profile_id?: string;
}

export interface ReloadApply {
  applied: boolean;
  generation: number;
  store_revision: string;
  content_hash: string;
  diff?: {
    added?: string[];
    removed?: string[];
    changed?: string[];
    security_relevant?: boolean;
    security_detail?: string[];
  };
}

/* ------------------------------------------------------------------ */
/* BFF session, RBAC scopes, access grants, activity, platform */
/* ------------------------------------------------------------------ */

export type Capability =
  | "connection.read"
  | "connection.manage"
  | "connection.execute_read"
  | "connection.execute_write"
  | "activity.read"
  | "activity.query_text.read"
  | "activity.export"
  | "retention.manage"
  | "access.manage"
  | "roles.manage"
  | "platform.manage"
  | "opensearch.connection.view"
  | "opensearch.connection.manage"
  | "opensearch.search.execute"
  | "opensearch.document.read"
  | "opensearch.document.write"
  | "opensearch.index.read"
  | "opensearch.index.manage"
  | "opensearch.cluster.read"
  | "opensearch.cluster.manage"
  | "opensearch.snapshot.read"
  | "opensearch.snapshot.manage"
  | "opensearch.security.read"
  | "opensearch.security.manage"
  | "opensearch.audit.read";

export interface ScopeInfo {
  name: string;
  description?: string;
}

export const SCOPE_CATALOG: ScopeInfo[] = [
  { name: "connection.read", description: "View accessible connection metadata." },
  { name: "connection.manage", description: "Create connections and manage connection configuration." },
  { name: "connection.execute_read", description: "Run read-only SQL on granted connections." },
  { name: "connection.execute_write", description: "Run DML on granted connections with writes enabled." },
  { name: "activity.read", description: "View activity, requests, query history and audit events." },
  { name: "activity.query_text.read", description: "View raw captured query text in execution details." },
  { name: "activity.export", description: "Export activity and audit data." },
  { name: "retention.manage", description: "Manage global and per-connection audit retention." },
  { name: "access.manage", description: "Manage connection access grants for users and service accounts." },
  { name: "roles.manage", description: "Create and edit roles and their scopes." },
  { name: "platform.manage", description: "Manage platform settings such as query text capture and slow-query threshold." },
  { name: "opensearch.connection.view", description: "View OpenSearch connection configuration." },
  { name: "opensearch.connection.manage", description: "Create and modify OpenSearch connections and allow-writes access." },
  { name: "opensearch.search.execute", description: "Execute OpenSearch Query DSL and search utilities." },
  { name: "opensearch.document.read", description: "Read OpenSearch documents, mappings, aliases, and metadata." },
  { name: "opensearch.document.write", description: "Create, update, delete, and bulk mutate OpenSearch documents." },
  { name: "opensearch.index.read", description: "Inspect OpenSearch indexes, templates, data streams, and pipelines." },
  { name: "opensearch.index.manage", description: "Manage OpenSearch indexes, mappings, aliases, templates, data streams, and pipelines." },
  { name: "opensearch.cluster.read", description: "Inspect OpenSearch cluster health, settings, nodes, shards, and tasks." },
  { name: "opensearch.cluster.manage", description: "Modify OpenSearch cluster settings and administrative state." },
  { name: "opensearch.snapshot.read", description: "Inspect OpenSearch snapshot repositories and snapshots." },
  { name: "opensearch.snapshot.manage", description: "Create, delete, and restore OpenSearch snapshots." },
  { name: "opensearch.security.read", description: "Inspect OpenSearch security configuration." },
  { name: "opensearch.security.manage", description: "Modify OpenSearch security configuration." },
  { name: "opensearch.audit.read", description: "View OpenSearch operation audit history." },
];

export type AccessLevel = "read" | "write" | "full";
export type PrincipalType = "user" | "service_account";

export const ACCESS_LEVELS: AccessLevel[] = ["read", "write", "full"];

export const ACCESS_LEVEL_LABELS: Record<AccessLevel, string> = {
  read: "Read",
  write: "Write",
  full: "Full",
};

export interface Actor {
  type: string;
  display_name?: string;
  username?: string;
  email?: string;
  subject?: string;
  roles?: string[];
}

export interface SessionResponse {
  edition?: string;
  actor: Actor;
  capabilities: Capability[];
  authenticated: boolean;
  roles: string[];
  connection_access?: Record<string, AccessLevel>;
}

export interface Role {
  name: string;
  description: string;
  built_in: boolean;
  scopes: string[];
}

export interface RoleInput {
  name: string;
  description: string;
  scopes: string[];
}

export interface AccessGrant {
  principal_type: PrincipalType;
  principal_id: string;
  access_level: AccessLevel;
  granted_at?: string;
}

export interface ConnectionAccessResponse {
  items: AccessGrant[];
}

export interface PlatformSettings {
  default_retention_days: number;
  slow_query_threshold_ms: number;
  query_text_mode: "full" | "redacted" | "disabled";
  audit_failure_policy?: string;
  updated_at?: string;
  updated_by?: string | null;
}

export interface PlatformStatus {
  instance_id?: string;
  version?: string;
  auth_provider?: string;
  identity_provider?: string;
  instance?: {
    id?: string;
    name?: string;
    version?: string;
    started_at?: string;
    last_seen_at?: string;
    stopped_at?: string | null;
  };
  schema_version?: number | string;
  schema?: {
    version?: number | string;
    name?: string;
    status?: string;
    pending?: string[];
    pending_count?: number;
    supported_min?: number;
    supported_max?: number;
  };
  migrations?: {
    status?: string;
    current_version?: number | string;
    pending?: number;
    pending_versions?: unknown[];
    auto_migrate?: boolean;
  };
  database?: {
    ok?: boolean;
    healthy?: boolean;
    latency_ms?: number;
    error?: string;
  };
  db_health?: string;
  identity?: {
    users?: number;
    roles?: number;
    active_sessions?: number;
    service_accounts?: number;
    [key: string]: unknown;
  };
  sso?: {
    issuer?: string;
    realm?: string;
    status?: string;
    name?: string;
    enabled?: boolean;
    provider?: string;
    [key: string]: unknown;
  };
  oidc?: {
    issuer?: string;
    realm?: string;
    status?: string;
    [key: string]: unknown;
  };
  settings?: Partial<PlatformSettings>;
  settings_summary?: Record<string, unknown>;
  retention?: {
    last_run_at?: string | null;
    last_run_status?: string | null;
    next_run_at?: string | null;
    default_retention_days?: number;
    [key: string]: unknown;
  };
  [key: string]: unknown;
}

export type RequestStatus =
  | "in_progress"
  | "success"
  | "failure"
  | "denied"
  | "cancelled";

export type ExecutionStatus =
  | "running"
  | "success"
  | "failure"
  | "denied"
  | "timeout"
  | "cancelled";

export interface ActivityFilters {
  from?: string;
  to?: string;
  connection_id?: string;
  user_id?: string;
  service_account_id?: string;
  client_id?: string;
  source_ip?: string;
  protocol?: string;
  operation?: string;
  event_type?: string;
  status?: string;
  request_id?: string;
  execution_id?: string;
  query_fingerprint?: string;
  tool_name?: string;
  limit?: number;
  cursor?: string;
}

export interface ListResponse<T> {
  items: T[];
  next_cursor: string | null;
}

export interface RequestRecord {
  request_id: string;
  started_at: string;
  completed_at?: string | null;
  duration_ms?: number | null;
  protocol?: string;
  operation?: string;
  endpoint?: string | null;
  tool_name?: string | null;
  actor_type?: string;
  user_id?: string | null;
  service_account_id?: string | null;
  client_id?: string | null;
  instance_id?: string;
  source_ip?: string | null;
  user_agent?: string | null;
  client_fingerprint?: string | null;
  connection_id?: string | null;
  connection_name?: string | null;
  status?: string;
  http_status?: number | null;
  error_code?: string | null;
  error_details?: string | null;
  metadata?: Record<string, unknown>;
  executions?: ExecutionRecord[];
  user_display?: string | null;
  username?: string | null;
  service_account_name?: string | null;
}

export interface ExecutionRecord {
  execution_id: string;
  request_id?: string;
  started_at: string;
  completed_at?: string | null;
  duration_ms?: number | null;
  protocol?: string;
  actor_type?: string;
  user_id?: string | null;
  service_account_id?: string | null;
  client_id?: string | null;
  instance_id?: string;
  connection_id?: string;
  connection_name?: string | null;
  database_name?: string | null;
  schema_name?: string | null;
  operation_type?: string;
  query_text?: string | null;
  query_text_restricted?: boolean;
  query_fingerprint?: string;
  fingerprint_version?: number;
  redaction_applied?: boolean;
  status?: string;
  rows_returned?: number | null;
  rows_affected?: number | null;
  error_code?: string | null;
  error_details?: string | null;
  timed_out?: boolean;
  cancelled?: boolean;
  metadata?: Record<string, unknown>;
  request?: RequestRecord;
  user_display?: string | null;
  username?: string | null;
  service_account_name?: string | null;
}

export interface AuditEvent {
  event_id: string;
  timestamp: string;
  event_type?: string;
  operation?: string;
  status?: string;
  duration_ms?: number | null;
  protocol?: string;
  actor_type?: string;
  user_id?: string | null;
  service_account_id?: string | null;
  client_id?: string | null;
  instance_id?: string;
  source_ip?: string | null;
  user_agent?: string | null;
  client_fingerprint?: string | null;
  request_id?: string | null;
  execution_id?: string | null;
  connection_id?: string | null;
  connection_name?: string | null;
  metadata?: Record<string, unknown>;
  user_display?: string | null;
  username?: string | null;
  service_account_name?: string | null;
}

export type ActivityKind = "request" | "execution" | "audit";

export interface UnifiedActivity {
  kind: ActivityKind;
  id: string;
  timestamp: string;
  operation: string;
  status: string;
  actor_type?: string;
  connection_id?: string | null;
  connection_name?: string | null;
  duration_ms?: number | null;
  raw: RequestRecord | ExecutionRecord | AuditEvent;
}

export interface OverviewResponse {
  connections: {
    total: number;
    healthy: number;
    unhealthy: number;
    unknown: number;
  };
  requests: {
    total: number;
    failed: number;
    denied: number;
    avg_duration_ms?: number | null;
    p95_duration_ms?: number | null;
  };
  executions: {
    total: number;
    failed: number;
    denied: number;
    slow: number;
    avg_duration_ms?: number | null;
  };
  active_users: number;
  active_service_accounts: number;
  recent_activity: UnifiedActivity[];
  from?: string;
  to?: string;
}

export interface RetentionConnection {
  connection_id: string;
  connection_name?: string;
  retention_days: number | null;
  effective_retention_days?: number;
  updated_at?: string;
  updated_by?: string | null;
}

export interface RetentionRun {
  id?: string;
  started_at?: string;
  completed_at?: string | null;
  status?: string;
  deleted_requests?: number;
  deleted_executions?: number;
  deleted_audit_events?: number;
  error?: string | null;
}

export interface RetentionResponse {
  default_retention_days: number;
  updated_at?: string;
  updated_by?: string | null;
  connections: RetentionConnection[];
  retention_runs?: RetentionRun[];
}
