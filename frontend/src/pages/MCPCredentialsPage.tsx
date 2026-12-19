import { useCallback, useEffect, useState, type FormEvent } from "react";
import {
  createMCPCredential,
  getMCPCredentials,
  revokeMCPCredential,
  type MCPCredential,
} from "../api/account";
import { errorMessage } from "../api/client";
import CopyButton from "../components/CopyButton";
import { useAuth } from "../auth/AuthContext";

function fmtDate(value?: string | null): string {
  if (!value) return "—";
  const d = new Date(value);
  return Number.isNaN(d.getTime()) ? value : d.toLocaleString();
}

export default function MCPCredentialsPage() {
  const { isPersonal } = useAuth();
  const [items, setItems] = useState<MCPCredential[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [label, setLabel] = useState("");
  const [expiresInDays, setExpiresInDays] = useState("");
  const [busy, setBusy] = useState(false);
  const [created, setCreated] = useState<MCPCredential | null>(null);

  const load = useCallback(async () => {
    if (isPersonal) {
      setLoading(false);
      return;
    }
    setLoading(true);
    try {
      setItems(await getMCPCredentials());
      setError("");
    } catch (err) {
      setError(errorMessage(err, "Could not load MCP credentials."));
    } finally {
      setLoading(false);
    }
  }, [isPersonal]);

  useEffect(() => {
    void load();
  }, [load]);

  async function onCreate(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    setCreated(null);
    try {
      const days = Number(expiresInDays);
      const cred = await createMCPCredential(label.trim(), Number.isFinite(days) ? days : undefined);
      setCreated(cred);
      setLabel("");
      setExpiresInDays("");
      await load();
    } catch (err) {
      setError(errorMessage(err, "Could not create MCP credential."));
    } finally {
      setBusy(false);
    }
  }

  async function onRevoke(cred: MCPCredential) {
    if (!window.confirm(`Revoke MCP credential ${cred.label || cred.client_id}?`)) return;
    try {
      await revokeMCPCredential(cred.id);
      if (created?.id === cred.id) setCreated(null);
      await load();
    } catch (err) {
      setError(errorMessage(err, "Could not revoke credential."));
    }
  }

  if (isPersonal) {
    return (
      <section className="page">
        <div className="page-heading">
          <div>
            <h2>MCP Credentials</h2>
          </div>
        </div>
        <div className="panel empty-state">
          <h3>Personal edition</h3>
          <p>
            Personal edition uses the local SQLite daemon/bridge and does not require MCP client
            credentials. Commercial edition supports per-user client ID and secret credentials.
          </p>
        </div>
      </section>
    );
  }

  return (
    <section className="page">
      <div className="page-heading">
        <div>
          <h2>MCP Credentials</h2>
          <p>Create client credentials for MCP hosts. Requests are identified as your user and keep your roles and connection access.</p>
        </div>
        <button className="button" type="button" onClick={() => void load()}>
          Refresh
        </button>
      </div>

      {error ? <div className="banner error" role="alert">{error}</div> : null}

      {created ? (
        <div className="panel" style={{ marginBottom: 16 }}>
          <h3>New MCP credential created</h3>
          <p className="muted small">
            Copy the client secret now. It is shown once and cannot be retrieved again.
          </p>
          <dl className="detail-grid">
            <div className="detail-field">
              <dt>Client ID</dt>
              <dd className="mono-text">
                {created.client_id} <CopyButton value={created.client_id} />
              </dd>
            </div>
            <div className="detail-field">
              <dt>Client secret</dt>
              <dd className="mono-text">
                {created.client_secret} <CopyButton value={created.client_secret ?? ""} />
              </dd>
            </div>
          </dl>
          <div className="form-message info" role="status" style={{ marginTop: 12 }}>
            <div>Use with <code>querion connect</code> or an MCP HTTP client:</div>
            <pre className="mono-text" style={{ whiteSpace: "pre-wrap", margin: "8px 0 0" }}>
{`QUERION_CLIENT_ID=${created.client_id}
QUERION_CLIENT_SECRET=${created.client_secret ?? ""}`}
            </pre>
            <div className="muted small" style={{ marginTop: 6 }}>
              HTTP clients can send <code>Authorization: Basic base64(client_id:client_secret)</code> or{" "}
              <code>Authorization: Bearer client_id:client_secret</code> to the MCP endpoint.
            </div>
          </div>
        </div>
      ) : null}

      <div className="panel" style={{ marginBottom: 16 }}>
        <h3>Create credential</h3>
        <form className="form-grid" onSubmit={(event) => void onCreate(event)}>
          <label className="field">
            <span>Label (optional)</span>
            <input value={label} onChange={(e) => setLabel(e.target.value)} placeholder="Cursor on laptop" />
          </label>
          <label className="field">
            <span>Expires in days (optional)</span>
            <input
              type="number"
              min={0}
              value={expiresInDays}
              onChange={(e) => setExpiresInDays(e.target.value)}
              placeholder="No expiry"
            />
          </label>
          <div className="row-actions" style={{ alignItems: "end" }}>
            <button className="button primary" type="submit" disabled={busy}>
              {busy ? "Creating…" : "Create credential"}
            </button>
          </div>
        </form>
      </div>

      <div className="panel">
        <h3>Your credentials</h3>
        {loading ? (
          <p className="muted">Loading…</p>
        ) : items.length === 0 ? (
          <p className="muted">No MCP credentials yet.</p>
        ) : (
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Label</th>
                  <th>Client ID</th>
                  <th>Created</th>
                  <th>Expires</th>
                  <th>Last used</th>
                  <th>Status</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {items.map((cred) => (
                  <tr key={cred.id}>
                    <td>{cred.label || "—"}</td>
                    <td className="mono-text">{cred.client_id}</td>
                    <td>{fmtDate(cred.created_at)}</td>
                    <td>{cred.expires_at ? fmtDate(cred.expires_at) : "Never"}</td>
                    <td>{cred.last_used_at ? fmtDate(cred.last_used_at) : "Never"}</td>
                    <td>{cred.revoked_at ? "Revoked" : "Active"}</td>
                    <td>
                      {!cred.revoked_at ? (
                        <button className="button small danger" type="button" onClick={() => void onRevoke(cred)}>
                          Revoke
                        </button>
                      ) : null}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </section>
  );
}
