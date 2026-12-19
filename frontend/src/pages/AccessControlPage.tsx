import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { errorMessage, getConnectionAccess, putConnectionAccess } from "../api";
import { useAuth } from "../auth/AuthContext";
import GrantEditor from "../components/GrantEditor";
import {
  EmptyState,
  ErrorBanner,
  ForbiddenState,
  LoadingCard,
} from "../components/States";
import { useApp } from "../context";
import { useAsyncData } from "../hooks";
import type { AccessGrant } from "../types";

interface AccessLoadResult {
  map: Record<string, AccessGrant[]>;
  errors: string[];
}

export default function AccessControlPage() {
  const { can } = useAuth();
  const { entries, notify } = useApp();
  const allowed = can("access.manage");
  const [savedMap, setSavedMap] = useState<Record<string, AccessGrant[]>>({});
  const [draftMap, setDraftMap] = useState<Record<string, AccessGrant[]>>({});
  const [search, setSearch] = useState("");
  const [savingId, setSavingId] = useState<string | null>(null);
  const [saveErrors, setSaveErrors] = useState<Record<string, string>>({});

  const connections = useMemo(
    () =>
      entries
        .filter((entry) => Boolean(entry.profile.id))
        .map((entry) => ({
          id: entry.profile.id!,
          name: entry.profile.name,
        })),
    [entries],
  );
  const connectionsKey = connections.map((item) => item.id).join(",");

  const query = useAsyncData<AccessLoadResult>(async () => {
    if (!allowed) return { map: {}, errors: [] };
    const results = await Promise.allSettled(
      connections.map(async (connection) => ({
        id: connection.id,
        grants: await getConnectionAccess(connection.id),
      })),
    );
    const map: Record<string, AccessGrant[]> = {};
    const errors: string[] = [];
    results.forEach((result, index) => {
      const connection = connections[index];
      if (result.status === "fulfilled") {
        map[result.value.id] = result.value.grants;
      } else {
        map[connection.id] = [];
        errors.push(`${connection.name}: ${errorMessage(result.reason)}`);
      }
    });
    return { map, errors };
  }, [allowed, connectionsKey]);

  useEffect(() => {
    if (!query.data) return;
    setSavedMap(query.data.map);
    setDraftMap(query.data.map);
    setSaveErrors({});
  }, [query.data]);

  function updateDraft(connectionId: string, grants: AccessGrant[]) {
    setDraftMap((current) => ({ ...current, [connectionId]: grants }));
  }

  async function saveConnection(connectionId: string, connectionName: string) {
    const draft = draftMap[connectionId] ?? [];
    if (draft.some((grant) => !grant.principal_id.trim())) {
      setSaveErrors((current) => ({
        ...current,
        [connectionId]: "Every grant requires a principal identifier.",
      }));
      return;
    }
    if (
      !window.confirm(
        `Save access changes for ${connectionName}? Grants are enforced immediately and recorded in the audit history.`,
      )
    ) {
      return;
    }
    setSavingId(connectionId);
    setSaveErrors((current) => {
      const next = { ...current };
      delete next[connectionId];
      return next;
    });
    try {
      const next = await putConnectionAccess(connectionId, draft);
      setSavedMap((current) => ({ ...current, [connectionId]: next }));
      setDraftMap((current) => ({ ...current, [connectionId]: next }));
      notify(`Access updated for ${connectionName}.`, "ok");
    } catch (err) {
      setSaveErrors((current) => ({
        ...current,
        [connectionId]: errorMessage(err, "Could not update access."),
      }));
    } finally {
      setSavingId(null);
    }
  }

  const visibleConnections = useMemo(() => {
    const needle = search.trim().toLowerCase();
    if (!needle) return connections;
    return connections.filter((connection) => {
      if (
        connection.name.toLowerCase().includes(needle) ||
        connection.id.toLowerCase().includes(needle)
      ) {
        return true;
      }
      const grants = draftMap[connection.id] ?? [];
      return grants.some((grant) =>
        `${grant.principal_type} ${grant.principal_id}`.toLowerCase().includes(needle),
      );
    });
  }, [connections, draftMap, search]);

  const allDrafts = useMemo(
    () => Object.values(draftMap).flat(),
    [draftMap],
  );
  const userPrincipalCount = useMemo(
    () =>
      new Set(
        allDrafts
          .filter((grant) => grant.principal_type === "user")
          .map((grant) => grant.principal_id.toLowerCase()),
      ).size,
    [allDrafts],
  );
  const serviceAccountPrincipalCount = useMemo(
    () =>
      new Set(
        allDrafts
          .filter((grant) => grant.principal_type === "service_account")
          .map((grant) => grant.principal_id.toLowerCase()),
      ).size,
    [allDrafts],
  );
  const unassignedConnections = connections.filter(
    (connection) => (draftMap[connection.id] ?? []).length === 0,
  ).length;

  if (!allowed) {
    return (
      <section className="page">
        <ForbiddenState message="Access Control requires the access.manage scope." />
      </section>
    );
  }

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <h2>Access Control</h2>
          <p>
            Manage connection ACL grants per principal. Users are identified by their
            User subject or username; service accounts by their client ID.
            Access is default deny; admins bypass ACLs.
          </p>
        </div>
        <div className="row-actions">
          <button
            className="button small"
            type="button"
            disabled={query.loading}
            onClick={query.reload}
          >
            Refresh
          </button>
          <Link className="button small" to="/roles">
            Roles & Scopes
          </Link>
        </div>
      </div>

      <div className="metric-grid">
        <article className="metric-card">
          <span className="metric-label">Connections</span>
          <strong className="metric-value">{connections.length}</strong>
          <div className="metric-meta">
            <span>{unassignedConnections} with no explicit grants</span>
          </div>
        </article>
        <article className="metric-card">
          <span className="metric-label">User grants</span>
          <strong className="metric-value">{allDrafts.filter((g) => g.principal_type === "user").length}</strong>
          <div className="metric-meta">
            <span>{userPrincipalCount} distinct user principals</span>
          </div>
        </article>
        <article className="metric-card">
          <span className="metric-label">Service account grants</span>
          <strong className="metric-value">
            {allDrafts.filter((g) => g.principal_type === "service_account").length}
          </strong>
          <div className="metric-meta">
            <span>{serviceAccountPrincipalCount} distinct client principals</span>
          </div>
        </article>
      </div>

      <div className="toolbar">
        <label className="search">
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <circle cx="11" cy="11" r="6" />
            <path d="m16 16 4 4" />
          </svg>
          <input
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            placeholder="Filter by connection or principal ID"
            aria-label="Filter access grants"
          />
        </label>
        <span className="muted small">
          Default deny · grant read, write or full per principal
        </span>
      </div>

      {query.error && !query.data ? (
        <ErrorBanner
          title="Could not load access grants."
          message={query.error}
          onRetry={query.reload}
        />
      ) : null}
      {query.data && query.data.errors.length > 0 ? (
        <div className="banner warn inline-banner" role="status">
          <div className="banner-copy">
            <strong>Some connections could not be loaded.</strong>
            <span>{query.data.errors.join(" · ")}</span>
          </div>
          <button className="button small" type="button" onClick={query.reload}>
            Retry
          </button>
        </div>
      ) : null}

      {query.loading && !query.data ? (
        <LoadingCard label="Loading connection access…" />
      ) : connections.length === 0 ? (
        <EmptyState
          title="No connections available"
          message="Create a connection before configuring per-principal access grants."
        />
      ) : visibleConnections.length === 0 ? (
        <EmptyState
          title="No matching connections"
          message="Try a different connection name or principal ID."
        />
      ) : (
        <div className="access-list">
          {visibleConnections.map((connection) => {
            const saved = savedMap[connection.id] ?? [];
            const draft = draftMap[connection.id] ?? [];
            const dirty = JSON.stringify(saved) !== JSON.stringify(draft);
            const saving = savingId === connection.id;
            const error = saveErrors[connection.id];
            return (
              <section key={connection.id} className="panel access-card">
                <div className="panel-head">
                  <div>
                    <h3>
                      {connection.name}
                      {dirty ? (
                        <span className="badge badge-warn">Unsaved changes</span>
                      ) : null}
                    </h3>
                    <p className="panel-sub mono-text">{connection.id}</p>
                  </div>
                  <div className="row-actions">
                    <Link
                      className="button small"
                      to={`/connections/${encodeURIComponent(connection.id)}?tab=access`}
                    >
                      Connection
                    </Link>
                    <button
                      className="button small"
                      type="button"
                      disabled={!dirty || saving}
                      onClick={() => updateDraft(connection.id, saved)}
                    >
                      Discard
                    </button>
                    <button
                      className="button small primary"
                      type="button"
                      disabled={!dirty || saving}
                      onClick={() => void saveConnection(connection.id, connection.name)}
                    >
                      {saving ? "Saving…" : "Save access"}
                    </button>
                  </div>
                </div>
                {error ? (
                  <div className="form-message error" role="alert">
                    {error}
                  </div>
                ) : null}
                <GrantEditor
                  grants={draft}
                  onChange={(next) => updateDraft(connection.id, next)}
                  disabled={saving}
                />
              </section>
            );
          })}
        </div>
      )}
    </section>
  );
}
