import type {
  ActivityFilters,
  ActivityKind,
  AuditEvent,
  ExecutionRecord,
  ListResponse,
  OverviewResponse,
  RequestRecord,
  RetentionConnection,
  RetentionResponse,
  RetentionRun,
  UnifiedActivity,
} from "../types";
import { apiGet, apiPut, queryString } from "./client";
import {
  asRecord,
  numOrNull,
  numOrUndef,
  str,
  strOrNull,
  strOrUndef,
  toListResponse,
} from "./normalize";

function filterParams(
  filters: ActivityFilters,
  extra: Record<string, string | number | boolean | undefined | null> = {},
): Record<string, string | number | boolean | undefined | null> {
  return {
    from: filters.from,
    to: filters.to,
    connection_id: filters.connection_id,
    user_id: filters.user_id,
    service_account_id: filters.service_account_id,
    client_id: filters.client_id,
    source_ip: filters.source_ip,
    protocol: filters.protocol,
    operation: filters.operation,
    event_type: filters.event_type,
    status: filters.status,
    request_id: filters.request_id,
    execution_id: filters.execution_id,
    query_fingerprint: filters.query_fingerprint,
    tool_name: filters.tool_name,
    limit: filters.limit,
    cursor: filters.cursor,
    ...extra,
  };
}

function readKind(value: unknown): ActivityKind | null {
  if (typeof value !== "string") return null;
  const normalized = value.toLowerCase().replace(/[\s-]+/g, "_");
  if (normalized === "request" || normalized === "requests") return "request";
  if (
    normalized === "execution" ||
    normalized === "executions" ||
    normalized === "query_execution" ||
    normalized === "query"
  ) {
    return "execution";
  }
  if (
    normalized === "audit" ||
    normalized === "audit_event" ||
    normalized === "audit_events" ||
    normalized === "event"
  ) {
    return "audit";
  }
  return null;
}

export function toUnifiedActivity(
  item: unknown,
  forced?: ActivityKind,
): UnifiedActivity | null {
  const outer = asRecord(item);
  const nested = outer.record ?? outer.data ?? outer.item;
  const inner = nested && typeof nested === "object" && !Array.isArray(nested)
    ? asRecord(nested)
    : outer;
  const merged = { ...outer, ...inner };

  let kind: ActivityKind | null = forced ?? readKind(outer.kind ?? outer.type ?? outer.record_type);
  if (!kind) {
    if (strOrUndef(merged.execution_id)) kind = "execution";
    else if (strOrUndef(merged.request_id)) kind = "request";
    else if (strOrUndef(merged.event_id) || strOrUndef(merged.event_type)) kind = "audit";
  }
  if (!kind) return null;

  if (kind === "execution") {
    const raw = merged as unknown as ExecutionRecord;
    const id = str(merged.execution_id ?? outer.id);
    if (!id) return null;
    return {
      kind,
      id,
      timestamp: str(
        merged.started_at ?? outer.timestamp ?? merged.timestamp,
      ),
      operation: str(merged.operation_type ?? merged.operation ?? merged.operation_name, "query"),
      status: str(merged.status),
      actor_type: strOrUndef(merged.actor_type),
      connection_id: strOrNull(merged.connection_id),
      connection_name: strOrUndef(merged.connection_name),
      duration_ms: numOrNull(merged.duration_ms ?? outer.duration_ms),
      raw,
    };
  }

  if (kind === "request") {
    const raw = merged as unknown as RequestRecord;
    const id = str(merged.request_id ?? outer.id);
    if (!id) return null;
    return {
      kind,
      id,
      timestamp: str(
        merged.started_at ?? outer.timestamp ?? merged.timestamp,
      ),
      operation: str(merged.operation ?? merged.endpoint ?? merged.tool_name),
      status: str(merged.status),
      actor_type: strOrUndef(merged.actor_type),
      connection_id: strOrNull(merged.connection_id),
      connection_name: strOrUndef(merged.connection_name),
      duration_ms: numOrNull(merged.duration_ms ?? outer.duration_ms),
      raw,
    };
  }

  const raw = merged as unknown as AuditEvent;
  const id = str(merged.event_id ?? outer.id);
  if (!id) return null;
  return {
    kind,
    id,
    timestamp: str(merged.timestamp ?? merged.started_at ?? outer.timestamp),
    operation: str(merged.operation ?? merged.event_type),
    status: str(merged.status),
    actor_type: strOrUndef(merged.actor_type),
    connection_id: strOrNull(merged.connection_id),
    connection_name: strOrUndef(merged.connection_name),
    duration_ms: numOrNull(merged.duration_ms ?? outer.duration_ms),
    raw,
  };
}

const DEFAULT_ACTIVITY_KEYS = [
  "items",
  "recent_activity",
  "recent",
  "activity",
  "events",
  "audit_events",
  "audit",
  "requests",
  "executions",
  "query_executions",
  "auth_history",
];

function forcedKindForKey(key: string): ActivityKind | undefined {
  if (key === "requests") return "request";
  if (key === "executions" || key === "query_executions") return "execution";
  if (key === "audit_events" || key === "audit" || key === "events" || key === "auth_history") {
    return "audit";
  }
  return undefined;
}

export function normalizeActivityCollection(
  raw: unknown,
  keys: string[] = DEFAULT_ACTIVITY_KEYS,
): UnifiedActivity[] {
  const collected: UnifiedActivity[] = [];
  const push = (value: unknown, forced?: ActivityKind) => {
    const candidate = toUnifiedActivity(value, forced);
    if (candidate) collected.push(candidate);
  };

  if (Array.isArray(raw)) {
    for (const item of raw) push(item);
  } else if (raw && typeof raw === "object") {
    const obj = raw as Record<string, unknown>;
    for (const key of keys) {
      const value = obj[key];
      if (Array.isArray(value)) {
        for (const item of value) push(item, forcedKindForKey(key));
      }
    }
    if (collected.length === 0) {
      push(obj, forcedKindForKey("items"));
    }
  }

  const seen = new Set<string>();
  const deduped: UnifiedActivity[] = [];
  for (const item of collected) {
    const key = `${item.kind}:${item.id}`;
    if (seen.has(key)) continue;
    seen.add(key);
    deduped.push(item);
  }
  deduped.sort((a, b) => {
    const left = Date.parse(a.timestamp) || 0;
    const right = Date.parse(b.timestamp) || 0;
    return right - left;
  });
  return deduped;
}

function firstNumber(...values: unknown[]): number {
  for (const value of values) {
    const parsed = numOrUndef(value);
    if (parsed !== undefined) return parsed;
  }
  return 0;
}

function firstNumberOrNull(...values: unknown[]): number | null {
  for (const value of values) {
    const parsed = numOrUndef(value);
    if (parsed !== undefined) return parsed;
  }
  return null;
}

export function normalizeOverview(raw: unknown): OverviewResponse {
  const obj = asRecord(raw);
  const connections = asRecord(obj.connections);
  const requests = asRecord(obj.requests);
  const executions = asRecord(obj.executions ?? obj.query_executions);
  const identity = asRecord(obj.identity);
  const recentSource =
    obj.recent_activity ?? obj.recent ?? obj.recent_events ?? obj.activity ?? [];
  return {
    connections: {
      total: firstNumber(connections.total, obj.connections_total, obj.total_connections),
      healthy: firstNumber(connections.healthy, connections.ok, obj.healthy_connections),
      unhealthy: firstNumber(
        connections.unhealthy,
        connections.failed,
        connections.degraded,
        obj.unhealthy_connections,
      ),
      unknown: firstNumber(connections.unknown, obj.unknown_connections),
    },
    requests: {
      total: firstNumber(requests.total, obj.requests_total, obj.total_requests),
      failed: firstNumber(requests.failed, obj.failed_requests),
      denied: firstNumber(requests.denied, obj.denied_requests),
      avg_duration_ms: firstNumberOrNull(
        requests.avg_duration_ms,
        requests.average_duration_ms,
        obj.avg_request_duration_ms,
      ),
      p95_duration_ms: firstNumberOrNull(
        requests.p95_duration_ms,
        requests.p95,
        obj.p95_request_duration_ms,
      ),
    },
    executions: {
      total: firstNumber(
        executions.total,
        obj.executions_total,
        obj.query_executions_total,
      ),
      failed: firstNumber(executions.failed, obj.failed_executions),
      denied: firstNumber(executions.denied, obj.denied_executions),
      slow: firstNumber(
        executions.slow,
        executions.slow_queries,
        obj.slow_queries,
      ),
      avg_duration_ms: firstNumberOrNull(
        executions.avg_duration_ms,
        executions.average_duration_ms,
        obj.avg_execution_duration_ms,
      ),
    },
    active_users: firstNumber(
      obj.active_users,
      identity.active_users,
      obj.users_active,
    ),
    active_service_accounts: firstNumber(
      obj.active_service_accounts,
      identity.active_service_accounts,
      obj.service_accounts_active,
    ),
    recent_activity: normalizeActivityCollection(recentSource, [
      "items",
      "recent_activity",
      "recent",
      "activity",
    ]),
    from: strOrUndef(obj.from),
    to: strOrUndef(obj.to),
  };
}

export async function getOverview(params: {
  from?: string;
  to?: string;
} = {}): Promise<OverviewResponse> {
  const data = await apiGet<unknown>(
    `/api/v1/activity/overview${queryString({ from: params.from, to: params.to })}`,
  );
  return normalizeOverview(data);
}

export async function listRequests(
  filters: ActivityFilters = {},
): Promise<ListResponse<RequestRecord>> {
  const data = await apiGet<unknown>(
    `/api/v1/activity/requests${queryString(filterParams(filters))}`,
  );
  return toListResponse<RequestRecord>(data, ["items", "requests"]);
}

export async function getRequest(requestId: string): Promise<RequestRecord> {
  const data = await apiGet<unknown>(
    `/api/v1/activity/requests/${encodeURIComponent(requestId)}`,
  );
  const obj = asRecord(data);
  const recordRaw = obj.request ?? obj.item ?? data;
  const record = { ...asRecord(recordRaw) } as unknown as RequestRecord;
  if (!record.request_id) record.request_id = str(obj.request_id ?? obj.id);
  const executionsRaw = obj.executions ?? record.executions;
  if (Array.isArray(executionsRaw)) {
    record.executions = executionsRaw.map((item) => {
      const execObj = asRecord(item);
      const summary = asRecord(obj.request);
      return {
        ...execObj,
        request: execObj.request ?? (Object.keys(summary).length ? (summary as unknown as RequestRecord) : undefined),
      } as unknown as ExecutionRecord;
    });
  }
  return record;
}

export async function listExecutions(
  filters: ActivityFilters = {},
): Promise<ListResponse<ExecutionRecord>> {
  const data = await apiGet<unknown>(
    `/api/v1/activity/executions${queryString(filterParams(filters))}`,
  );
  return toListResponse<ExecutionRecord>(data, ["items", "executions"]);
}

export async function getExecution(executionId: string): Promise<ExecutionRecord> {
  const data = await apiGet<unknown>(
    `/api/v1/activity/executions/${encodeURIComponent(executionId)}`,
  );
  const obj = asRecord(data);
  const recordRaw = obj.execution ?? obj.item ?? data;
  const record = { ...asRecord(recordRaw) } as unknown as ExecutionRecord;
  if (!record.execution_id) record.execution_id = str(obj.execution_id ?? obj.id);
  const requestRaw = obj.request ?? record.request;
  if (requestRaw && typeof requestRaw === "object") {
    record.request = { ...asRecord(requestRaw) } as unknown as RequestRecord;
  }
  return record;
}

export async function listAudit(
  filters: ActivityFilters = {},
): Promise<ListResponse<AuditEvent>> {
  const data = await apiGet<unknown>(
    `/api/v1/activity/audit${queryString(filterParams(filters))}`,
  );
  return toListResponse<AuditEvent>(data, ["items", "events", "audit_events"]);
}

export function normalizeRetention(raw: unknown): RetentionResponse {
  const obj = asRecord(raw);
  const defaultDays =
    numOrUndef(
      obj.default_retention_days ??
        obj.default_days ??
        obj.global_default_retention_days,
    ) ?? 180;
  const connectionsRaw =
    obj.connections ?? obj.overrides ?? obj.connection_overrides ?? [];
  const connections: RetentionConnection[] = [];

  if (Array.isArray(connectionsRaw)) {
    for (const item of connectionsRaw) {
      const c = asRecord(item);
      const id = str(c.connection_id ?? c.id);
      if (!id) continue;
      connections.push({
        connection_id: id,
        connection_name: strOrUndef(c.connection_name ?? c.name),
        retention_days: numOrNull(c.retention_days ?? c.override_days),
        effective_retention_days:
          numOrUndef(c.effective_retention_days ?? c.effective_days) ??
          defaultDays,
        updated_at: strOrUndef(c.updated_at),
        updated_by: strOrNull(c.updated_by),
      });
    }
  } else if (connectionsRaw && typeof connectionsRaw === "object") {
    for (const [id, value] of Object.entries(asRecord(connectionsRaw))) {
      if (value === null || value === undefined) continue;
      const c = typeof value === "number" ? { retention_days: value } : asRecord(value);
      connections.push({
        connection_id: str(c.connection_id ?? id),
        connection_name: strOrUndef(c.connection_name ?? c.name),
        retention_days: numOrNull(c.retention_days ?? c.override_days),
        effective_retention_days:
          numOrUndef(c.effective_retention_days ?? c.effective_days) ?? defaultDays,
        updated_at: strOrUndef(c.updated_at),
        updated_by: strOrNull(c.updated_by),
      });
    }
  }

  const runsRaw = obj.retention_runs ?? obj.runs;
  const retentionRuns: RetentionRun[] | undefined = Array.isArray(runsRaw)
    ? (runsRaw as unknown[]).map((item) => {
        const r = asRecord(item);
        return {
          id: strOrUndef(r.id ?? r.run_id),
          started_at: strOrUndef(r.started_at),
          completed_at: strOrNull(r.completed_at),
          status: strOrUndef(r.status),
          deleted_requests: numOrUndef(r.deleted_requests),
          deleted_executions: numOrUndef(r.deleted_executions),
          deleted_audit_events: numOrUndef(r.deleted_audit_events),
          error: strOrNull(r.error),
        };
      })
    : undefined;

  return {
    default_retention_days: defaultDays,
    updated_at: strOrUndef(obj.updated_at),
    updated_by: strOrNull(obj.updated_by),
    connections,
    retention_runs: retentionRuns,
  };
}

export async function getRetention(): Promise<RetentionResponse> {
  const data = await apiGet<unknown>("/api/v1/activity/retention");
  return normalizeRetention(data);
}

export async function updateDefaultRetention(
  defaultRetentionDays: number,
): Promise<void> {
  await apiPut<unknown>("/api/v1/activity/retention", {
    default_retention_days: defaultRetentionDays,
  });
}

export async function setConnectionRetention(
  connectionId: string,
  retentionDays: number | null,
): Promise<void> {
  await apiPut<unknown>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/retention`,
    { retention_days: retentionDays },
  );
}

