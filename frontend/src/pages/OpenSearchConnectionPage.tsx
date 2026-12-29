import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import {
  errorMessage,
  getOpenSearchCapabilities,
  updateOpenSearchConnection,
} from "../api";
import { useAuth } from "../auth/AuthContext";
import ConnectionAccessPanel from "../components/ConnectionAccessPanel";
import ConnectionActivityPanel from "../components/ConnectionActivityPanel";
import { providerLabel, transportLabel } from "../components/ConnectionCard";
import CopyButton from "../components/CopyButton";
import DetailField from "../components/DetailField";
import { ForbiddenState } from "../components/States";
import Tabs, { type TabItem } from "../components/Tabs";
import { ClusterPanel, SnapshotsPanel } from "../components/opensearch/ClusterAndSnapshots";
import {
  AliasesPanel,
  DataStreamsPanel,
  DocumentsPanel,
  MappingsPanel,
  PipelinesPanel,
  TemplatesPanel,
} from "../components/opensearch/DocumentsAndMetadata";
import { IndicesPanel, QueryPanel } from "../components/opensearch/QueryAndIndices";
import {
  AdvancedPanel,
  AuditPanel,
  SecurityPanel,
} from "../components/opensearch/SecurityAndAdvanced";
import { useApp } from "../context";
import { formatDateTime } from "../format";
import {
  ACCESS_LEVEL_LABELS,
  type AccessLevel,
  type Capability,
  type OpenSearchCapabilities,
  type Profile,
  type ProfileEntry,
} from "../types";

function deploymentLabel(value: string | undefined): string {
  switch (value) {
    case "aws_service":
      return "AWS OpenSearch Service";
    case "aws_serverless":
      return "AWS OpenSearch Serverless";
    default:
      return "Self-managed OpenSearch";
  }
}

function authLabel(profile: Profile): string {
  switch (profile.connection.auth_type) {
    case "basic":
      return `Basic auth (${profile.connection.user || "user"})`;
    case "api_key":
      return "API key";
    case "aws_sigv4":
      return "AWS SigV4";
    default:
      return "No authentication";
  }
}

function caLabel(value: string | undefined): string {
  const source = (value || "").toLowerCase();
  if (source === "aws-rds" || source === "aws-rds-global") return "AWS RDS (embedded)";
  if (!source || source === "system") return "System roots";
  return "Custom file";
}

export default function OpenSearchConnectionPage({
  entry,
}: {
  entry: ProfileEntry;
}) {
  const [searchParams, setSearchParams] = useSearchParams();
  const { refresh, testSaved, remove, notify } = useApp();
  const { can, canEditConnection, accessLevel } = useAuth();
  const navigate = useNavigate();
  const [testing, setTesting] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [writesBusy, setWritesBusy] = useState(false);
  const [profileOverride, setProfileOverride] = useState<Profile | null>(null);
  const [capabilities, setCapabilities] = useState<OpenSearchCapabilities | null>(null);
  const [capsLoading, setCapsLoading] = useState(true);
  const [capsError, setCapsError] = useState("");

  const profile = profileOverride ?? entry.profile;
  const connectionId = profile.id!;
  const allowWrites = profile.allow_writes;
  const canManageConnection =
    can("opensearch.connection.manage", connectionId) || canEditConnection(connectionId);
  const canEdit = canEditConnection(connectionId);
  const canManageAccess = can("access.manage");
  const canReadActivity = can("activity.read");
  const level = accessLevel(connectionId);

  const loadCapabilities = useCallback(async () => {
    setCapsLoading(true);
    setCapsError("");
    try {
      const next = await getOpenSearchCapabilities(connectionId);
      setCapabilities(next);
    } catch (err) {
      setCapsError(errorMessage(err, "Could not discover OpenSearch capabilities."));
    } finally {
      setCapsLoading(false);
    }
  }, [connectionId]);

  useEffect(() => {
    void loadCapabilities();
  }, [loadCapabilities]);

  const tabs = useMemo<TabItem[]>(
    () => [
      { id: "overview", label: "Overview" },
      { id: "query", label: "Query" },
      { id: "indices", label: "Index Explorer" },
      { id: "documents", label: "Documents" },
      { id: "mappings", label: "Mappings" },
      { id: "aliases", label: "Aliases" },
      { id: "templates", label: "Templates" },
      { id: "data-streams", label: "Data Streams" },
      { id: "pipelines", label: "Pipelines" },
      { id: "cluster", label: "Cluster" },
      { id: "snapshots", label: "Snapshots" },
      { id: "security", label: "Security" },
      { id: "advanced", label: "Advanced" },
      { id: "audit", label: "Audit" },
      { id: "configuration", label: "Configuration" },
      ...(canManageAccess ? [{ id: "access", label: "Access" }] : []),
      ...(canReadActivity ? [{ id: "activity", label: "Activity" }] : []),
    ],
    [canManageAccess, canReadActivity],
  );

  const requestedTab = searchParams.get("tab") ?? "overview";
  const activeTab = tabs.some((tab) => tab.id === requestedTab)
    ? requestedTab
    : "overview";

  function setTab(next: string) {
    const params = new URLSearchParams(searchParams);
    if (next === "overview") params.delete("tab");
    else params.set("tab", next);
    setSearchParams(params, { replace: true });
  }

  function openTab(next: string) {
    setTab(next);
  }

  async function onTest() {
    if (!canEdit) return;
    setTesting(true);
    try {
      const result = await testSaved(connectionId);
      if (result.ok) {
        notify(`OpenSearch connection passed in ${result.latency_ms}ms.`, "ok");
        void loadCapabilities();
      } else {
        notify(result.error || "Connection test failed.", "error");
      }
    } catch (err) {
      notify(errorMessage(err, "Connection test failed."), "error");
    } finally {
      setTesting(false);
    }
  }

  async function onDelete() {
    if (!canEdit || removing) return;
    if (!window.confirm(`Remove ${profile.name}? This cannot be undone.`)) return;
    setRemoving(true);
    try {
      await remove(connectionId);
      navigate("/connections");
    } catch (err) {
      notify(errorMessage(err, "Remove failed."), "error");
    } finally {
      setRemoving(false);
    }
  }

  async function changeWrites(next: boolean) {
    if (!canManageConnection || writesBusy || next === allowWrites) return;
    if (
      next &&
      !window.confirm(
        "Switch this connection to Read & Write? Mutation operations will be permitted for callers with write scope and ACL access.",
      )
    ) {
      return;
    }
    setWritesBusy(true);
    try {
      const updated = await updateOpenSearchConnection(connectionId, {
        allow_writes: next,
      });
      setProfileOverride(updated);
      await refresh();
      notify(
        `Connection switched to ${next ? "Read & Write" : "Read Only"}.`,
        "ok",
      );
    } catch (err) {
      notify(errorMessage(err, "Could not update write policy."), "error");
    } finally {
      setWritesBusy(false);
    }
  }

  const disabledTitle = canEdit
    ? undefined
    : "Requires full connection access or an administrator role";

  const canQuery = can("opensearch.search.execute", connectionId);
  const canReadDocs = can("opensearch.document.read", connectionId);
  const canWriteDocs = can("opensearch.document.write", connectionId);
  const canReadIndex = can("opensearch.index.read", connectionId);
  const canManageIndex = can("opensearch.index.manage", connectionId);
  const canReadCluster = can("opensearch.cluster.read", connectionId);
  const canManageCluster = can("opensearch.cluster.manage", connectionId);
  const canReadSnapshot = can("opensearch.snapshot.read", connectionId);
  const canManageSnapshot = can("opensearch.snapshot.manage", connectionId);
  const canReadSecurity = can("opensearch.security.read", connectionId);
  const canManageSecurity = can("opensearch.security.manage", connectionId);
  const canReadAudit = can("opensearch.audit.read", connectionId);
  const canAccessCapability = useCallback(
    (capability: string) => can(capability as Capability, connectionId),
    [can, connectionId],
  );

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <p className="eyebrow">{transportLabel(entry)}</p>
          <h2>{profile.name}</h2>
          <p>
            OpenSearch · <span className="mono-text">{profile.connection.endpoint}</span> ·{" "}
            {allowWrites ? "Read & Write" : "Read Only"}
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
        label="OpenSearch connection sections"
      />

      {!canEdit ? (
        <div className="form-message info">
          You have{" "}
          {level === "none"
            ? "limited"
            : `${ACCESS_LEVEL_LABELS[level as AccessLevel].toLowerCase()} access`}{" "}
          to this connection. Editing, testing, removing, and access policy
          changes require full connection access or an administrator role.
        </div>
      ) : null}

      {!allowWrites ? (
        <div className="form-message info">
          Read-only mode: every mutation is blocked before any OpenSearch request
          is sent. POST-based search and document reads remain available.
        </div>
      ) : null}

      {activeTab === "overview" ? (
        <div className="detail-stack">
          <div className="detail-grid">
            <section className="panel">
              <div className="panel-head">
                <h3>Summary</h3>
                {profile.id ? <CopyButton value={profile.id} label="Copy ID" /> : null}
              </div>
              <dl className="detail-grid compact-grid">
                <DetailField label="Connection ID" mono>
                  {profile.id}
                </DetailField>
                <DetailField label="Engine">OpenSearch</DetailField>
                <DetailField label="Endpoint" mono>
                  {profile.connection.endpoint}
                </DetailField>
                <DetailField label="Deployment">
                  {deploymentLabel(profile.connection.deployment_type)}
                </DetailField>
                <DetailField label="Authentication">{authLabel(profile)}</DetailField>
                <DetailField label="Access policy">
                  {allowWrites ? "Read & Write" : "Read Only"}
                </DetailField>
                <DetailField label="Credentials">
                  {providerLabel(entry)}
                  {entry.has_inline_secret ? " (stored, redacted)" : ""}
                </DetailField>
                <DetailField label="Native permissions">
                  Enforced by OpenSearch in addition to Querion scopes.
                </DetailField>
                <DetailField label="Your access">
                  {level === "none" ? "—" : ACCESS_LEVEL_LABELS[level as AccessLevel]}
                </DetailField>
              </dl>
            </section>

            <section className="panel">
              <div className="panel-head">
                <div>
                  <h3>Capabilities</h3>
                  <p className="panel-sub">
                    Discovered from the cluster root endpoint and installed
                    plugins.
                  </p>
                </div>
                <button
                  className="button small"
                  type="button"
                  disabled={capsLoading}
                  onClick={() => void loadCapabilities()}
                >
                  {capsLoading ? "Discovering…" : "Refresh"}
                </button>
              </div>
              {capsError ? (
                <div className="form-message error" role="alert">
                  {capsError}
                </div>
              ) : capabilities ? (
                <dl className="detail-grid compact-grid">
                  <DetailField label="Version">{capabilities.version || "—"}</DetailField>
                  <DetailField label="Distribution">
                    {capabilities.distribution || "opensearch"}
                  </DetailField>
                  <DetailField label="Cluster name">
                    {capabilities.cluster_name || "—"}
                  </DetailField>
                  <DetailField label="Cluster UUID" mono>
                    {capabilities.cluster_uuid || "—"}
                  </DetailField>
                  <DetailField label="Deployment type">
                    {capabilities.deployment_type || profile.connection.deployment_type}
                  </DetailField>
                  <DetailField label="Discovered">
                    {formatDateTime(capabilities.discovered_at)}
                  </DetailField>
                  <DetailField label="Features" wide>
                    <div className="os-badges">
                      {Object.entries(capabilities.features).map(([name, enabled]) => (
                        <span
                          key={name}
                          className={`badge ${enabled ? "badge-ok" : "badge-muted"}`}
                        >
                          {name}: {enabled ? "available" : "unavailable"}
                        </span>
                      ))}
                    </div>
                  </DetailField>
                  {capabilities.plugins && capabilities.plugins.length > 0 ? (
                    <DetailField label="Plugins" wide>
                      <div className="os-badges">
                        {capabilities.plugins.map((plugin) => (
                          <span key={plugin} className="badge badge-muted">
                            {plugin}
                          </span>
                        ))}
                      </div>
                    </DetailField>
                  ) : null}
                </dl>
              ) : (
                <p className="muted small">
                  {capsLoading
                    ? "Discovering OpenSearch capabilities…"
                    : "Capabilities have not been loaded."}
                </p>
              )}
            </section>
          </div>

          <section className="panel">
            <h3>Explore</h3>
            <div className="quick-links">
              <button className="quick-link" type="button" onClick={() => openTab("query")}>
                <strong>Query DSL</strong>
                <span>Search, count, and validate queries against indexes.</span>
              </button>
              <button className="quick-link" type="button" onClick={() => openTab("indices")}>
                <strong>Index Explorer</strong>
                <span>Browse indexes and inspect settings and mappings.</span>
              </button>
              <button className="quick-link" type="button" onClick={() => openTab("documents")}>
                <strong>Documents</strong>
                <span>Read, index, update, delete, and bulk mutate documents.</span>
              </button>
              <button className="quick-link" type="button" onClick={() => openTab("cluster")}>
                <strong>Cluster</strong>
                <span>Health, nodes, shards, tasks, and cluster settings.</span>
              </button>
              <button className="quick-link" type="button" onClick={() => openTab("audit")}>
                <strong>Audit</strong>
                <span>Operation history including blocked mutations.</span>
              </button>
              <button className="quick-link" type="button" onClick={() => openTab("advanced")}>
                <strong>Advanced</strong>
                <span>Every registered operation including plugin-gated APIs.</span>
              </button>
            </div>
          </section>
        </div>
      ) : activeTab === "query" ? (
        <QueryPanel
          connectionId={connectionId}
          allowWrites={allowWrites}
          canSearch={canQuery}
        />
      ) : activeTab === "indices" ? (
        <IndicesPanel
          connectionId={connectionId}
          allowWrites={allowWrites}
          canRead={canReadIndex}
          canManage={canManageIndex}
        />
      ) : activeTab === "documents" ? (
        <DocumentsPanel
          connectionId={connectionId}
          allowWrites={allowWrites}
          canRead={canReadDocs}
          canWrite={canWriteDocs}
        />
      ) : activeTab === "mappings" ? (
        <MappingsPanel
          connectionId={connectionId}
          allowWrites={allowWrites}
          canRead={canReadIndex}
          canWrite={canManageIndex}
        />
      ) : activeTab === "aliases" ? (
        <AliasesPanel
          connectionId={connectionId}
          allowWrites={allowWrites}
          canRead={canReadIndex}
          canWrite={canManageIndex}
        />
      ) : activeTab === "templates" ? (
        <TemplatesPanel
          connectionId={connectionId}
          allowWrites={allowWrites}
          canRead={canReadIndex}
          canWrite={canManageIndex}
        />
      ) : activeTab === "data-streams" ? (
        <DataStreamsPanel
          connectionId={connectionId}
          allowWrites={allowWrites}
          canRead={canReadIndex}
          canWrite={canManageIndex}
        />
      ) : activeTab === "pipelines" ? (
        <PipelinesPanel
          connectionId={connectionId}
          allowWrites={allowWrites}
          canRead={canReadCluster}
          canWrite={canManageCluster}
        />
      ) : activeTab === "cluster" ? (
        <ClusterPanel
          connectionId={connectionId}
          allowWrites={allowWrites}
          canRead={canReadCluster}
          canManage={canManageCluster}
        />
      ) : activeTab === "snapshots" ? (
        <SnapshotsPanel
          connectionId={connectionId}
          allowWrites={allowWrites}
          canRead={canReadSnapshot}
          canManage={canManageSnapshot}
        />
      ) : activeTab === "security" ? (
        <SecurityPanel
          connectionId={connectionId}
          allowWrites={allowWrites}
          capabilities={capabilities}
          canRead={canReadSecurity}
          canManage={canManageSecurity}
        />
      ) : activeTab === "advanced" ? (
        <AdvancedPanel
          connectionId={connectionId}
          allowWrites={allowWrites}
          capabilities={capabilities}
          canAccess={canAccessCapability}
        />
      ) : activeTab === "audit" ? (
        <AuditPanel connectionId={connectionId} canRead={canReadAudit} />
      ) : activeTab === "configuration" ? (
        <div className="detail-stack">
          <div className="detail-grid">
            <section className="panel">
              <h3>Connection</h3>
              <dl>
                <DetailField label="Endpoint" mono>
                  {profile.connection.endpoint}
                </DetailField>
                <DetailField label="Deployment type">
                  {deploymentLabel(profile.connection.deployment_type)}
                </DetailField>
                <DetailField label="Request timeout">
                  {profile.connection.request_timeout_seconds ?? 30}s
                </DetailField>
                <DetailField label="Connection timeout">
                  {profile.connection.connection_timeout_seconds ?? 10}s
                </DetailField>
                <DetailField label="TLS verification">
                  {profile.connection.tls_insecure_skip_verify ||
                  (profile.connection.sslmode || "").toLowerCase() === "disable"
                    ? "Skipped (insecure)"
                    : "Verified"}
                </DetailField>
                <DetailField label="CA source">
                  {caLabel(profile.connection.sslrootcert)}
                </DetailField>
                <DetailField label="Client cert">
                  {profile.connection.sslcert || "—"}
                </DetailField>
                <DetailField label="Client key">
                  {profile.connection.sslkey || "—"}
                </DetailField>
              </dl>
            </section>

            <section className="panel">
              <h3>Authentication</h3>
              <dl>
                <DetailField label="Auth type">{authLabel(profile)}</DetailField>
                {profile.connection.auth_type === "basic" ? (
                  <DetailField label="Username">{profile.connection.user}</DetailField>
                ) : null}
                <DetailField label="Credentials">
                  {providerLabel(entry)}
                  {entry.has_inline_secret
                    ? " — secret stored encrypted/redacted"
                    : " — environment reference only"}
                </DetailField>
                {profile.aws?.profile ? (
                  <DetailField label="AWS profile">{profile.aws.profile}</DetailField>
                ) : null}
                {profile.aws?.region ? (
                  <DetailField label="AWS region">{profile.aws.region}</DetailField>
                ) : null}
                {profile.connection.auth_type === "basic" &&
                !entry.has_inline_secret &&
                (profile.credentials.password || "").startsWith("${") ? (
                  <DetailField label="Password env ref">
                    {profile.credentials.password}
                  </DetailField>
                ) : null}
                {profile.connection.auth_type === "api_key" &&
                !entry.has_inline_secret &&
                (profile.credentials.api_key || "").startsWith("${") ? (
                  <DetailField label="API key env ref">
                    {profile.credentials.api_key}
                  </DetailField>
                ) : null}
                <DetailField label="Native permissions">
                  OpenSearch's own security model remains authoritative for the
                  configured principal.
                </DetailField>
              </dl>
            </section>

            <section className="panel">
              <h3>Access policy</h3>
              <p className="panel-sub">
                Querion uses the shared <code>allow_writes</code> policy for
                OpenSearch read-only versus read-write access. Mutations are
                blocked locally before any OpenSearch request when read-only.
              </p>
              <div className="form-grid" style={{ marginTop: 14 }}>
                <label className="field">
                  <span>Connection access</span>
                  <select
                    value={allowWrites ? "read_write" : "read_only"}
                    disabled={!canManageConnection || writesBusy}
                    onChange={(event) =>
                      void changeWrites(event.target.value === "read_write")
                    }
                  >
                    <option value="read_only">Read Only — block mutations</option>
                    <option value="read_write">Read &amp; Write — allow mutations</option>
                  </select>
                  <small>
                    {canManageConnection
                      ? "Changing policy is audited and applied immediately."
                      : "Requires opensearch.connection.manage or full connection access."}
                  </small>
                </label>
              </div>
              {allowWrites ? (
                <div className="form-message info" style={{ marginTop: 12 }}>
                  Read &amp; Write is enabled. A caller still needs a write scope
                  and write/full connection ACL, and OpenSearch still enforces
                  native permissions.
                </div>
              ) : null}
            </section>
          </div>
        </div>
      ) : activeTab === "access" ? (
        <ConnectionAccessPanel connectionId={connectionId} />
      ) : activeTab === "activity" ? (
        <ConnectionActivityPanel connectionId={connectionId} />
      ) : (
        <ForbiddenState message="Your role does not allow this OpenSearch connection tab." />
      )}
    </section>
  );
}
