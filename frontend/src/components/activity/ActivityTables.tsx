import { Link } from "react-router-dom";
import {
  formatActor,
  formatDateTime,
  formatDuration,
  formatStatusLabel,
  shortId,
  truncateMiddle,
  unifiedActor,
} from "../../format";
import type {
  AuditEvent,
  ExecutionRecord,
  RequestRecord,
  UnifiedActivity,
} from "../../types";
import StatusBadge from "../StatusBadge";

export function Pagination({
  hasPrevious,
  hasNext,
  onPrevious,
  onNext,
  loading,
}: {
  hasPrevious: boolean;
  hasNext: boolean;
  onPrevious: () => void;
  onNext: () => void;
  loading?: boolean;
}) {
  return (
    <div className="pagination">
      <button
        className="button small"
        type="button"
        disabled={!hasPrevious || loading}
        onClick={onPrevious}
      >
        Previous page
      </button>
      <span className="pagination-hint">
        Cursor pagination · newest first
      </span>
      <button
        className="button small"
        type="button"
        disabled={!hasNext || loading}
        onClick={onNext}
      >
        Next page
      </button>
    </div>
  );
}

export function ActivityKindBadge({ kind }: { kind: UnifiedActivity["kind"] }) {
  const label = kind === "request" ? "Request" : kind === "execution" ? "Query" : "Audit";
  const tone = kind === "request" ? "info" : kind === "execution" ? "ok" : "muted";
  return <span className={`badge badge-${tone}`}>{label}</span>;
}

export function RequestsTable({ items }: { items: RequestRecord[] }) {
  if (items.length === 0) {
    return <p className="table-empty">No requests match the current filters.</p>;
  }
  return (
    <div className="table-wrap">
      <table className="data-table">
        <thead>
          <tr>
            <th>Started</th>
            <th>Request</th>
            <th>Operation</th>
            <th>Actor</th>
            <th>Connection</th>
            <th>Status</th>
            <th>Duration</th>
          </tr>
        </thead>
        <tbody>
          {items.map((item) => (
            <tr key={item.request_id}>
              <td className="nowrap">{formatDateTime(item.started_at)}</td>
              <td>
                <Link
                  className="mono-link"
                  to={`/activity/requests/${encodeURIComponent(item.request_id)}`}
                  title={item.request_id}
                >
                  {shortId(item.request_id)}
                </Link>
                {item.protocol ? (
                  <div className="cell-sub">{item.protocol}</div>
                ) : null}
              </td>
              <td>
                <span className="mono-text">{item.operation || item.endpoint || "—"}</span>
                {item.endpoint && item.operation && item.endpoint !== item.operation ? (
                  <div className="cell-sub mono-text">{item.endpoint}</div>
                ) : null}
              </td>
              <td>
                {formatActor(item)}
                {item.actor_type ? <div className="cell-sub">{item.actor_type}</div> : null}
              </td>
              <td>{item.connection_name || item.connection_id || "—"}</td>
              <td>
                <StatusBadge status={item.status} />
              </td>
              <td className="nowrap">{formatDuration(item.duration_ms)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function ExecutionsTable({ items }: { items: ExecutionRecord[] }) {
  if (items.length === 0) {
    return <p className="table-empty">No query executions match the current filters.</p>;
  }
  return (
    <div className="table-wrap">
      <table className="data-table">
        <thead>
          <tr>
            <th>Started</th>
            <th>Execution</th>
            <th>Connection</th>
            <th>Operation</th>
            <th>Actor</th>
            <th>Status</th>
            <th>Duration</th>
            <th>Rows</th>
            <th>Fingerprint</th>
          </tr>
        </thead>
        <tbody>
          {items.map((item) => {
            const rows =
              item.rows_returned !== null && item.rows_returned !== undefined
                ? item.rows_returned
                : item.rows_affected;
            const fingerprint = item.query_fingerprint ?? "";
            return (
              <tr key={item.execution_id}>
                <td className="nowrap">{formatDateTime(item.started_at)}</td>
                <td>
                  <Link
                    className="mono-link"
                    to={`/activity/executions/${encodeURIComponent(item.execution_id)}`}
                    title={item.execution_id}
                  >
                    {shortId(item.execution_id)}
                  </Link>
                </td>
                <td>{item.connection_name || item.connection_id || "—"}</td>
                <td>
                  <span className="mono-text">{item.operation_type || "—"}</span>
                </td>
                <td>{formatActor(item)}</td>
                <td>
                  <StatusBadge status={item.status} />
                </td>
                <td className="nowrap">{formatDuration(item.duration_ms)}</td>
                <td>{rows === null || rows === undefined ? "—" : rows}</td>
                <td>
                  {fingerprint ? (
                    <code title={fingerprint}>{truncateMiddle(fingerprint, 8, 6)}</code>
                  ) : (
                    "—"
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

export function AuditTable({ items }: { items: AuditEvent[] }) {
  if (items.length === 0) {
    return <p className="table-empty">No audit events match the current filters.</p>;
  }
  return (
    <div className="table-wrap">
      <table className="data-table">
        <thead>
          <tr>
            <th>Time</th>
            <th>Event</th>
            <th>Operation</th>
            <th>Actor</th>
            <th>Connection</th>
            <th>Status</th>
            <th>Details</th>
          </tr>
        </thead>
        <tbody>
          {items.map((item) => {
            const metadata = item.metadata ?? {};
            const hasMetadata = Object.keys(metadata).length > 0;
            const hasLinks = Boolean(item.request_id || item.execution_id);
            return (
              <tr key={item.event_id}>
                <td className="nowrap">{formatDateTime(item.timestamp)}</td>
                <td>
                  <span className="badge badge-muted">
                    {formatStatusLabel(item.event_type) || "event"}
                  </span>
                </td>
                <td className="mono-text">{item.operation || "—"}</td>
                <td>
                  {formatActor(item)}
                  {item.actor_type ? <div className="cell-sub">{item.actor_type}</div> : null}
                </td>
                <td>{item.connection_name || item.connection_id || "—"}</td>
                <td>
                  <StatusBadge status={item.status} />
                </td>
                <td>
                  {hasMetadata || hasLinks ? (
                    <details className="inline-details">
                      <summary>View</summary>
                      <div className="details-body">
                        {hasLinks ? (
                          <div className="details-links">
                            {item.request_id ? (
                              <Link
                                className="mono-link"
                                to={`/activity/requests/${encodeURIComponent(item.request_id)}`}
                              >
                                request {shortId(item.request_id)}
                              </Link>
                            ) : null}
                            {item.execution_id ? (
                              <Link
                                className="mono-link"
                                to={`/activity/executions/${encodeURIComponent(item.execution_id)}`}
                              >
                                execution {shortId(item.execution_id)}
                              </Link>
                            ) : null}
                          </div>
                        ) : null}
                        {hasMetadata ? (
                          <pre className="code-block compact">
                            {JSON.stringify(metadata, null, 2)}
                          </pre>
                        ) : null}
                      </div>
                    </details>
                  ) : (
                    <span className="cell-sub">{shortId(item.event_id)}</span>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

export function UnifiedActivityTable({ items }: { items: UnifiedActivity[] }) {
  if (items.length === 0) {
    return <p className="table-empty">No recent activity in this time range.</p>;
  }
  return (
    <div className="table-wrap">
      <table className="data-table">
        <thead>
          <tr>
            <th>Type</th>
            <th>Time</th>
            <th>Operation</th>
            <th>Actor</th>
            <th>Connection</th>
            <th>Status</th>
            <th>Duration</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {items.map((item) => {
            const detailPath =
              item.kind === "request"
                ? `/activity/requests/${encodeURIComponent(item.id)}`
                : item.kind === "execution"
                  ? `/activity/executions/${encodeURIComponent(item.id)}`
                  : null;
            return (
              <tr key={`${item.kind}:${item.id}`}>
                <td>
                  <ActivityKindBadge kind={item.kind} />
                </td>
                <td className="nowrap">{formatDateTime(item.timestamp)}</td>
                <td>
                  <span className="mono-text">{item.operation || "—"}</span>
                </td>
                <td>{unifiedActor(item)}</td>
                <td>{item.connection_name || item.connection_id || "—"}</td>
                <td>
                  <StatusBadge status={item.status} />
                </td>
                <td className="nowrap">{formatDuration(item.duration_ms)}</td>
                <td>
                  {detailPath ? (
                    <Link className="button small" to={detailPath}>
                      View
                    </Link>
                  ) : (
                    <span className="cell-sub">{shortId(item.id)}</span>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
