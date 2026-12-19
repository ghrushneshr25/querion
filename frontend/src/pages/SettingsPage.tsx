import { useEffect, useState, type FormEvent } from "react";
import { Link, useSearchParams } from "react-router-dom";
import {
  errorMessage,
  getPlatformStatus,
  getSettings,
  updateDefaultRetention,
  updateSettings,
} from "../api";
import { useAuth } from "../auth/AuthContext";
import {
  ErrorBanner,
  ForbiddenState,
  LoadingCard,
} from "../components/States";
import Tabs, { type TabItem } from "../components/Tabs";
import { useApp } from "../context";
import {
  formatDateTime,
  formatNumber,
  formatStatusLabel,
} from "../format";
import { useAsyncData } from "../hooks";
import type { PlatformStatus } from "../types";

const TABS: TabItem[] = [
  { id: "general", label: "General & Retention" },
  { id: "authentication", label: "Authentication & Platform" },
];

function boolTone(ok: boolean | undefined): string {
  if (ok === undefined) return "badge-muted";
  return ok ? "badge-ok" : "badge-danger";
}

function PlatformSummary({ status }: { status: PlatformStatus }) {
  const schemaVersion =
    status.schema_version ??
    status.schema?.version ??
    status.migrations?.current_version;
  const migrationsStatus =
    status.migrations?.status ?? status.schema?.status ?? "unknown";
  const pending = status.migrations?.pending ?? status.schema?.pending_count;
  const dbOk =
    status.database?.ok ??
    status.database?.healthy ??
    (status.db_health
      ? status.db_health === "ok" || status.db_health === "healthy"
      : undefined);
  const identityProvider =
    status.auth_provider ??
    status.identity_provider ??
    status.sso?.status ??
    "Local + SSO";
  return (
    <dl className="detail-grid compact-grid">
      <div className="detail-field">
        <dt>Version</dt>
        <dd>{status.version ?? status.instance?.version ?? "—"}</dd>
      </div>
      <div className="detail-field">
        <dt>Instance ID</dt>
        <dd className="mono-text">{status.instance_id ?? status.instance?.id ?? "—"}</dd>
      </div>
      <div className="detail-field">
        <dt>Database health</dt>
        <dd>
          <span className={`badge ${boolTone(dbOk)}`}>
            {dbOk === undefined ? "Unknown" : dbOk ? "Healthy" : "Unavailable"}
          </span>
          {status.database?.latency_ms !== undefined ? (
            <span className="muted small"> · {status.database.latency_ms} ms</span>
          ) : null}
        </dd>
      </div>
      <div className="detail-field">
        <dt>Schema version</dt>
        <dd>{schemaVersion ?? "—"}</dd>
      </div>
      <div className="detail-field">
        <dt>Migrations</dt>
        <dd>
          {formatStatusLabel(migrationsStatus)}
          {pending !== undefined ? ` · ${pending} pending` : ""}
        </dd>
      </div>
      <div className="detail-field">
        <dt>Identity provider</dt>
        <dd>{identityProvider}</dd>
      </div>
      <div className="detail-field">
        <dt>SSO provider</dt>
        <dd className="mono-text">
          {status.sso?.issuer ?? status.sso?.name ?? "Not configured"}
        </dd>
      </div>
      <div className="detail-field">
        <dt>SSO status</dt>
        <dd>{status.sso?.enabled ? "Enabled" : "Disabled / not configured"}</dd>
      </div>
      {status.database?.error ? (
        <div className="detail-field wide">
          <dt>Database error</dt>
          <dd>{status.database.error}</dd>
        </div>
      ) : null}
    </dl>
  );
}

export default function SettingsPage() {
  const { session, can } = useAuth();
  const { notify } = useApp();
  const [searchParams, setSearchParams] = useSearchParams();
  const requestedTab = searchParams.get("tab");
  const activeTab = requestedTab === "authentication" ? "authentication" : "general";
  const canManageRetention = can("retention.manage");
  const canManagePlatform = can("platform.manage");

  const settingsQuery = useAsyncData(getSettings, []);
  const statusQuery = useAsyncData(
    () => getPlatformStatus().catch(() => null),
    [],
  );

  const [retentionDays, setRetentionDays] = useState("180");
  const [retentionSaving, setRetentionSaving] = useState(false);
  const [retentionError, setRetentionError] = useState("");
  const [queryMode, setQueryMode] = useState<"full" | "redacted" | "disabled">("full");
  const [slowMs, setSlowMs] = useState("1000");
  const [captureSaving, setCaptureSaving] = useState(false);
  const [captureError, setCaptureError] = useState("");

  useEffect(() => {
    if (!settingsQuery.data) return;
    setRetentionDays(String(settingsQuery.data.default_retention_days));
    setQueryMode(settingsQuery.data.query_text_mode);
    setSlowMs(String(settingsQuery.data.slow_query_threshold_ms));
  }, [settingsQuery.data]);

  function setTab(next: string) {
    const params = new URLSearchParams(searchParams);
    if (next === "general") params.delete("tab");
    else params.set("tab", next);
    setSearchParams(params, { replace: true });
  }

  if (settingsQuery.errorStatus === 403 && !settingsQuery.data) {
    return (
      <section className="page">
        <ForbiddenState message="Reading platform settings requires an authenticated dashboard session." />
      </section>
    );
  }

  if (settingsQuery.loading && !settingsQuery.data) {
    return (
      <section className="page">
        <LoadingCard label="Loading settings…" />
      </section>
    );
  }

  if (settingsQuery.error && !settingsQuery.data) {
    return (
      <section className="page">
        <ErrorBanner
          title="Could not load settings."
          message={settingsQuery.error}
          onRetry={settingsQuery.reload}
        />
      </section>
    );
  }

  const settings = settingsQuery.data;
  if (!settings) {
    return (
      <section className="page">
        <ErrorBanner
          title="Could not load settings."
          message="The platform returned no settings."
          onRetry={settingsQuery.reload}
        />
      </section>
    );
  }

  const savedQueryMode = settings.query_text_mode;
  const savedSlowMs = settings.slow_query_threshold_ms;
  const retentionDirty =
    Number(retentionDays) !== settings.default_retention_days ||
    retentionDays.trim() === "";
  const captureDirty = queryMode !== savedQueryMode || Number(slowMs) !== savedSlowMs;

  async function onSaveRetention(event: FormEvent) {
    event.preventDefault();
    const parsed = Number(retentionDays);
    if (!Number.isInteger(parsed) || parsed < 1 || parsed > 3650) {
      setRetentionError("Retention days must be a whole number between 1 and 3650.");
      return;
    }
    if (
      !window.confirm(
        `Set the global default retention to ${parsed} days? Connections without an override and platform-scoped events use this value; older records become eligible on the next retention run.`,
      )
    ) {
      return;
    }
    setRetentionSaving(true);
    setRetentionError("");
    try {
      await updateDefaultRetention(parsed);
      notify(`Global default retention set to ${parsed} days.`, "ok");
      settingsQuery.reload();
      statusQuery.reload();
    } catch (err) {
      setRetentionError(errorMessage(err, "Could not update retention."));
    } finally {
      setRetentionSaving(false);
    }
  }

  async function onSaveCapture(event: FormEvent) {
    event.preventDefault();
    const parsedSlow = Number(slowMs);
    if (!Number.isInteger(parsedSlow) || parsedSlow <= 0) {
      setCaptureError("Slow query threshold must be a positive whole number of milliseconds.");
      return;
    }
    if (queryMode !== savedQueryMode) {
      const warning =
        queryMode === "disabled"
          ? "Disabling query text capture stores only fingerprints for new executions. Continue?"
          : queryMode === "redacted"
            ? "Redacting query text replaces literals and sensitive patterns before storage. Continue?"
            : "Full query text storage captures SQL text with pattern-based secret redaction. Continue?";
      if (!window.confirm(warning)) return;
    }
    setCaptureSaving(true);
    setCaptureError("");
    try {
      await updateSettings({
        query_text_mode: queryMode,
        slow_query_threshold_ms: parsedSlow,
      });
      notify("Query capture and slow-query settings updated.", "ok");
      settingsQuery.reload();
      statusQuery.reload();
    } catch (err) {
      setCaptureError(errorMessage(err, "Could not update settings."));
    } finally {
      setCaptureSaving(false);
    }
  }

  const actor = session?.actor;
  const displayName = actor?.display_name || actor?.username || "—";

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <h2>Settings</h2>
          <p>
            Retention, query capture and platform configuration. Identity and sign-in
            are configured in the server config file and shown here as read-only information.
          </p>
        </div>
        <div className="row-actions">
          <button
            className="button small"
            type="button"
            disabled={settingsQuery.loading}
            onClick={() => {
              settingsQuery.reload();
              statusQuery.reload();
            }}
          >
            Refresh
          </button>
          <Link className="button small" to="/status">
            Runtime status
          </Link>
        </div>
      </div>

      <Tabs items={TABS} active={activeTab} onChange={setTab} label="Settings sections" />

      {settingsQuery.error ? (
        <ErrorBanner
          title="Could not refresh settings."
          message={settingsQuery.error}
          onRetry={settingsQuery.reload}
        />
      ) : null}

      {activeTab === "general" ? (
        <div className="detail-stack">
          <section className="panel">
            <div className="panel-head">
              <div>
                <h3>Audit retention</h3>
                <p className="panel-sub">
                  Global default for requests, query executions and audit events.
                  Connections without an override inherit this value. Per-connection
                  overrides live on each connection&apos;s Audit Retention tab.
                </p>
              </div>
              <span className="badge badge-muted">
                Updated{" "}
                {settings.updated_at ? formatDateTime(settings.updated_at) : "—"}
              </span>
            </div>

            {!canManageRetention ? (
              <div className="form-message info">
                You can view the global retention default. Changing it requires the
                retention.manage scope.
              </div>
            ) : null}

            <form className="form-stack" onSubmit={(event) => void onSaveRetention(event)}>
              <div className="form-grid">
                <label className="field">
                  <span>Default retention (days)</span>
                  <input
                    type="number"
                    min={1}
                    max={3650}
                    value={retentionDays}
                    disabled={!canManageRetention || retentionSaving}
                    onChange={(event) => setRetentionDays(event.target.value)}
                  />
                  <small>
                    Whole days between 1 and 3650. Current value:{" "}
                    {formatNumber(settings.default_retention_days)} days.
                  </small>
                </label>
              </div>
              {retentionError ? (
                <div className="form-message error" role="alert">
                  {retentionError}
                </div>
              ) : null}
              <div className="row-actions">
                <button
                  className="button primary small"
                  type="submit"
                  disabled={!canManageRetention || retentionSaving || !retentionDirty}
                >
                  {retentionSaving ? "Saving…" : "Save retention"}
                </button>
                <button
                  className="button small"
                  type="button"
                  disabled={!canManageRetention || retentionSaving || !retentionDirty}
                  onClick={() =>
                    setRetentionDays(String(settings.default_retention_days))
                  }
                >
                  Reset
                </button>
              </div>
            </form>
          </section>

          <section className="panel">
            <div className="panel-head">
              <div>
                <h3>Query capture & slow queries</h3>
                <p className="panel-sub">
                  Query text mode controls what is stored alongside deterministic query
                  fingerprints. The slow-query threshold drives overview metrics and
                  the slow-query view.
                </p>
              </div>
            </div>

            {!canManagePlatform ? (
              <div className="form-message info">
                You can view query capture settings. Changing them requires the
                platform.manage scope.
              </div>
            ) : null}

            <form className="form-stack" onSubmit={(event) => void onSaveCapture(event)}>
              <div className="form-grid">
                <label className="field">
                  <span>Query text mode</span>
                  <select
                    value={queryMode}
                    disabled={!canManagePlatform || captureSaving}
                    onChange={(event) =>
                      setQueryMode(
                        event.target.value as "full" | "redacted" | "disabled",
                      )
                    }
                  >
                    <option value="full">Full (pattern redaction applied)</option>
                    <option value="redacted">Redacted (literals replaced)</option>
                    <option value="disabled">Disabled (fingerprint only)</option>
                  </select>
                  <small>
                    Raw query text is only returned to roles with the
                    activity.query_text.read scope.
                  </small>
                </label>
                <label className="field">
                  <span>Slow query threshold (ms)</span>
                  <input
                    type="number"
                    min={1}
                    value={slowMs}
                    disabled={!canManagePlatform || captureSaving}
                    onChange={(event) => setSlowMs(event.target.value)}
                  />
                  <small>
                    Current value: {formatNumber(settings.slow_query_threshold_ms)} ms.
                    Executions at or above this duration are counted as slow.
                  </small>
                </label>
              </div>
              {captureError ? (
                <div className="form-message error" role="alert">
                  {captureError}
                </div>
              ) : null}
              <div className="row-actions">
                <button
                  className="button primary small"
                  type="submit"
                  disabled={!canManagePlatform || captureSaving || !captureDirty}
                >
                  {captureSaving ? "Saving…" : "Save query settings"}
                </button>
                <button
                  className="button small"
                  type="button"
                  disabled={!canManagePlatform || captureSaving || !captureDirty}
                  onClick={() => {
                    setQueryMode(settings.query_text_mode);
                    setSlowMs(String(settings.slow_query_threshold_ms));
                  }}
                >
                  Reset
                </button>
              </div>
            </form>
          </section>
        </div>
      ) : (
        <div className="detail-stack">
          <div className="detail-grid">
            <section className="panel">
              <div className="panel-head">
                <h3>Authentication</h3>
                <span className="badge badge-info">Read-only</span>
              </div>
              <dl className="detail-grid compact-grid">
                <div className="detail-field">
                  <dt>Identity provider</dt>
                  <dd>Local password and/or direct OIDC SSO (BFF session cookie)</dd>
                </div>
                <div className="detail-field">
                  <dt>Display name</dt>
                  <dd>{displayName}</dd>
                </div>
                <div className="detail-field">
                  <dt>Username</dt>
                  <dd>{actor?.username ?? "—"}</dd>
                </div>
                <div className="detail-field">
                  <dt>Email</dt>
                  <dd>{actor?.email ?? "—"}</dd>
                </div>
                <div className="detail-field">
                  <dt>Subject</dt>
                  <dd className="mono-text">{actor?.subject ?? "—"}</dd>
                </div>
                <div className="detail-field">
                  <dt>Querion roles</dt>
                  <dd>
                    {session?.roles && session.roles.length > 0
                      ? session.roles.join(", ")
                      : "—"}
                  </dd>
                </div>
              </dl>
              <p className="muted small">
                Passwords, multi-factor authentication, user lifecycle and OIDC
                provider configuration come from the server config file. Querion stores only
                role definitions, role scopes and connection access grants. Local
                local user management and OIDC provider CRUD are not
                available in this dashboard.
              </p>
            </section>

            <section className="panel">
              <div className="panel-head">
                <h3>Platform status summary</h3>
                <div className="row-actions">
                  <span className="badge badge-muted">Read-only</span>
                  <button
                    className="button small"
                    type="button"
                    disabled={statusQuery.loading}
                    onClick={statusQuery.reload}
                  >
                    Refresh
                  </button>
                </div>
              </div>
              {statusQuery.error ? (
                <ErrorBanner
                  title="Could not load platform status."
                  message={statusQuery.error}
                  onRetry={statusQuery.reload}
                />
              ) : statusQuery.data ? (
                <PlatformSummary status={statusQuery.data} />
              ) : statusQuery.loading ? (
                <LoadingCard label="Loading platform status…" />
              ) : (
                <p className="muted">Platform status is unavailable.</p>
              )}
              <p className="muted small">
                See <Link className="text-link" to="/status">Status</Link> for the full
                runtime, database and identity summary.
              </p>
            </section>
          </div>

          <section className="panel">
            <h3>Session capabilities</h3>
            <div className="scope-chips">
              {(session?.capabilities ?? []).length > 0 ? (
                (session?.capabilities ?? []).map((capability) => (
                  <span key={capability} className="scope-chip">
                    {capability}
                  </span>
                ))
              ) : (
                <span className="muted small">No capabilities returned.</span>
              )}
            </div>
          </section>
        </div>
      )}
    </section>
  );
}
