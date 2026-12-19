import { useEffect, useMemo, useState, type FormEvent } from "react";
import { useApp } from "../../context";
import { fromDateTimeLocal, toDateTimeLocal } from "../../format";
import type { ActivityFilters } from "../../types";

const PRESETS: Array<{ id: string; label: string; ms?: number }> = [
  { id: "1h", label: "Last hour", ms: 60 * 60 * 1000 },
  { id: "24h", label: "Last 24 hours", ms: 24 * 60 * 60 * 1000 },
  { id: "7d", label: "Last 7 days", ms: 7 * 24 * 60 * 60 * 1000 },
  { id: "30d", label: "Last 30 days", ms: 30 * 24 * 60 * 60 * 1000 },
  { id: "custom", label: "Custom" },
];

const EVENT_TYPES = [
  "auth",
  "authorization",
  "user_management",
  "connection_management",
  "configuration",
  "administrative",
  "database_operation",
];

const STATUSES = [
  "success",
  "failure",
  "denied",
  "cancelled",
  "in_progress",
  "running",
  "timeout",
];

export function defaultActivityRange(): { from: string; to: string } {
  const to = new Date();
  const from = new Date(to.getTime() - 24 * 60 * 60 * 1000);
  return { from: from.toISOString(), to: to.toISOString() };
}

function rangeForPreset(ms: number): { from: string; to: string } {
  const to = new Date();
  const from = new Date(to.getTime() - ms);
  return { from: from.toISOString(), to: to.toISOString() };
}

function detectPreset(filters: ActivityFilters): string {
  if (!filters.from || !filters.to) return "custom";
  const fromMs = Date.parse(filters.from);
  const toMs = Date.parse(filters.to);
  if (!Number.isFinite(fromMs) || !Number.isFinite(toMs)) return "custom";
  const span = toMs - fromMs;
  for (const preset of PRESETS) {
    if (preset.ms && Math.abs(span - preset.ms) < 2 * 60 * 1000) return preset.id;
  }
  return "custom";
}

function cleanFilters(draft: ActivityFilters, limit?: number): ActivityFilters {
  const next: ActivityFilters = {};
  const keys: Array<keyof ActivityFilters> = [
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
  ];
  for (const key of keys) {
    const value = draft[key];
    if (typeof value === "string" && value.trim()) {
      (next[key] as string) = value.trim();
    }
  }
  if (limit !== undefined) next.limit = limit;
  return next;
}

interface Props {
  value: ActivityFilters;
  onApply: (next: ActivityFilters) => void;
  loading?: boolean;
  compact?: boolean;
  timeOnly?: boolean;
}

export default function ActivityFilters({
  value,
  onApply,
  loading = false,
  compact = false,
  timeOnly = false,
}: Props) {
  const { entries } = useApp();
  const [draft, setDraft] = useState<ActivityFilters>(value);
  const [preset, setPreset] = useState<string>(() => detectPreset(value));
  const valueKey = useMemo(() => JSON.stringify(value), [value]);

  useEffect(() => {
    setDraft(value);
    setPreset(detectPreset(value));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [valueKey]);

  function update<K extends keyof ActivityFilters>(key: K, next: ActivityFilters[K]) {
    setDraft((current) => ({ ...current, [key]: next }));
  }

  function onPresetChange(next: string) {
    setPreset(next);
    const preset = PRESETS.find((item) => item.id === next);
    if (preset?.ms) {
      const range = rangeForPreset(preset.ms);
      setDraft((current) => ({ ...current, from: range.from, to: range.to }));
    }
  }

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    onApply(cleanFilters(draft, value.limit));
  }

  function handleReset() {
    const range = defaultActivityRange();
    setPreset("24h");
    const reset: ActivityFilters = { ...range };
    if (value.limit !== undefined) reset.limit = value.limit;
    setDraft(reset);
    onApply(reset);
  }

  const connections = entries.filter((entry) => Boolean(entry.profile.id));

  return (
    <form
      className={`filter-panel${compact ? " compact" : ""}`}
      onSubmit={handleSubmit}
    >
      <datalist id="activity-event-types">
        {EVENT_TYPES.map((eventType) => (
          <option key={eventType} value={eventType} />
        ))}
      </datalist>

      <div className="filter-head">
        <div>
          <h3>Filters</h3>
          <p>Time range defaults to the last 24 hours. All times are local.</p>
        </div>
        <div className="row-actions">
          <button
            className="button small"
            type="button"
            disabled={loading}
            onClick={handleReset}
          >
            Reset
          </button>
          <button className="button small primary" type="submit" disabled={loading}>
            {loading ? "Loading…" : "Apply filters"}
          </button>
        </div>
      </div>

      <div className="filter-grid">
        <label className="field">
          <span>Time range</span>
          <select value={preset} onChange={(event) => onPresetChange(event.target.value)}>
            {PRESETS.map((item) => (
              <option key={item.id} value={item.id}>
                {item.label}
              </option>
            ))}
          </select>
        </label>
        <label className="field">
          <span>From</span>
          <input
            type="datetime-local"
            value={toDateTimeLocal(draft.from)}
            onChange={(event) => {
              setPreset("custom");
              update("from", fromDateTimeLocal(event.target.value) ?? undefined);
            }}
          />
        </label>
        <label className="field">
          <span>To</span>
          <input
            type="datetime-local"
            value={toDateTimeLocal(draft.to)}
            onChange={(event) => {
              setPreset("custom");
              update("to", fromDateTimeLocal(event.target.value) ?? undefined);
            }}
          />
        </label>
        {!timeOnly ? (
          <>
            <label className="field">
              <span>Connection</span>
              <select
                value={draft.connection_id ?? ""}
                onChange={(event) =>
                  update("connection_id", event.target.value || undefined)
                }
              >
                <option value="">All accessible connections</option>
                {connections.map((entry) => (
                  <option key={entry.profile.id} value={entry.profile.id}>
                    {entry.profile.name}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              <span>User subject</span>
              <input
                value={draft.user_id ?? ""}
                placeholder="User subject or username"
                onChange={(event) => update("user_id", event.target.value || undefined)}
              />
            </label>
            <label className="field">
              <span>Service account</span>
              <input
                value={draft.service_account_id ?? ""}
                placeholder="Client ID or service account ID"
                onChange={(event) =>
                  update("service_account_id", event.target.value || undefined)
                }
              />
            </label>
            <label className="field">
              <span>Client ID</span>
              <input
                value={draft.client_id ?? ""}
                placeholder="Session or OAuth client ID"
                onChange={(event) => update("client_id", event.target.value || undefined)}
              />
            </label>
            <label className="field">
              <span>Source IP</span>
              <input
                value={draft.source_ip ?? ""}
                placeholder="127.0.0.1"
                onChange={(event) => update("source_ip", event.target.value || undefined)}
              />
            </label>
            <label className="field">
              <span>Event type</span>
              <input
                list="activity-event-types"
                value={draft.event_type ?? ""}
                placeholder="auth, authorization…"
                onChange={(event) =>
                  update("event_type", event.target.value || undefined)
                }
              />
            </label>
            <label className="field">
              <span>Operation</span>
              <input
                value={draft.operation ?? ""}
                placeholder="HTTP route or tool name"
                onChange={(event) => update("operation", event.target.value || undefined)}
              />
            </label>
            <label className="field">
              <span>Status</span>
              <select
                value={draft.status ?? ""}
                onChange={(event) => update("status", event.target.value || undefined)}
              >
                <option value="">Any status</option>
                {STATUSES.map((status) => (
                  <option key={status} value={status}>
                    {status.replace(/_/g, " ")}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              <span>Request ID</span>
              <input
                value={draft.request_id ?? ""}
                placeholder="Request UUID"
                onChange={(event) =>
                  update("request_id", event.target.value || undefined)
                }
              />
            </label>
            <label className="field">
              <span>Execution ID</span>
              <input
                value={draft.execution_id ?? ""}
                placeholder="Execution UUID"
                onChange={(event) =>
                  update("execution_id", event.target.value || undefined)
                }
              />
            </label>
            <label className="field">
              <span>Query fingerprint</span>
              <input
                value={draft.query_fingerprint ?? ""}
                placeholder="SHA-256 hex digest"
                onChange={(event) =>
                  update("query_fingerprint", event.target.value || undefined)
                }
              />
            </label>
          </>
        ) : null}
      </div>
    </form>
  );
}
