import { useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { useAuth } from "../auth/AuthContext";
import { providerLabel, transportLabel } from "../components/ConnectionCard";
import ConnectionAccessPanel from "../components/ConnectionAccessPanel";
import ConnectionActivityPanel from "../components/ConnectionActivityPanel";
import ConnectionRetentionPanel from "../components/ConnectionRetentionPanel";
import CopyButton from "../components/CopyButton";
import DetailField from "../components/DetailField";
import { ForbiddenState } from "../components/States";
import Tabs, { type TabItem } from "../components/Tabs";
import { useApp } from "../context";
import OpenSearchConnectionPage from "./OpenSearchConnectionPage";
import { paramScalar } from "../format";
import { ACCESS_LEVEL_LABELS, type AccessLevel } from "../types";
import { APP_VERSION } from "../version";

function caLabel(value: string | undefined): string {
  const source = (value || "").toLowerCase();
  if (source === "aws-rds" || source === "aws-rds-global") return "AWS RDS (embedded)";
  if (!source || source === "system") return "System roots";
  return "Custom file";
}

export default function ConnectionDetailPage() {
  const { id } = useParams();
  const [searchParams, setSearchParams] = useSearchParams();
  const { entries, testSaved, remove, notify } = useApp();
  const { can, canEditConnection, accessLevel } = useAuth();
  const navigate = useNavigate();
  const [testing, setTesting] = useState(false);
  const [removing, setRemoving] = useState(false);
  const entry = entries.find((item) => item.profile.id === id);

  if (!entry) {
    return (
      <section className="page">
        <div className="empty-state">
          <h3>Connection not found</h3>
          <p>
            It may have been removed, or your account may not have access to it.
          </p>
          <Link className="button" to="/connections">
            Back to connections
          </Link>
        </div>
      </section>
    );
  }

  if ((entry.profile.connection.engine || "postgres").toLowerCase() === "opensearch") {
    return <OpenSearchConnectionPage entry={entry} />;
  }

  const p = entry.profile;
  const connectionId = p.id!;
  const tunnel = p.aws?.ssm_tunnel;
  const inline = (p.credentials.provider || "inline") === "inline";
  const userValue =
    p.credentials.provider === "aws_secrets_manager" ? "from secret" : p.connection.user;
  const canEdit = canEditConnection(connectionId);
  const canManageAccess = can("access.manage");
  const canReadActivity = can("activity.read");
  const level = accessLevel(connectionId);

  const tabs: TabItem[] = [
    { id: "overview", label: "Overview" },
    { id: "configuration", label: "Configuration" },
    ...(canManageAccess ? [{ id: "access", label: "Access" }] : []),
    ...(canReadActivity ? [{ id: "activity", label: "Activity" }] : []),
    { id: "metrics", label: "Metrics", disabled: true, badge: "v0.4" },
    ...(canReadActivity ? [{ id: "retention", label: "Audit Retention" }] : []),
  ];

  const requestedTab = searchParams.get("tab") ?? "overview";
  const knownTabs = tabs.map((tab) => tab.id);
  const activeTab = knownTabs.includes(requestedTab) ? requestedTab : "overview";
  const tabAllowed =
    activeTab === "overview" ||
    activeTab === "configuration" ||
    activeTab === "metrics" ||
    tabs.some((tab) => tab.id === activeTab && !tab.disabled);

  function setTab(next: string) {
    const params = new URLSearchParams(searchParams);
    if (next === "overview") params.delete("tab");
    else params.set("tab", next);
    setSearchParams(params, { replace: true });
  }

  async function onTest() {
    if (!canEdit) return;
    setTesting(true);
    try {
      const result = await testSaved(connectionId);
      if (result.ok) notify(`Connection passed in ${result.latency_ms}ms.`, "ok");
      else notify(result.error || "Connection test failed.", "error");
    } catch (err) {
      notify(err instanceof Error ? err.message : "Connection test failed.", "error");
    } finally {
      setTesting(false);
    }
  }

  async function onDelete() {
    if (!canEdit || removing) return;
    if (!window.confirm(`Remove ${p.name}? This cannot be undone.`)) return;
    setRemoving(true);
    try {
      await remove(connectionId);
      navigate("/connections");
    } catch (err) {
      notify(err instanceof Error ? err.message : "Remove failed.", "error");
    } finally {
      setRemoving(false);
    }
  }

  const disabledTitle = canEdit
    ? undefined
    : "Requires full connection access or an administrator role";

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <p className="eyebrow">{transportLabel(entry)}</p>
          <h2>{p.name}</h2>
          <p>
            {p.connection.engine || "postgres"} · {p.connection.database} ·{" "}
            {p.allow_writes ? "read/write" : "read-only"}
          </p>
        </div>
        <div className="row-actions">
          <Link className="button" to="/connections">
            Back
          </Link>
          {canEdit ? (
            <>
              <Link className="button" to={`/connections/${connectionId}/edit`}>
                Edit
              </Link>
              <Link
                className="button"
                to={`/connections/new?clone=${connectionId}`}
              >
                Clone
              </Link>
            </>
          ) : (
            <button className="button" type="button" disabled title={disabledTitle}>
              Edit
            </button>
          )}
          <button
            className="button"
            type="button"
            disabled={testing || !canEdit}
            title={disabledTitle}
            onClick={() => void onTest()}
          >
            {testing ? "Testing…" : "Test connection"}
          </button>
          <button
            className="button danger"
            type="button"
            disabled={!canEdit || removing}
            title={disabledTitle}
            onClick={() => void onDelete()}
          >
            {removing ? "Removing…" : "Remove"}
          </button>
        </div>
      </div>

      <Tabs
        items={tabs}
        active={activeTab}
        onChange={setTab}
        label="Connection sections"
      />

      {!canEdit ? (
        <div className="form-message info">
          You have {level === "none" ? "limited" : `${ACCESS_LEVEL_LABELS[level as AccessLevel].toLowerCase()} access`} to this connection.
          Editing, testing, removing and retention overrides require full connection
          access or an administrator role.
        </div>
      ) : null}

      {!tabAllowed ? (
        <ForbiddenState message="Your role does not allow this connection tab." />
      ) : activeTab === "overview" ? (
        <div className="detail-stack">
          <div className="detail-grid">
            <section className="panel">
              <div className="panel-head">
                <h3>Summary</h3>
                {p.id ? (
                  <CopyButton value={p.id} label="Copy ID" />
                ) : null}
              </div>
              <dl className="detail-grid compact-grid">
                <DetailField label="Connection ID" mono>
                  {p.id}
                </DetailField>
                <DetailField label="Engine">{p.connection.engine || "postgres"}</DetailField>
                <DetailField label="Database" mono>
                  {p.connection.database}
                </DetailField>
                <DetailField label="Endpoint" mono>
                  {p.connection.host}:{p.connection.port}
                </DetailField>
                <DetailField label="Transport">{transportLabel(entry)}</DetailField>
                <DetailField label="Credentials">{providerLabel(entry)}</DetailField>
                <DetailField label="Writes">
                  {p.allow_writes ? "Allowed (DML)" : "Read-only"}
                </DetailField>
                <DetailField label="Max rows">{p.max_rows}</DetailField>
                <DetailField label="Status">
                  {p.enabled === false ? "Disabled" : "Enabled"}
                </DetailField>
                <DetailField label="Your access">
                  {level === "none" ? "—" : ACCESS_LEVEL_LABELS[level as AccessLevel]}
                </DetailField>
              </dl>
            </section>

            <section className="panel">
              <h3>Explore</h3>
              <div className="quick-links">
                <button className="quick-link" type="button" onClick={() => setTab("configuration")}>
                  <strong>Configuration</strong>
                  <span>Database, authentication and transport details.</span>
                </button>
                {canManageAccess ? (
                  <button className="quick-link" type="button" onClick={() => setTab("access")}>
                    <strong>Access</strong>
                    <span>Manage per-principal connection grants.</span>
                  </button>
                ) : null}
                {canReadActivity ? (
                  <button className="quick-link" type="button" onClick={() => setTab("activity")}>
                    <strong>Activity</strong>
                    <span>Recent requests, query executions and audit events.</span>
                  </button>
                ) : null}
                {canReadActivity ? (
                  <button className="quick-link" type="button" onClick={() => setTab("retention")}>
                    <strong>Audit Retention</strong>
                    <span>Inherit the global default or set a connection override.</span>
                  </button>
                ) : null}
              </div>
            </section>
          </div>
        </div>
      ) : activeTab === "configuration" ? (
        <div className="detail-grid">
          <section className="panel">
            <h3>Database</h3>
            <dl>
              <DetailField label="Host">{p.connection.host}</DetailField>
              <DetailField label="Port">{p.connection.port}</DetailField>
              <DetailField label="Database">{p.connection.database}</DetailField>
              <DetailField label="User">{userValue}</DetailField>
              <DetailField label="SSL mode">
                {p.connection.sslmode || "verify-full"}
              </DetailField>
              <DetailField label="CA source">
                {caLabel(p.connection.sslrootcert)}
              </DetailField>
              <DetailField label="Client cert">{p.connection.sslcert}</DetailField>
              <DetailField label="Client key">{p.connection.sslkey}</DetailField>
              <DetailField label="Max rows">{p.max_rows}</DetailField>
              <DetailField label="Writes">
                {p.allow_writes ? "Allowed" : "Read-only"}
              </DetailField>
            </dl>
          </section>

          <section className="panel">
            <h3>Authentication</h3>
            <dl>
              <DetailField label="Provider">{providerLabel(entry)}</DetailField>
              {inline && entry.has_inline_secret ? (
                <DetailField label="Secret">
                  Inline secret stored (redacted)
                </DetailField>
              ) : null}
              {inline &&
              !entry.has_inline_secret &&
              (p.credentials.password || "").startsWith("${") ? (
                <DetailField label="Environment">{p.credentials.password}</DetailField>
              ) : null}
              {inline &&
              !entry.has_inline_secret &&
              !(p.credentials.password || "").startsWith("${") ? (
                <DetailField label="Secret">Not configured</DetailField>
              ) : null}
              {p.credentials.provider === "aws_secrets_manager" ? (
                <>
                  <DetailField label="Secret ID">{p.credentials.secret_id}</DetailField>
                  <DetailField label="AWS profile">{p.credentials.profile}</DetailField>
                  <DetailField label="AWS region">{p.credentials.region}</DetailField>
                  <DetailField label="Username field">
                    {p.credentials.username_field || "username"}
                  </DetailField>
                  <DetailField label="Password field">
                    {p.credentials.password_field || "password"}
                  </DetailField>
                  <DetailField label="Version stage">
                    {p.credentials.version_stage || "AWSCURRENT"}
                  </DetailField>
                </>
              ) : null}
              {p.credentials.provider === "aws_iam" ? (
                <>
                  <DetailField label="AWS profile">{p.credentials.profile}</DetailField>
                  <DetailField label="AWS region">{p.credentials.region}</DetailField>
                </>
              ) : null}
            </dl>
          </section>

          <section className="panel">
            <h3>Transport</h3>
            {tunnel ? (
              <dl>
                <DetailField label="Mode">{transportLabel(entry)}</DetailField>
                <DetailField label="AWS profile">{p.aws?.profile}</DetailField>
                <DetailField label="AWS region">{p.aws?.region}</DetailField>
                <DetailField label="SSM target">{tunnel.target}</DetailField>
                <DetailField label="Document">{tunnel.document_name}</DetailField>
                <DetailField label="Remote host">
                  {paramScalar(tunnel.parameters, "host")}
                </DetailField>
                <DetailField label="Remote port">
                  {paramScalar(tunnel.parameters, "portNumber")}
                </DetailField>
                <DetailField label="Local port">
                  {paramScalar(tunnel.parameters, "localPortNumber") || "ephemeral"}
                </DetailField>
                <DetailField label="Insecure tunnel TLS">
                  {p.connection.allow_insecure_tunnel_tls ? "Allowed" : "No"}
                </DetailField>
              </dl>
            ) : (
              <dl>
                <DetailField label="Mode">{transportLabel(entry)}</DetailField>
                <DetailField label="SSM tunnel">Not configured</DetailField>
              </dl>
            )}
          </section>
        </div>
      ) : activeTab === "access" ? (
        <ConnectionAccessPanel connectionId={connectionId} />
      ) : activeTab === "activity" ? (
        <ConnectionActivityPanel connectionId={connectionId} />
      ) : activeTab === "metrics" ? (
        <div className="empty-state">
          <span className="badge badge-muted">Reserved · v0.4</span>
          <h3>{`Metrics are not available in v${APP_VERSION}`}</h3>
          <p>
            Prometheus, OpenTelemetry, tracing and slow-query alerting are planned for
            v0.4. Use the Overview and Activity pages for current request and query
            history.
          </p>
        </div>
      ) : activeTab === "retention" ? (
        <ConnectionRetentionPanel
          connectionId={connectionId}
          connectionName={p.name}
        />
      ) : null}
    </section>
  );
}
