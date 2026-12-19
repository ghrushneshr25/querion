import type { UnifiedActivity } from "./types";

export function paramScalar(
  params: Record<string, unknown> | undefined,
  key: string,
): string {
  const raw = params?.[key];
  if (Array.isArray(raw)) return raw.length ? String(raw[0] ?? "") : "";
  return raw === undefined || raw === null ? "" : String(raw);
}

export function formatDateTime(value?: string | null): string {
  if (!value) return "—";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString(undefined, {
    year: "numeric",
    month: "short",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

export function formatDate(value?: string | null): string {
  if (!value) return "—";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleDateString(undefined, {
    year: "numeric",
    month: "short",
    day: "2-digit",
  });
}

export function formatDuration(ms?: number | null): string {
  if (ms === undefined || ms === null) return "—";
  if (ms < 1000) return `${Math.round(ms)} ms`;
  if (ms < 60000) return `${(ms / 1000).toFixed(2)} s`;
  const minutes = Math.floor(ms / 60000);
  const seconds = Math.round((ms % 60000) / 1000);
  return `${minutes}m ${seconds}s`;
}

export function formatNumber(value?: number | null): string {
  if (value === undefined || value === null || Number.isNaN(value)) return "—";
  return value.toLocaleString();
}

export function formatSeconds(seconds?: number | null): string {
  if (seconds === undefined || seconds === null) return "—";
  if (seconds < 60) return `${seconds}s`;
  if (seconds < 3600) {
    const mins = seconds / 60;
    return Number.isInteger(mins) ? `${seconds}s (${mins}m)` : `${seconds}s`;
  }
  if (seconds < 86400) {
    const hours = seconds / 3600;
    return Number.isInteger(hours)
      ? `${seconds}s (${hours}h)`
      : `${seconds}s (${hours.toFixed(1)}h)`;
  }
  return `${seconds}s (${(seconds / 86400).toFixed(1)}d)`;
}

export function toDateTimeLocal(value?: string | null): string {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  const pad = (part: number) => String(part).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export function fromDateTimeLocal(value: string): string | null {
  if (!value) return null;
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return null;
  return date.toISOString();
}

export function truncateMiddle(value: string, start = 8, end = 4): string {
  if (!value) return "—";
  if (value.length <= start + end + 1) return value;
  return `${value.slice(0, start)}…${value.slice(-end)}`;
}

export function shortId(value?: string | null): string {
  if (!value) return "—";
  return value.length > 14 ? `${value.slice(0, 8)}…` : value;
}

export function formatStatusLabel(status?: string | null): string {
  if (!status) return "—";
  return status
    .split(/[_\s-]+/)
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(" ");
}

export function actorTypeLabel(actorType?: string | null): string {
  switch ((actorType ?? "").toLowerCase()) {
    case "user":
      return "User";
    case "service_account":
      return "Service account";
    case "local_operator":
      return "Local operator";
    case "anonymous":
      return "Anonymous";
    default:
      return actorType || "Unknown";
  }
}

export interface ActorLike {
  actor_type?: string | null;
  user_id?: string | null;
  service_account_id?: string | null;
  client_id?: string | null;
  user_display?: string | null;
  username?: string | null;
  service_account_name?: string | null;
}

export function formatActor(record: ActorLike): string {
  if (record.service_account_name) return record.service_account_name;
  if (record.user_display) return record.user_display;
  if (record.username) return record.username;
  if (record.actor_type === "local_operator") return "Local operator";
  if (record.actor_type === "anonymous") return "Anonymous";
  if (record.service_account_id) return shortId(record.service_account_id);
  if (record.user_id) return shortId(record.user_id);
  if (record.client_id) return shortId(record.client_id);
  return "—";
}

export function unifiedActor(item: UnifiedActivity): string {
  const raw = item.raw as unknown as Record<string, unknown>;
  return formatActor({
    actor_type: item.actor_type ?? (raw.actor_type as string | undefined),
    user_id: raw.user_id as string | null | undefined,
    service_account_id: raw.service_account_id as string | null | undefined,
    client_id: raw.client_id as string | null | undefined,
    user_display: raw.user_display as string | null | undefined,
    username: raw.username as string | null | undefined,
    service_account_name: raw.service_account_name as string | null | undefined,
  });
}

export function roleLabel(code: string): string {
  switch (code) {
    case "admin":
      return "Admin";
    case "developer":
      return "Developer";
    case "read_only":
      return "Read-only";
    default:
      return code
        .split(/[_\s-]+/)
        .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
        .join(" ");
  }
}

export function csvToArray(value: string): string[] {
  return value
    .split(/[,\n]+/)
    .map((part) => part.trim())
    .filter(Boolean);
}

export async function copyToClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // fall through to legacy path
  }
  try {
    const area = document.createElement("textarea");
    area.value = text;
    area.setAttribute("readonly", "");
    area.className = "clipboard-proxy";
    document.body.appendChild(area);
    area.select();
    const ok = document.execCommand("copy");
    document.body.removeChild(area);
    return ok;
  } catch {
    return false;
  }
}

export function isExpired(value?: string | null): boolean {
  if (!value) return false;
  const time = Date.parse(value);
  return Number.isFinite(time) && time <= Date.now();
}

export function serviceAccountStatus(account: {
  enabled: boolean;
  expires_at?: string | null;
  expired?: boolean;
  status?: string;
}): { label: string; tone: "ok" | "warn" | "danger" | "muted" } {
  if (account.status) {
    const normalized = account.status.toLowerCase();
    if (normalized === "active" || normalized === "enabled") {
      return { label: "Active", tone: "ok" };
    }
    if (normalized === "disabled") return { label: "Disabled", tone: "danger" };
    if (normalized === "expired") return { label: "Expired", tone: "warn" };
  }
  if (!account.enabled) return { label: "Disabled", tone: "danger" };
  if (account.expired || isExpired(account.expires_at)) {
    return { label: "Expired", tone: "warn" };
  }
  return { label: "Active", tone: "ok" };
}
