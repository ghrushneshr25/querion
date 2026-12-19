import { useEffect, useState, type FormEvent } from "react";
import {
  errorMessage,
  getRetention,
  setConnectionRetention,
} from "../api";
import { useAuth } from "../auth/AuthContext";
import { useApp } from "../context";
import { formatDateTime, formatNumber } from "../format";
import { useAsyncData } from "../hooks";
import { ErrorBanner, ForbiddenState, LoadingCard } from "./States";

export default function ConnectionRetentionPanel({
  connectionId,
  connectionName,
}: {
  connectionId: string;
  connectionName: string;
}) {
  const { can, accessLevel } = useAuth();
  const { notify } = useApp();
  const canRead = can("activity.read");
  const canEdit = can("retention.manage") || accessLevel(connectionId) === "full";
  const retention = useAsyncData(
    () => (canRead ? getRetention() : Promise.resolve(null)),
    [canRead],
  );
  const [mode, setMode] = useState<"inherit" | "custom">("inherit");
  const [days, setDays] = useState("90");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [tick, setTick] = useState(0);

  useEffect(() => {
    if (!retention.data) return;
    const override = retention.data.connections.find(
      (entry) => entry.connection_id === connectionId,
    );
    if (override && override.retention_days !== null) {
      setMode("custom");
      setDays(String(override.retention_days));
    } else {
      setMode("inherit");
      setDays(String(retention.data.default_retention_days));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [retention.data, connectionId, tick]);

  if (!canRead) {
    return (
      <ForbiddenState message="Retention settings require the activity.read scope." />
    );
  }

  if (retention.error && !retention.data) {
    return (
      <ErrorBanner
        title="Could not load retention settings."
        message={retention.error}
        onRetry={retention.reload}
      />
    );
  }

  if (retention.loading && !retention.data) {
    return <LoadingCard label="Loading retention settings…" />;
  }

  const data = retention.data;
  if (!data) {
    return (
      <div className="empty-state">
        <h3>Retention unavailable</h3>
        <p>No retention policy could be loaded.</p>
      </div>
    );
  }

  const override = data.connections.find(
    (entry) => entry.connection_id === connectionId,
  );
  const overrideDays = override?.retention_days ?? null;
  const effectiveDays = overrideDays ?? data.default_retention_days;
  const globalDefaultDays = data.default_retention_days;

  async function onSubmit(event: FormEvent) {
    event.preventDefault();
    let nextDays: number | null = null;
    if (mode === "custom") {
      const parsed = Number(days);
      if (!Number.isInteger(parsed) || parsed < 1 || parsed > 3650) {
        setError("Retention days must be a whole number between 1 and 3650.");
        return;
      }
      nextDays = parsed;
    }
    if (
      !window.confirm(
        mode === "custom"
          ? `Set audit retention for ${connectionName} to ${nextDays} days? Existing records older than this become eligible for cleanup on the next retention run.`
          : `Clear the audit retention override for ${connectionName} and inherit the global default (${globalDefaultDays} days)?`,
      )
    ) {
      return;
    }
    setSaving(true);
    setError("");
    try {
      await setConnectionRetention(connectionId, nextDays);
      notify(
        nextDays === null
          ? "Connection now inherits the global retention default."
          : `Connection retention set to ${nextDays} days.`,
        "ok",
      );
      setTick((value) => value + 1);
      retention.reload();
    } catch (err) {
      setError(errorMessage(err, "Could not update connection retention."));
    } finally {
      setSaving(false);
    }
  }

  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h3>Audit retention</h3>
          <p className="panel-sub">
            Retention controls how long requests, query executions and audit events
            for this connection are kept before the retention worker deletes them.
          </p>
        </div>
        <div className="row-actions">
          <span className="badge badge-info">
            Effective: {formatNumber(effectiveDays)} days
          </span>
          <button
            className="button small"
            type="button"
            onClick={() => {
              setTick((value) => value + 1);
              retention.reload();
            }}
          >
            Refresh
          </button>
        </div>
      </div>

      {retention.error ? (
        <div className="form-message error" role="alert">
          {retention.error}
        </div>
      ) : null}

      <dl className="detail-grid compact-grid">
        <div className="detail-field">
          <dt>Policy source</dt>
          <dd>
            {overrideDays === null
              ? `Inherits global default (${data.default_retention_days} days)`
              : `Connection override (${overrideDays} days)`}
          </dd>
        </div>
        <div className="detail-field">
          <dt>Global default</dt>
          <dd>{formatNumber(data.default_retention_days)} days</dd>
        </div>
        <div className="detail-field">
          <dt>Override updated</dt>
          <dd>{override?.updated_at ? formatDateTime(override.updated_at) : "—"}</dd>
        </div>
        <div className="detail-field">
          <dt>Override updated by</dt>
          <dd>{override?.updated_by || "—"}</dd>
        </div>
      </dl>

      {canEdit ? (
        <form className="form-section inset-section" onSubmit={(event) => void onSubmit(event)}>
          <h3>Change retention for {connectionName}</h3>
          <div className="retention-options">
            <label className="check-field">
              <input
                type="radio"
                name="retention-mode"
                checked={mode === "inherit"}
                disabled={saving}
                onChange={() => setMode("inherit")}
              />
              <span>
                Inherit global default
                <small>
                  Currently {data.default_retention_days} days. Changing the global
                  default in Settings updates this connection automatically.
                </small>
              </span>
            </label>
            <label className="check-field">
              <input
                type="radio"
                name="retention-mode"
                checked={mode === "custom"}
                disabled={saving}
                onChange={() => setMode("custom")}
              />
              <span>
                Custom override
                <small>Set a connection-specific retention between 1 and 3650 days.</small>
              </span>
            </label>
          </div>
          {mode === "custom" ? (
            <label className="field retention-days-field">
              <span>Retention days</span>
              <input
                type="number"
                min={1}
                max={3650}
                value={days}
                disabled={saving}
                onChange={(event) => setDays(event.target.value)}
              />
              <small>Existing records older than the new cutoff become eligible on the next run.</small>
            </label>
          ) : null}
          {error ? (
            <div className="form-message error" role="alert">
              {error}
            </div>
          ) : null}
          <div className="row-actions">
            <button className="button primary small" type="submit" disabled={saving}>
              {saving ? "Saving…" : "Save retention"}
            </button>
          </div>
        </form>
      ) : (
        <div className="form-message info">
          You can view retention but need the retention.manage scope or full
          connection access to change the override.
        </div>
      )}
    </section>
  );
}
