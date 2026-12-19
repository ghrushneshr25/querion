import { Link } from "react-router-dom";
import { useAuth } from "../../auth/AuthContext";
import {
  formatActor,
  formatDateTime,
  formatDuration,
  formatStatusLabel,
} from "../../format";
import type { ExecutionRecord } from "../../types";
import CopyButton from "../CopyButton";
import DetailField from "../DetailField";
import StatusBadge from "../StatusBadge";

function RequestSummary({ request }: { request: NonNullable<ExecutionRecord["request"]> }) {
  return (
    <section className="panel">
      <div className="panel-head">
        <h3>Linked request</h3>
        <Link
          className="button small"
          to={`/activity/requests/${encodeURIComponent(request.request_id)}`}
        >
          Open request
        </Link>
      </div>
      <dl className="detail-grid compact-grid">
        <DetailField label="Request ID" mono>
          {request.request_id}
        </DetailField>
        <DetailField label="Operation" mono>
          {request.operation}
        </DetailField>
        <DetailField label="Status">
          <StatusBadge status={request.status} />
        </DetailField>
        <DetailField label="Protocol">{request.protocol}</DetailField>
        <DetailField label="Actor type">{formatStatusLabel(request.actor_type)}</DetailField>
        <DetailField label="Actor">{formatActor(request)}</DetailField>
        <DetailField label="Started">{formatDateTime(request.started_at)}</DetailField>
        <DetailField label="Duration">{formatDuration(request.duration_ms)}</DetailField>
        <DetailField label="Source IP" mono>
          {request.source_ip}
        </DetailField>
        <DetailField label="Client ID" mono>
          {request.client_id}
        </DetailField>
      </dl>
    </section>
  );
}

export default function ExecutionDetail({
  execution,
}: {
  execution: ExecutionRecord;
}) {
  const { can } = useAuth();
  const canReadQueryText = can("activity.query_text.read");
  const metadata = execution.metadata ?? {};
  const hasMetadata = Object.keys(metadata).length > 0;
  const fingerprint = execution.query_fingerprint ?? "";
  const textRestricted =
    Boolean(execution.query_text_restricted) ||
    (!canReadQueryText && !execution.query_text);
  const hasQueryText =
    canReadQueryText &&
    !execution.query_text_restricted &&
    typeof execution.query_text === "string" &&
    execution.query_text.length > 0;

  return (
    <div className="detail-stack">
      <section className="panel">
        <div className="detail-head">
          <div>
            <p className="eyebrow">Query execution</p>
            <h3 className="mono-heading">{execution.execution_id}</h3>
          </div>
          <div className="row-actions">
            <StatusBadge status={execution.status} />
            <CopyButton value={execution.execution_id} label="Copy ID" />
          </div>
        </div>
        <dl className="detail-grid compact-grid">
          <DetailField label="Operation" mono>
            {execution.operation_type}
          </DetailField>
          <DetailField label="Connection">
            {execution.connection_name || execution.connection_id}
          </DetailField>
          <DetailField label="Database" mono>
            {execution.database_name}
          </DetailField>
          <DetailField label="Schema" mono>
            {execution.schema_name}
          </DetailField>
          <DetailField label="Started">{formatDateTime(execution.started_at)}</DetailField>
          <DetailField label="Completed">{formatDateTime(execution.completed_at)}</DetailField>
          <DetailField label="Duration">{formatDuration(execution.duration_ms)}</DetailField>
          <DetailField label="Protocol">{execution.protocol}</DetailField>
          <DetailField label="Actor type">{formatStatusLabel(execution.actor_type)}</DetailField>
          <DetailField label="Actor">{formatActor(execution)}</DetailField>
          <DetailField label="User ID" mono>
            {execution.user_id}
          </DetailField>
          <DetailField label="Service account ID" mono>
            {execution.service_account_id}
          </DetailField>
          <DetailField label="Client ID" mono>
            {execution.client_id}
          </DetailField>
          <DetailField label="Rows returned">{execution.rows_returned}</DetailField>
          <DetailField label="Rows affected">{execution.rows_affected}</DetailField>
          <DetailField label="Timed out">{execution.timed_out ? "Yes" : "No"}</DetailField>
          <DetailField label="Cancelled">{execution.cancelled ? "Yes" : "No"}</DetailField>
          <DetailField label="Instance ID" mono>
            {execution.instance_id}
          </DetailField>
          <DetailField label="Request ID" mono>
            {execution.request_id ? (
              <Link
                className="mono-link"
                to={`/activity/requests/${encodeURIComponent(execution.request_id)}`}
              >
                {execution.request_id}
              </Link>
            ) : (
              "—"
            )}
          </DetailField>
          <DetailField label="Error code" mono>
            {execution.error_code}
          </DetailField>
          <DetailField label="Error details" wide>
            {execution.error_details}
          </DetailField>
        </dl>
      </section>

      <section className="panel">
        <div className="panel-head">
          <h3>Query text</h3>
          <div className="row-actions">
            {execution.redaction_applied ? (
              <span className="badge badge-info">Redaction applied</span>
            ) : null}
            <StatusBadge
              status={canReadQueryText ? "success" : "denied"}
              label={canReadQueryText ? "Query text allowed" : "Restricted"}
              tone={canReadQueryText ? "ok" : "muted"}
            />
          </div>
        </div>

        {textRestricted || !canReadQueryText ? (
          <div className="restricted-box">
            <strong>Query text is restricted</strong>
            <p>
              {canReadQueryText
                ? "The server marked the query text as restricted for this record."
                : "Your role does not include the activity.query_text.read capability. The fingerprint and execution metadata remain visible."}
            </p>
          </div>
        ) : hasQueryText ? (
          <pre className="code-block sql-block">{execution.query_text}</pre>
        ) : (
          <div className="restricted-box">
            <strong>Query text not captured</strong>
            <p>
              Query text storage may be disabled or redacted for this execution.
              Fingerprints are still recorded for grouping.
            </p>
          </div>
        )}

        <div className="fingerprint-row">
          <div>
            <span className="detail-label">Query fingerprint</span>
            <code className="fingerprint-value">{fingerprint || "—"}</code>
          </div>
          {fingerprint ? <CopyButton value={fingerprint} label="Copy fingerprint" /> : null}
          {execution.fingerprint_version !== undefined ? (
            <span className="muted small">v{execution.fingerprint_version}</span>
          ) : null}
        </div>
      </section>

      {execution.request ? <RequestSummary request={execution.request} /> : null}

      <section className="panel">
        <h3>Metadata</h3>
        {hasMetadata ? (
          <pre className="code-block">{JSON.stringify(metadata, null, 2)}</pre>
        ) : (
          <p className="muted">No additional metadata was recorded.</p>
        )}
      </section>
    </div>
  );
}
