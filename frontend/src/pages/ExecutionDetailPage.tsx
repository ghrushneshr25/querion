import { Link, useParams } from "react-router-dom";
import { getExecution } from "../api";
import ExecutionDetail from "../components/activity/ExecutionDetail";
import {
  ErrorBanner,
  ForbiddenState,
  LoadingCard,
} from "../components/States";
import { useAsyncData } from "../hooks";

export default function ExecutionDetailPage() {
  const { id } = useParams();
  const query = useAsyncData(
    () => {
      if (!id) return Promise.reject(new Error("Missing execution ID."));
      return getExecution(id);
    },
    [id],
  );

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <p className="eyebrow">Activity detail</p>
          <h2>Query execution</h2>
          <p>
            Execution metadata, fingerprint and permission-gated SQL text.
          </p>
        </div>
        <div className="row-actions">
          <Link className="button" to="/query-history">
            Back to Query History
          </Link>
          <Link className="button" to="/activity?view=query-history">
            Back to Activity
          </Link>
          <button
            className="button small"
            type="button"
            disabled={query.loading}
            onClick={query.reload}
          >
            Refresh
          </button>
        </div>
      </div>

      {query.errorStatus === 403 ? (
        <ForbiddenState message="Viewing execution detail requires the activity.read scope and connection visibility." />
      ) : query.errorStatus === 404 ? (
        <div className="empty-state">
          <h3>Execution not found</h3>
          <p>
            The execution may have been removed by retention, or it is not visible to
            your account.
          </p>
          <Link className="button" to="/query-history">
            Back to Query History
          </Link>
        </div>
      ) : query.error && !query.data ? (
        <ErrorBanner
          title="Could not load execution."
          message={query.error}
          onRetry={query.reload}
        />
      ) : query.loading && !query.data ? (
        <LoadingCard label="Loading execution…" />
      ) : query.data ? (
        <ExecutionDetail execution={query.data} />
      ) : null}
    </section>
  );
}
