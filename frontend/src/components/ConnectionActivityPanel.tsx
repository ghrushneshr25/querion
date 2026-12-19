import { Link } from "react-router-dom";
import {
  listAudit,
  listExecutions,
  listRequests,
} from "../api";
import { useAuth } from "../auth/AuthContext";
import { useAsyncData } from "../hooks";
import { ErrorBanner, ForbiddenState, LoadingCard } from "./States";
import {
  AuditTable,
  ExecutionsTable,
  RequestsTable,
} from "./activity/ActivityTables";

function activityLink(view: string, connectionId: string): string {
  const params = new URLSearchParams();
  params.set("view", view);
  params.set("connection_id", connectionId);
  return `/activity?${params.toString()}`;
}

export default function ConnectionActivityPanel({
  connectionId,
}: {
  connectionId: string;
}) {
  const { can } = useAuth();
  const allowed = can("activity.read", connectionId);
  const { data, loading, error, reload } = useAsyncData(async () => {
    if (!allowed) {
      return null;
    }
    const filters = { connection_id: connectionId, limit: 20 };
    const [requests, executions, audit] = await Promise.all([
      listRequests(filters),
      listExecutions(filters),
      listAudit(filters),
    ]);
    return { requests, executions, audit };
  }, [connectionId, allowed]);

  if (!allowed) {
    return (
      <ForbiddenState message="Connection activity requires the activity.read scope and read access to this connection." />
    );
  }

  if (loading && !data) {
    return <LoadingCard label="Loading connection activity…" />;
  }
  if (error && !data) {
    return (
      <ErrorBanner
        title="Could not load connection activity."
        message={error}
        onRetry={reload}
      />
    );
  }
  if (!data) {
    return (
      <div className="empty-state">
        <h3>No activity</h3>
        <p>No activity is available for this connection.</p>
      </div>
    );
  }

  return (
    <div className="detail-stack">
      {error ? (
        <ErrorBanner
          title="Could not refresh connection activity."
          message={error}
          onRetry={reload}
        />
      ) : null}

      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Recent requests</h3>
            <p className="panel-sub">Latest 20 requests associated with this connection.</p>
          </div>
          <div className="row-actions">
            <button className="button small" type="button" onClick={reload}>
              Refresh
            </button>
            <Link className="button small" to={activityLink("requests", connectionId)}>
              Open in Activity
            </Link>
          </div>
        </div>
        <RequestsTable items={data.requests.items} />
      </section>

      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Recent query executions</h3>
            <p className="panel-sub">
              Latest 20 executions. Query text is shown in execution detail when
              your role permits.
            </p>
          </div>
          <Link
            className="button small"
            to={`/query-history?${new URLSearchParams({ connection_id: connectionId }).toString()}`}
          >
            Query History
          </Link>
        </div>
        <ExecutionsTable items={data.executions.items} />
      </section>

      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Recent audit events</h3>
            <p className="panel-sub">Latest 20 audit events scoped to this connection.</p>
          </div>
          <Link className="button small" to={activityLink("denied", connectionId)}>
            Open in Activity
          </Link>
        </div>
        <AuditTable items={data.audit.items} />
      </section>
    </div>
  );
}
