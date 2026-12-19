import type { ActivityFilters } from "./types";

const FILTER_KEYS = [
  "from",
  "to",
  "connection_id",
  "user_id",
  "service_account_id",
  "client_id",
  "source_ip",
  "protocol",
  "operation",
  "event_type",
  "status",
  "request_id",
  "execution_id",
  "query_fingerprint",
  "tool_name",
] as const;

export function filtersFromParams(params: URLSearchParams): ActivityFilters {
  const filters: ActivityFilters = {};
  for (const key of FILTER_KEYS) {
    const value = params.get(key);
    if (value) {
      filters[key] = value;
    }
  }
  return filters;
}

export function applyFiltersToParams(
  current: URLSearchParams,
  filters: ActivityFilters,
): URLSearchParams {
  const next = new URLSearchParams(current);
  for (const key of FILTER_KEYS) {
    const value = filters[key];
    if (typeof value === "string" && value.trim()) {
      next.set(key, value.trim());
    } else {
      next.delete(key);
    }
  }
  next.delete("cursor");
  return next;
}

export function withCursorParam(
  current: URLSearchParams,
  cursor: string | undefined,
): URLSearchParams {
  const next = new URLSearchParams(current);
  if (cursor) next.set("cursor", cursor);
  else next.delete("cursor");
  return next;
}
