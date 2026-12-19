import { useCallback, useEffect, useMemo, useState } from "react";
import {
  errorMessage,
  getOpenSearchAudit,
  getOpenSearchOperations,
} from "../../api";
import { formatDateTime, formatDuration } from "../../format";
import type {
  OpenSearchAuditRecord,
  OpenSearchCapabilities,
  OpenSearchOperationInfo,
} from "../../types";
import { ErrorBanner } from "../States";
import {
  ActionBar,
  asRecord,
  asString,
  parseJsonBody,
  ReadOnlyNotice,
  ResultBlock,
  TextAreaField,
  TextInput,
  useOpenSearchRunner,
} from "./shared";

interface ConnectionPanelProps {
  connectionId: string;
  allowWrites: boolean;
}

const DEFAULT_SECURITY_BODY = `{
  "description": "managed by Querion"
}`;

const RESOURCE_OPTIONS = [
  ["users", "Users", "username"],
  ["roles", "Roles", "role"],
  ["role-mappings", "Role mappings", "role"],
  ["tenants", "Tenants", "tenant"],
  ["config", "Security config", ""],
] as const;

type SecurityResource = (typeof RESOURCE_OPTIONS)[number][0];

function securityPrefix(resource: SecurityResource): string {
  return resource === "role-mappings"
    ? "security.role_mappings"
    : `security.${resource}`;
}

function securityParam(resource: SecurityResource): string | null {
  switch (resource) {
    case "users":
      return "username";
    case "roles":
      return "role";
    case "role-mappings":
      return "role";
    case "tenants":
      return "tenant";
    default:
      return null;
  }
}

export function SecurityPanel({
  connectionId,
  allowWrites,
  capabilities,
  canRead,
  canManage,
}: ConnectionPanelProps & {
  capabilities: OpenSearchCapabilities | null;
  canRead: boolean;
  canManage: boolean;
}) {
  const runner = useOpenSearchRunner(connectionId);
  const [resource, setResource] = useState<SecurityResource>("users");
  const [identifier, setIdentifier] = useState("");
  const [bodyText, setBodyText] = useState(DEFAULT_SECURITY_BODY);
  const featureAvailable =
    capabilities === null || Boolean(capabilities.features.security);
  const writeAllowed = allowWrites && canManage && featureAvailable;

  async function read(operation: string, params: Record<string, string> = {}) {
    if (!featureAvailable) {
      runner.setError("The OpenSearch Security plugin is not available on this deployment.");
      return;
    }
    if (!canRead) {
      runner.setError("Your role does not include opensearch.security.read.");
      return;
    }
    await runner.run(operation, { params });
  }

  async function save() {
    if (!featureAvailable) {
      runner.setError("The OpenSearch Security plugin is not available on this deployment.");
      return;
    }
    const parsed = parseJsonBody(bodyText);
    if (parsed.error) {
      runner.setError(parsed.error);
      return;
    }
    const prefix = securityPrefix(resource);
    const param = securityParam(resource);
    if (resource === "config") {
      await runner.run(
        "security.config.update",
        { body: parsed.value },
        { confirm: "Update OpenSearch security configuration?" },
      );
      return;
    }
    const target = identifier.trim();
    if (!target || !param) {
      runner.setError("Resource identifier is required.");
      return;
    }
    await runner.run(
      `${prefix}.create`,
      { params: { [param]: target }, body: parsed.value },
      { confirm: `Save ${resource} entry ${target}?` },
    );
  }

  async function remove() {
    const prefix = securityPrefix(resource);
    const param = securityParam(resource);
    const target = identifier.trim();
    if (!param || !target) {
      runner.setError("Resource identifier is required to delete an entry.");
      return;
    }
    await runner.run(
      `${prefix}.delete`,
      { params: { [param]: target } },
      { confirm: `Delete ${resource} entry ${target}?` },
    );
  }

  const prefix = securityPrefix(resource);
  const param = securityParam(resource);

  return (
    <div className="detail-stack">
      {!featureAvailable ? (
        <div className="form-message info">
          The OpenSearch Security plugin was not discovered on this deployment.
          Security operations are capability-gated and unavailable.
        </div>
      ) : null}
      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>OpenSearch security</h3>
            <p className="panel-sub">
              Inspect internal users, roles, role mappings, tenants, and security
              configuration. Mutations require the Security plugin, a
              read-write connection, and <code>opensearch.security.manage</code>.
            </p>
          </div>
        </div>
        <div className="form-grid">
          <label className="field">
            <span>Resource</span>
            <select
              value={resource}
              onChange={(event) =>
                setResource(event.target.value as SecurityResource)
              }
            >
              {RESOURCE_OPTIONS.map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </select>
          </label>
          {resource !== "config" ? (
            <TextInput
              label={
                RESOURCE_OPTIONS.find(([value]) => value === resource)?.[2] ||
                "Identifier"
              }
              value={identifier}
              onChange={setIdentifier}
              placeholder={param || "identifier"}
            />
          ) : null}
        </div>
        {resource !== "config" ? (
          <div style={{ marginTop: 14 }}>
            <TextAreaField
              label="Resource JSON"
              value={bodyText}
              onChange={setBodyText}
              rows={8}
            />
          </div>
        ) : null}
        <ActionBar>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead || !featureAvailable}
            onClick={() => void read(resource === "config" ? "security.config.get" : `${prefix}.list`)}
          >
            List
          </button>
          {resource !== "config" ? (
            <button
              className="button"
              type="button"
              disabled={
                Boolean(runner.busy) || !canRead || !featureAvailable || !identifier.trim()
              }
              onClick={() => {
                const target = identifier.trim();
                if (!param) return;
                if (!target) {
                  runner.setError("Resource identifier is required.");
                  return;
                }
                void read(`${prefix}.get`, { [param]: target });
              }}
            >
              Get
            </button>
          ) : null}
        </ActionBar>
        <ReadOnlyNotice
          allowWrites={allowWrites}
          canWrite={canManage && featureAvailable}
          capability="opensearch.security.manage"
        />
        <ActionBar>
          <button
            className="button primary"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void save()}
          >
            Save
          </button>
          {resource !== "config" ? (
            <button
              className="button danger"
              type="button"
              disabled={Boolean(runner.busy) || !writeAllowed || !identifier.trim()}
              onClick={() => void remove()}
            >
              Delete
            </button>
          ) : null}
        </ActionBar>
      </section>
      <ResultBlock runner={runner} />
    </div>
  );
}

function pathParams(path: string): string[] {
  const names: string[] = [];
  for (const match of path.matchAll(/\{([^}]+)\}/g)) {
    if (!names.includes(match[1])) names.push(match[1]);
  }
  return names;
}

export function AdvancedPanel({
  connectionId,
  allowWrites,
  capabilities,
  canAccess,
}: ConnectionPanelProps & {
  capabilities: OpenSearchCapabilities | null;
  canAccess: (capability: string) => boolean;
}) {
  const runner = useOpenSearchRunner(connectionId);
  const [operations, setOperations] = useState<OpenSearchOperationInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [filter, setFilter] = useState("");
  const [classFilter, setClassFilter] = useState<"ALL" | "READ" | "MUTATION">("ALL");
  const [selected, setSelected] = useState<OpenSearchOperationInfo | null>(null);
  const [params, setParams] = useState<Record<string, string>>({});
  const [queryText, setQueryText] = useState("{}");
  const [bodyText, setBodyText] = useState("{}");

  const loadOperations = useCallback(async () => {
    setLoading(true);
    setLoadError("");
    try {
      const response = await getOpenSearchOperations(connectionId);
      setOperations(response.operations ?? []);
    } catch (err) {
      setLoadError(errorMessage(err, "Could not load OpenSearch operations."));
    } finally {
      setLoading(false);
    }
  }, [connectionId]);

  useEffect(() => {
    void loadOperations();
  }, [loadOperations]);

  const visible = useMemo(() => {
    const needle = filter.trim().toLowerCase();
    return operations.filter((op) => {
      if (classFilter !== "ALL" && op.class !== classFilter) return false;
      if (!needle) return true;
      return [op.name, op.description, op.capability, op.requires ?? ""]
        .join(" ")
        .toLowerCase()
        .includes(needle);
    });
  }, [classFilter, filter, operations]);

  const placeholders = selected ? pathParams(selected.path) : [];

  function choose(operation: OpenSearchOperationInfo) {
    setSelected(operation);
    const next: Record<string, string> = {};
    for (const name of pathParams(operation.path)) next[name] = "";
    setParams(next);
    setQueryText("{}");
    setBodyText(
      operation.body_format === "ndjson"
        ? '{"index":{"_index":"logs"}}\n{"message":"hello"}\n'
        : "{}",
    );
    runner.clear();
  }

  function featureAvailable(operation: OpenSearchOperationInfo): boolean {
    if (!operation.requires) return true;
    if (!capabilities) return true;
    return Boolean(capabilities.features[operation.requires]);
  }

  async function execute() {
    if (!selected) return;
    if (!featureAvailable(selected)) {
      runner.setError(
        `Operation requires the ${selected.requires} plugin capability, which is not available.`,
      );
      return;
    }
    if (!canAccess(selected.capability)) {
      runner.setError(`Your role does not include ${selected.capability}.`);
      return;
    }
    if (selected.class === "MUTATION" && !allowWrites) {
      runner.setError("This connection is read-only; mutation operations are blocked.");
      return;
    }
    const cleanParams: Record<string, string> = {};
    for (const [key, value] of Object.entries(params)) {
      if (value.trim()) cleanParams[key] = value.trim();
    }
    for (const required of selected.required ?? []) {
      if (!cleanParams[required]) {
        runner.setError(`Parameter ${required} is required.`);
        return;
      }
    }
    const parsedQuery = parseJsonBody(queryText);
    if (parsedQuery.error) {
      runner.setError(`Query parameters: ${parsedQuery.error}`);
      return;
    }
    const queryObj = asRecord(parsedQuery.value ?? {});
    if (!queryObj) {
      runner.setError("Query parameters must be a JSON object.");
      return;
    }
    const query: Record<string, string> = {};
    for (const [key, value] of Object.entries(queryObj)) {
      query[key] = asString(value) || JSON.stringify(value);
    }
    if (selected.body_format === "ndjson") {
      await runner.run(
        selected.name,
        { params: cleanParams, query, rawBody: bodyText },
        {
          confirm:
            selected.class === "MUTATION"
              ? `Execute mutation ${selected.name}?`
              : undefined,
        },
      );
      return;
    }
    let body: unknown;
    if (selected.body_format === "json") {
      const parsed = parseJsonBody(bodyText);
      if (parsed.error) {
        runner.setError(parsed.error);
        return;
      }
      body = parsed.value;
    }
    await runner.run(
      selected.name,
      { params: cleanParams, query, body },
      {
        confirm:
          selected.class === "MUTATION"
            ? `Execute mutation ${selected.name}?`
            : undefined,
      },
    );
  }

  return (
    <div className="detail-stack">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>All registered operations</h3>
            <p className="panel-sub">
              Execute any registered OpenSearch operation, including
              plugin-gated ISM, transforms, alerting, anomaly detection, and ML
              endpoints. Unknown operations are rejected by the server.
            </p>
          </div>
          <button className="button small" type="button" onClick={() => void loadOperations()}>
            Refresh list
          </button>
        </div>
        {loadError ? (
          <ErrorBanner
            title="Could not load operations."
            message={loadError}
            onRetry={() => void loadOperations()}
          />
        ) : null}
        <div className="toolbar">
          <label className="search">
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <circle cx="11" cy="11" r="6" />
              <path d="m16 16 4 4" />
            </svg>
            <input
              value={filter}
              onChange={(event) => setFilter(event.target.value)}
              placeholder="Filter operations by name, capability, or plugin"
              aria-label="Filter operations"
            />
          </label>
          <div className="segmented" role="group" aria-label="Operation class">
            {(["ALL", "READ", "MUTATION"] as const).map((value) => (
              <button
                key={value}
                type="button"
                className={classFilter === value ? "active" : ""}
                onClick={() => setClassFilter(value)}
              >
                {value === "ALL" ? "All" : value === "READ" ? "Read" : "Mutation"}
              </button>
            ))}
          </div>
        </div>
        {loading ? (
          <p className="table-empty">Loading operations…</p>
        ) : visible.length === 0 ? (
          <p className="table-empty">No operations match the current filter.</p>
        ) : (
          <div className="table-wrap" style={{ marginTop: 12 }}>
            <table className="data-table compact-table">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Class</th>
                  <th>Capability</th>
                  <th>Plugin</th>
                  <th>Description</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {visible.map((operation) => (
                  <tr key={operation.name}>
                    <td className="mono-text">{operation.name}</td>
                    <td>
                      <span
                        className={`badge ${
                          operation.class === "MUTATION"
                            ? "badge-warn"
                            : "badge-info"
                        }`}
                      >
                        {operation.class}
                      </span>
                    </td>
                    <td className="mono-text small">{operation.capability}</td>
                    <td>
                      {operation.requires ? (
                        <span
                          className={`badge ${
                            featureAvailable(operation)
                              ? "badge-ok"
                              : "badge-muted"
                          }`}
                        >
                          {operation.requires}
                        </span>
                      ) : (
                        "—"
                      )}
                    </td>
                    <td>{operation.description}</td>
                    <td>
                      <button
                        className="button small"
                        type="button"
                        onClick={() => choose(operation)}
                      >
                        Select
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {selected ? (
        <section className="panel">
          <div className="panel-head">
            <div>
              <h3 className="mono-heading">{selected.name}</h3>
              <p className="panel-sub">
                {selected.method} {selected.path} · {selected.description}
              </p>
            </div>
            <div className="row-actions">
              <span
                className={`badge ${
                  selected.class === "MUTATION" ? "badge-warn" : "badge-info"
                }`}
              >
                {selected.class}
              </span>
              <span className="badge badge-muted">{selected.capability}</span>
              {selected.requires ? (
                <span className="badge badge-muted">plugin: {selected.requires}</span>
              ) : null}
            </div>
          </div>
          {selected.class === "MUTATION" ? (
            <ReadOnlyNotice
              allowWrites={allowWrites}
              canWrite={canAccess(selected.capability)}
              capability={selected.capability}
            />
          ) : null}
          {!featureAvailable(selected) ? (
            <div className="form-message info">
              This operation requires the{" "}
              <code>{selected.requires}</code> plugin capability, which was not
              discovered for this deployment.
            </div>
          ) : null}
          {placeholders.length > 0 ? (
            <div className="form-grid">
              {placeholders.map((name) => (
                <TextInput
                  key={name}
                  label={`Path parameter: ${name}${selected.required?.includes(name) ? " *" : ""}`}
                  value={params[name] ?? ""}
                  onChange={(value) =>
                    setParams((current) => ({ ...current, [name]: value }))
                  }
                  placeholder={name}
                />
              ))}
            </div>
          ) : null}
          <div style={{ marginTop: 14 }}>
            <TextAreaField
              label="URL query parameters (JSON object)"
              value={queryText}
              onChange={setQueryText}
              rows={3}
            />
          </div>
          {selected.body_format !== "none" ? (
            <div style={{ marginTop: 14 }}>
              <TextAreaField
                label={
                  selected.body_format === "ndjson"
                    ? "NDJSON request body"
                    : "JSON request body"
                }
                value={bodyText}
                onChange={setBodyText}
                rows={10}
              />
            </div>
          ) : null}
          <ActionBar>
            <button
              className="button primary"
              type="button"
              disabled={Boolean(runner.busy)}
              onClick={() => void execute()}
            >
              {runner.busy === selected.name ? "Executing…" : "Execute operation"}
            </button>
            <button className="button" type="button" onClick={() => setSelected(null)}>
              Close
            </button>
          </ActionBar>
        </section>
      ) : null}

      <ResultBlock runner={runner} />
    </div>
  );
}

export function AuditPanel({
  connectionId,
  canRead,
}: {
  connectionId: string;
  canRead: boolean;
}) {
  const [records, setRecords] = useState<OpenSearchAuditRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    if (!canRead) {
      setLoading(false);
      return;
    }
    setLoading(true);
    setError("");
    try {
      const response = await getOpenSearchAudit(connectionId, 100);
      setRecords(response.items ?? response.events ?? []);
    } catch (err) {
      setError(errorMessage(err, "Could not load OpenSearch audit history."));
    } finally {
      setLoading(false);
    }
  }, [canRead, connectionId]);

  useEffect(() => {
    void load();
  }, [load]);

  if (!canRead) {
    return (
      <div className="form-message info">
        Viewing OpenSearch audit history requires the opensearch.audit.read
        capability.
      </div>
    );
  }

  return (
    <div className="detail-stack">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>OpenSearch audit history</h3>
            <p className="panel-sub">
              Successful, failed, and denied operations for this connection,
              including mutations blocked by read-only policy.
            </p>
          </div>
          <button className="button small" type="button" onClick={() => void load()}>
            Refresh
          </button>
        </div>
        {error ? (
          <ErrorBanner
            title="Could not load audit history."
            message={error}
            onRetry={() => void load()}
          />
        ) : null}
        {loading ? (
          <p className="table-empty">Loading audit history…</p>
        ) : records.length === 0 ? (
          <p className="table-empty">No OpenSearch operations recorded yet.</p>
        ) : (
          <div className="table-wrap">
            <table className="data-table compact-table">
              <thead>
                <tr>
                  <th>Timestamp</th>
                  <th>Operation</th>
                  <th>Class</th>
                  <th>Status</th>
                  <th>HTTP</th>
                  <th>Duration</th>
                  <th>Writes</th>
                  <th>Error</th>
                </tr>
              </thead>
              <tbody>
                {records.map((record, index) => (
                  <tr key={`${record.timestamp}-${record.operation}-${index}`}>
                    <td className="nowrap">{formatDateTime(record.timestamp)}</td>
                    <td className="mono-text">{record.operation}</td>
                    <td>{record.class || "—"}</td>
                    <td>
                      <span
                        className={`badge ${
                          record.status === "success"
                            ? "badge-ok"
                            : record.status === "denied"
                              ? "badge-warn"
                              : "badge-danger"
                        }`}
                      >
                        {record.status}
                      </span>
                    </td>
                    <td>{record.http_status || "—"}</td>
                    <td className="nowrap">{formatDuration(record.duration_ms)}</td>
                    <td>{record.allow_writes ? "Allowed" : "Read-only"}</td>
                    <td>
                      {record.error
                        ? `${record.error_kind ? `${record.error_kind}: ` : ""}${record.error}`
                        : "—"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  );
}
