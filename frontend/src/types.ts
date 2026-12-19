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
}

export interface Credentials {
  provider: string;
  password?: string;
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

export interface Profile {
  id?: string;
  name: string;
  connection: Connection;
  credentials: Credentials;
  aws?: AWSConfig;
  allow_writes: boolean;
  max_rows: number;
}

export interface ProfileEntry {
  profile: Profile;
  has_inline_secret: boolean;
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
