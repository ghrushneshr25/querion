import type {
  AccessGrant,
  AccessLevel,
  Actor,
  Capability,
  ListResponse,
  PlatformSettings,
  PrincipalType,
  Role,
  ScopeInfo,
  SessionResponse,
} from "../types";

export function asRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

export function str(value: unknown, fallback = ""): string {
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  return fallback;
}

export function strOrUndef(value: unknown): string | undefined {
  if (value === undefined || value === null) return undefined;
  const result = str(value);
  return result === "" ? undefined : result;
}

export function strOrNull(value: unknown): string | null {
  if (value === undefined || value === null) return null;
  const result = str(value);
  return result === "" ? null : result;
}

export function numOrUndef(value: unknown): number | undefined {
  if (typeof value === "number" && Number.isFinite(value)) return value;
  if (typeof value === "string" && value.trim() !== "") {
    const parsed = Number(value);
    if (Number.isFinite(parsed)) return parsed;
  }
  return undefined;
}

export function numOrNull(value: unknown): number | null {
  const parsed = numOrUndef(value);
  return parsed === undefined ? null : parsed;
}

export function boolOrUndef(value: unknown): boolean | undefined {
  if (typeof value === "boolean") return value;
  if (value === "true") return true;
  if (value === "false") return false;
  return undefined;
}

export function asStringArray(value: unknown): string[] {
  if (typeof value === "string") {
    return value
      .split(/[,\s]+/)
      .map((part) => part.trim())
      .filter(Boolean);
  }
  if (!Array.isArray(value)) return [];
  return value
    .map((item) => {
      if (typeof item === "string") return item;
      if (typeof item === "number") return String(item);
      return "";
    })
    .filter(Boolean);
}

export function pickArray<T = unknown>(data: unknown, keys: string[]): T[] {
  if (Array.isArray(data)) return data as T[];
  if (data && typeof data === "object") {
    const obj = data as Record<string, unknown>;
    for (const key of keys) {
      if (Array.isArray(obj[key])) return obj[key] as T[];
    }
  }
  return [];
}

export function toListResponse<T>(
  data: unknown,
  keys: string[] = ["items"],
): ListResponse<T> {
  if (Array.isArray(data)) {
    return { items: data as T[], next_cursor: null };
  }
  const obj = asRecord(data);
  let items: T[] = [];
  for (const key of [...keys, "items"]) {
    if (Array.isArray(obj[key])) {
      items = obj[key] as T[];
      break;
    }
  }
  const nextRaw = obj.next_cursor ?? obj.nextCursor ?? null;
  return {
    items,
    next_cursor: typeof nextRaw === "string" && nextRaw ? nextRaw : null,
  };
}

export function normalizeAccessLevel(value: unknown): AccessLevel | null {
  if (typeof value !== "string") return null;
  const normalized = value.trim().toLowerCase();
  if (normalized === "read" || normalized === "write" || normalized === "full") {
    return normalized;
  }
  return null;
}

export function normalizeSession(raw: unknown): SessionResponse {
  const obj = asRecord(raw);
  const actorRaw = asRecord(obj.actor ?? obj);
  const actorRolesRaw = actorRaw.roles ?? obj.roles;
  const actorRoles = Array.isArray(actorRolesRaw)
    ? (actorRolesRaw.filter((role) => typeof role === "string") as string[])
    : asStringArray(actorRolesRaw);
  const roles = Array.from(new Set(actorRoles));
  const capabilitiesRaw = obj.capabilities ?? actorRaw.capabilities;
  const capabilities = Array.isArray(capabilitiesRaw)
    ? (capabilitiesRaw.filter((item) => typeof item === "string") as Capability[])
    : [];
  const authenticatedRaw = boolOrUndef(obj.authenticated ?? obj.authenticated_flag);
  const actor: Actor = {
    type: str(actorRaw.type ?? actorRaw.actor_type, "user"),
    display_name: strOrUndef(actorRaw.display_name ?? actorRaw.displayName ?? actorRaw.name),
    username: strOrUndef(actorRaw.username ?? actorRaw.preferred_username),
    email: strOrUndef(actorRaw.email),
    subject: strOrUndef(actorRaw.subject ?? actorRaw.sub),
    roles,
  };
  const connectionAccess: Record<string, AccessLevel> = {};
  const accessRaw = obj.connection_access ?? obj.connectionAccess;
  if (accessRaw && typeof accessRaw === "object" && !Array.isArray(accessRaw)) {
    for (const [id, level] of Object.entries(accessRaw)) {
      const normalized = normalizeAccessLevel(level);
      if (normalized) connectionAccess[id] = normalized;
    }
  }
  return {
    edition: strOrUndef(obj.edition),
    actor,
    capabilities,
    authenticated:
      authenticatedRaw !== undefined
        ? authenticatedRaw
        : Boolean(actorRaw.username || actorRaw.subject || actorRaw.type) &&
          obj.authenticated !== false,
    roles,
    connection_access: connectionAccess,
  };
}

export function normalizeRole(raw: unknown): Role {
  const obj = asRecord(raw);
  const name = str(obj.name ?? obj.role_name ?? obj.code ?? obj.role_code).trim();
  const scopesRaw = obj.scopes ?? obj.permissions ?? obj.capabilities ?? [];
  const scopes = Array.isArray(scopesRaw)
    ? scopesRaw
        .map((item) => {
          if (typeof item === "string") return item.trim();
          const scope = asRecord(item);
          return str(
            scope.name ?? scope.scope ?? scope.permission ?? scope.capability ?? scope.code,
          ).trim();
        })
        .filter(Boolean)
    : asStringArray(scopesRaw);
  const builtInRaw = boolOrUndef(obj.built_in ?? obj.builtIn ?? obj.is_builtin);
  const builtIn =
    builtInRaw !== undefined
      ? builtInRaw
      : ["admin", "developer", "read_only"].includes(name);
  return {
    name,
    description: str(obj.description),
    built_in: builtIn,
    scopes: Array.from(new Set(scopes)),
  };
}

export function normalizeScope(raw: unknown): ScopeInfo | null {
  if (typeof raw === "string") {
    const name = raw.trim();
    return name ? { name } : null;
  }
  const obj = asRecord(raw);
  const name = str(obj.name ?? obj.scope ?? obj.code ?? obj.id).trim();
  if (!name) return null;
  return {
    name,
    description: strOrUndef(obj.description),
  };
}

function normalizePrincipalType(value: unknown): PrincipalType | null {
  const normalized = str(value).trim().toLowerCase().replace(/[\s-]+/g, "_");
  if (normalized === "user" || normalized === "users") return "user";
  if (
    normalized === "service_account" ||
    normalized === "serviceaccount" ||
    normalized === "service_accounts"
  ) {
    return "service_account";
  }
  return null;
}

export function normalizeAccessGrant(raw: unknown): AccessGrant | null {
  const obj = asRecord(raw);
  let principalType = normalizePrincipalType(
    obj.principal_type ?? obj.principalType ?? obj.type,
  );
  if (!principalType) {
    if (
      obj.user_id !== undefined ||
      obj.username !== undefined ||
      obj.subject !== undefined
    ) {
      principalType = "user";
    } else if (obj.client_id !== undefined || obj.service_account_id !== undefined) {
      principalType = "service_account";
    }
  }
  const principalId = str(
    obj.principal_id ??
      obj.principalId ??
      obj.subject ??
      obj.username ??
      obj.user_id ??
      obj.client_id ??
      obj.service_account_id ??
      obj.id,
  ).trim();
  if (!principalType || !principalId) return null;
  const level = normalizeAccessLevel(
    obj.access_level ?? obj.accessLevel ?? obj.level,
  );
  if (!level) return null;
  return {
    principal_type: principalType,
    principal_id: principalId,
    access_level: level,
    granted_at: strOrUndef(obj.granted_at ?? obj.grantedAt),
  };
}

export function normalizeConnectionAccess(raw: unknown): AccessGrant[] {
  const obj = asRecord(raw);
  const nested = asRecord(obj.access ?? obj.connection_access ?? obj.data);
  let entries: unknown[] = [];
  if (Array.isArray(raw)) {
    entries = raw;
  } else if (Array.isArray(obj.items)) {
    entries = obj.items;
  } else if (Array.isArray(nested.items)) {
    entries = nested.items;
  } else if (Array.isArray(obj.grants)) {
    entries = obj.grants;
  } else if (Array.isArray(nested.grants)) {
    entries = nested.grants;
  } else if (Array.isArray(obj.access)) {
    entries = obj.access;
  } else {
    if (Array.isArray(obj.users)) {
      entries.push(
        ...obj.users.map((item) => ({ ...asRecord(item), principal_type: "user" })),
      );
    }
    const serviceAccounts =
      obj.service_accounts ?? obj.serviceAccounts ?? nested.service_accounts;
    if (Array.isArray(serviceAccounts)) {
      entries.push(
        ...serviceAccounts.map((item) => ({
          ...asRecord(item),
          principal_type: "service_account",
        })),
      );
    }
  }
  const grants: AccessGrant[] = [];
  for (const entry of entries) {
    const grant = normalizeAccessGrant(entry);
    if (grant) grants.push(grant);
  }
  return grants;
}

export function normalizeSettings(raw: unknown): PlatformSettings {
  const root = asRecord(raw);
  const obj = root.settings ? asRecord(root.settings) : root;
  const queryModeRaw = str(obj.query_text_mode ?? obj.queryTextMode, "full");
  const queryMode: PlatformSettings["query_text_mode"] =
    queryModeRaw === "redacted" || queryModeRaw === "disabled" ? queryModeRaw : "full";
  return {
    default_retention_days:
      numOrUndef(obj.default_retention_days ?? obj.defaultRetentionDays) ?? 180,
    slow_query_threshold_ms:
      numOrUndef(obj.slow_query_threshold_ms ?? obj.slowQueryThresholdMs) ?? 1000,
    query_text_mode: queryMode,
    audit_failure_policy: strOrUndef(obj.audit_failure_policy) ?? "fail_closed",
    updated_at: strOrUndef(obj.updated_at),
    updated_by: strOrNull(obj.updated_by),
  };
}
