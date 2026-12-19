import { Link, useParams } from "react-router-dom";
import { getRequest } from "../api";
import RequestDetail from "../components/activity/RequestDetail";
import {
  ErrorBanner,
  ForbiddenState,
  LoadingCard,
} from "../components/States";
import { useAsyncData } from "../hooks";

export default function RequestDetailPage() {
  const { id } = useParams();
  const query = useAsyncData(
    () => {
      if (!id) return Promise.reject(new Error("Missing request ID."));
      return getRequest(id);
    },
    [id],
  );

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <p className="eyebrow">Activity detail</p>
          <h2>Request</h2>
          <p>Request metadata, actor details and linked query executions.</p>
        </div>
        <div className="row-actions">
          <Link className="button" to="/activity?view=requests">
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
        <ForbiddenState message="Viewing request detail requires the activity.read scope and connection visibility." />
      ) : query.errorStatus === 404 ? (
        <div className="empty-state">
          <h3>Request not found</h3>
          <p>
            The request may have been removed by retention, or it is not visible to
            your account.
          </p>
          <Link className="button" to="/activity?view=requests">
            Back to Activity
          </Link>
        </div>
      ) : query.error && !query.data ? (
        <ErrorBanner
          title="Could not load request."
          message={query.error}
          onRetry={query.reload}
        />
      ) : query.loading && !query.data ? (
        <LoadingCard label="Loading request…" />
      ) : query.data ? (
        <RequestDetail request={query.data} />
      ) : null}
    </section>
  );
}
