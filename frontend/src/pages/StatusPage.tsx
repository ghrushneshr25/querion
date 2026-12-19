import { Link } from "react-router-dom";
import { getPlatformStatus } from "../api";
import { useAuth } from "../auth/AuthContext";
import {
  ErrorBanner,
  LoadingCard,
} from "../components/States";
import { useApp } from "../context";
import { formatDateTime, formatStatusLabel } from "../format";
import { useAsyncData } from "../hooks";

function Row({
  label,
  value,
}: {
  label: string;
  value: string | number | boolean | undefined | null;
}) {
  return (
    <div className="status-row">
      <span>{label}</span>
      <strong>{value === undefined || value === null || value === "" ? "—" : String(value)}</strong>
    </div>
  );
}

export default function StatusPage() {
  const { state, refresh } = useApp();
  const { session } = useAuth();
  const platform = useAsyncData(getPlatformStatus, []);
  const daemon = state?.daemon;
  const store = state?.store;
  const data = platform.data;

  const schemaVersion =
    data?.schema_version ??
    data?.schema?.version ??
    data?.migrations?.current_version;
  const migrationsStatus =
    data?.migrations?.status ?? data?.schema?.status ?? "unknown";
  const pendingMigrations =
    data?.migrations?.pending ?? data?.schema?.pending_count;
  const dbOk =
    data?.database?.ok ??
    data?.database?.healthy ??
    (data?.db_health
      ? data.db_health === "ok" || data.db_health === "healthy"
      : undefined);

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <h2>Runtime status</h2>
          <p>
            Daemon, platform database, schema, identity and dashboard health for this
            Querion instance.
          </p>
        </div>
        <div className="row-actions">
          <Link className="button small" to="/settings">
            Settings
          </Link>
          <button
            className="button"
            type="button"
            onClick={() => {
              void refresh();
              platform.reload();
            }}
          >
            Refresh
          </button>
        </div>
      </div>

      {platform.error ? (
        <ErrorBanner
          title="Could not load platform status."
          message={platform.error}
          onRetry={platform.reload}
        />
      ) : null}

      <div className="detail-grid">
        <section className="panel">
          <h3>Daemon</h3>
          <div className="status-list">
            <Row label="Status" value={daemon?.ok ? "Online" : "Offline"} />
            <Row label="Version" value={daemon?.version ?? data?.version} />
            <Row label="Generation" value={daemon?.generation} />
            <Row label="Store state" value={daemon?.store_state} />
            <Row label="Store revision" value={daemon?.store_revision} />
            <Row label="Error" value={daemon?.error} />
          </div>
        </section>

        <section className="panel">
          <h3>Platform</h3>
          {platform.loading && !data ? (
            <LoadingCard label="Loading platform status…" />
          ) : (
            <div className="status-list">
              <Row label="Instance ID" value={data?.instance_id ?? data?.instance?.id} />
              <Row label="Platform version" value={data?.version ?? data?.instance?.version} />
              <Row label="Schema version" value={schemaVersion} />
              <Row label="Migrations" value={formatStatusLabel(migrationsStatus)} />
              <Row label="Pending migrations" value={pendingMigrations} />
              <Row
                label="Database health"
                value={
                  dbOk === undefined
                    ? "Unknown"
                    : dbOk
                      ? "Healthy"
                      : data?.database?.error || "Unavailable"
                }
              />
              <Row label="Database latency" value={data?.database?.latency_ms !== undefined ? `${data.database.latency_ms} ms` : undefined} />
              <Row
                label="Instance started"
                value={
                  data?.instance?.started_at
                    ? formatDateTime(data.instance.started_at)
                    : undefined
                }
              />
              <Row
                label="Last seen"
                value={
                  data?.instance?.last_seen_at
                    ? formatDateTime(data.instance.last_seen_at)
                    : undefined
                }
              />
            </div>
          )}
        </section>

        <section className="panel">
          <h3>Identity &amp; SSO</h3>
          <div className="status-list">
            <Row label="Authentication" value="Local password / direct SSO (BFF session)" />
            <Row label="Provider" value={data?.auth_provider ?? data?.identity_provider ?? "Local + SSO"} />
            <Row label="SSO status" value={data?.sso?.status ?? "configured"} />
            <Row label="Issuer" value={data?.sso?.issuer ?? "—"} />
            <Row label="SSO providers" value={data?.sso?.sso_enabled ? "Enabled" : "Not configured"} />
            <Row label="Actor" value={session?.actor.display_name ?? session?.actor.username} />
            <Row label="Username" value={session?.actor.username} />
            <Row label="Email" value={session?.actor.email} />
            <Row label="Subject" value={session?.actor.subject} />
            <Row
              label="Roles"
              value={session?.roles?.length ? session.roles.join(", ") : "—"}
            />
          </div>
        </section>

        <section className="panel">
          <h3>Store</h3>
          <div className="status-list">
            <Row label="State" value={store?.state} />
            <Row
              label="Encryption"
              value={
                store?.encrypted === undefined
                  ? "Platform key (AES-256-GCM)"
                  : store.encrypted
                    ? "AES-256-GCM"
                    : "Off"
              }
            />
            <Row label="Revision" value={store?.revision} />
            <Row label="Content hash" value={store?.content_hash} />
            <Row label="Error" value={store?.error} />
          </div>
        </section>

        <section className="panel">
          <h3>Dashboard</h3>
          <div className="status-list">
            <Row label="API" value="/api and /api/v1" />
            <Row label="Transport" value="Same-origin HTTP" />
            <Row label="Authentication" value="Querion BFF session cookie" />
            <Row label="CSRF" value="X-Querion-UI header required" />
            <Row label="Profiles" value={state?.profiles.length ?? 0} />
            <Row
              label="Capabilities"
              value={
                session?.capabilities?.length
                  ? `${session.capabilities.length} granted`
                  : "—"
              }
            />
            <Row
              label="Retention last run"
              value={
                data?.retention?.last_run_at
                  ? `${formatDateTime(data.retention.last_run_at)} (${data.retention.last_run_status ?? "unknown"})`
                  : data?.retention?.last_run_status
              }
            />
          </div>
        </section>
      </div>

      <section className="panel">
        <h3>Granted capabilities</h3>
        <div className="scope-chips">
          {(session?.capabilities ?? []).length > 0 ? (
            (session?.capabilities ?? []).map((capability) => (
              <span key={capability} className="scope-chip">
                {capability}
              </span>
            ))
          ) : (
            <span className="muted small">No capabilities returned by the session API.</span>
          )}
        </div>
      </section>
    </section>
  );
}
