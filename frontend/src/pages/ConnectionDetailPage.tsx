import { useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { providerLabel, transportLabel } from "../components/ConnectionCard";
import { useApp } from "../context";

function paramScalar(params: Record<string, unknown> | undefined, key: string): string {
  const raw = params?.[key];
  if (Array.isArray(raw)) return raw.length ? String(raw[0] ?? "") : "";
  return raw === undefined || raw === null ? "" : String(raw);
}

function caLabel(value: string | undefined): string {
  const source = (value || "").toLowerCase();
  if (source === "aws-rds" || source === "aws-rds-global") return "AWS RDS (embedded)";
  if (!source || source === "system") return "System roots";
  return "Custom file";
}

function Field({ label, value }: { label: string; value: string | number | undefined }) {
  return (
    <div className="detail-field">
      <dt>{label}</dt>
      <dd>{value === "" || value === undefined ? "—" : value}</dd>
    </div>
  );
}

export default function ConnectionDetailPage() {
  const { id } = useParams();
  const { entries, testSaved, remove, notify } = useApp();
  const navigate = useNavigate();
  const [testing, setTesting] = useState(false);
  const entry = entries.find((item) => item.profile.id === id);

  if (!entry) {
    return (
      <section className="page">
        <div className="empty-state">
          <h3>Connection not found</h3>
          <p>It may have been removed or renamed in another client.</p>
          <Link className="button" to="/">
            Back to connections
          </Link>
        </div>
      </section>
    );
  }

  const p = entry.profile;
  const tunnel = p.aws?.ssm_tunnel;
  const inline = (p.credentials.provider || "inline") === "inline";
  const userValue =
    p.credentials.provider === "aws_secrets_manager" ? "from secret" : p.connection.user;

  async function onTest() {
    setTesting(true);
    try {
      const result = await testSaved(p.id!);
      if (result.ok) notify(`Connection passed in ${result.latency_ms}ms.`, "ok");
      else notify(result.error || "Connection test failed.", "error");
    } catch (err) {
      notify(err instanceof Error ? err.message : "Connection test failed.", "error");
    } finally {
      setTesting(false);
    }
  }

  async function onDelete() {
    if (!window.confirm(`Remove ${p.name}? This cannot be undone.`)) return;
    try {
      await remove(p.id!);
      navigate("/");
    } catch (err) {
      notify(err instanceof Error ? err.message : "Remove failed.", "error");
    }
  }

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
          <Link className="button" to="/">
            Back
          </Link>
          <Link className="button" to={`/connections/${p.id}/edit`}>
            Edit
          </Link>
          <button className="button" type="button" disabled={testing} onClick={() => void onTest()}>
            {testing ? "Testing…" : "Test connection"}
          </button>
          <button className="button danger" type="button" onClick={() => void onDelete()}>
            Remove
          </button>
        </div>
      </div>

      <div className="detail-grid">
        <section className="panel">
          <h3>Database</h3>
          <dl>
            <Field label="Host" value={p.connection.host} />
            <Field label="Port" value={p.connection.port} />
            <Field label="Database" value={p.connection.database} />
            <Field label="User" value={userValue} />
            <Field label="SSL mode" value={p.connection.sslmode || "verify-full"} />
            <Field label="CA source" value={caLabel(p.connection.sslrootcert)} />
            <Field label="Client cert" value={p.connection.sslcert} />
            <Field label="Client key" value={p.connection.sslkey} />
            <Field label="Max rows" value={p.max_rows} />
            <Field label="Writes" value={p.allow_writes ? "Allowed" : "Read-only"} />
          </dl>
        </section>

        <section className="panel">
          <h3>Authentication</h3>
          <dl>
            <Field label="Provider" value={providerLabel(entry)} />
            {inline && entry.has_inline_secret ? (
              <Field label="Secret" value="Inline secret stored (redacted)" />
            ) : null}
            {inline && !entry.has_inline_secret && (p.credentials.password || "").startsWith("${") ? (
              <Field label="Environment" value={p.credentials.password} />
            ) : null}
            {inline && !entry.has_inline_secret && !(p.credentials.password || "").startsWith("${") ? (
              <Field label="Secret" value="Not configured" />
            ) : null}
            {p.credentials.provider === "aws_secrets_manager" ? (
              <>
                <Field label="Secret ID" value={p.credentials.secret_id} />
                <Field label="AWS profile" value={p.credentials.profile} />
                <Field label="AWS region" value={p.credentials.region} />
                <Field label="Username field" value={p.credentials.username_field || "username"} />
                <Field label="Password field" value={p.credentials.password_field || "password"} />
                <Field label="Version stage" value={p.credentials.version_stage || "AWSCURRENT"} />
              </>
            ) : null}
            {p.credentials.provider === "aws_iam" ? (
              <>
                <Field label="AWS profile" value={p.credentials.profile} />
                <Field label="AWS region" value={p.credentials.region} />
              </>
            ) : null}
          </dl>
        </section>

        <section className="panel">
          <h3>Transport</h3>
          {tunnel ? (
            <dl>
              <Field label="Mode" value={transportLabel(entry)} />
              <Field label="AWS profile" value={p.aws?.profile} />
              <Field label="AWS region" value={p.aws?.region} />
              <Field label="SSM target" value={tunnel.target} />
              <Field label="Document" value={tunnel.document_name} />
              <Field label="Remote host" value={paramScalar(tunnel.parameters, "host")} />
              <Field label="Remote port" value={paramScalar(tunnel.parameters, "portNumber")} />
              <Field
                label="Local port"
                value={paramScalar(tunnel.parameters, "localPortNumber") || "ephemeral"}
              />
              <Field
                label="Insecure tunnel TLS"
                value={p.connection.allow_insecure_tunnel_tls ? "Allowed" : "No"}
              />
            </dl>
          ) : (
            <dl>
              <Field label="Mode" value={transportLabel(entry)} />
              <Field label="SSM tunnel" value="Not configured" />
            </dl>
          )}
        </section>
      </div>
    </section>
  );
}
