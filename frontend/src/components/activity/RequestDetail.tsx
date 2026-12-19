import {
  formatActor,
  formatDateTime,
  formatDuration,
  formatStatusLabel,
} from "../../format";
import type { RequestRecord } from "../../types";
import CopyButton from "../CopyButton";
import DetailField from "../DetailField";
import StatusBadge from "../StatusBadge";
import { ExecutionsTable } from "./ActivityTables";

export default function RequestDetail({ request }: { request: RequestRecord }) {
  const metadata = request.metadata ?? {};
  const hasMetadata = Object.keys(metadata).length > 0;
  const executions = request.executions ?? [];

  return (
    <div className="detail-stack">
      <section className="panel">
        <div className="detail-head">
          <div>
            <p className="eyebrow">Request</p>
            <h3 className="mono-heading">{request.request_id}</h3>
          </div>
          <div className="row-actions">
            <StatusBadge status={request.status} />
            <CopyButton value={request.request_id} label="Copy ID" />
          </div>
        </div>
        <dl className="detail-grid compact-grid">
          <DetailField label="Operation" mono>
            {request.operation}
          </DetailField>
          <DetailField label="Endpoint" mono>
            {request.endpoint}
          </DetailField>
          <DetailField label="Tool name" mono>
            {request.tool_name}
          </DetailField>
          <DetailField label="Protocol">{request.protocol}</DetailField>
          <DetailField label="Started">{formatDateTime(request.started_at)}</DetailField>
          <DetailField label="Completed">{formatDateTime(request.completed_at)}</DetailField>
          <DetailField label="Duration">{formatDuration(request.duration_ms)}</DetailField>
          <DetailField label="HTTP status">{request.http_status}</DetailField>
          <DetailField label="Connection">
            {request.connection_name || request.connection_id}
          </DetailField>
          <DetailField label="Actor type">{formatStatusLabel(request.actor_type)}</DetailField>
          <DetailField label="Actor">{formatActor(request)}</DetailField>
          <DetailField label="User ID" mono>
            {request.user_id}
          </DetailField>
          <DetailField label="Service account ID" mono>
            {request.service_account_id}
          </DetailField>
          <DetailField label="Client ID" mono>
            {request.client_id}
          </DetailField>
          <DetailField label="Source IP" mono>
            {request.source_ip}
          </DetailField>
          <DetailField label="Instance ID" mono>
            {request.instance_id}
          </DetailField>
          <DetailField label="Error code" mono>
            {request.error_code}
          </DetailField>
          <DetailField label="Error details" wide>
            {request.error_details}
          </DetailField>
          <DetailField label="User agent" wide>
            {request.user_agent}
          </DetailField>
          <DetailField label="Client fingerprint" mono wide>
            {request.client_fingerprint}
          </DetailField>
        </dl>
      </section>

      <section className="panel">
        <h3>Metadata</h3>
        {hasMetadata ? (
          <pre className="code-block">{JSON.stringify(metadata, null, 2)}</pre>
        ) : (
          <p className="muted">No additional metadata was recorded.</p>
        )}
      </section>

      <section className="panel">
        <div className="panel-head">
          <h3>Linked query executions</h3>
          <span className="muted small">{executions.length} total</span>
        </div>
        {executions.length > 0 ? (
          <ExecutionsTable items={executions} />
        ) : (
          <p className="table-empty">No query executions are linked to this request.</p>
        )}
      </section>
    </div>
  );
}
