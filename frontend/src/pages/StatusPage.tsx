import { useApp } from "../context";

function Row({ label, value }: { label: string; value: string | number | boolean | undefined }) {
  return (
    <div className="status-row">
      <span>{label}</span>
      <strong>{value === undefined || value === "" ? "—" : String(value)}</strong>
    </div>
  );
}

export default function StatusPage() {
  const { state, refresh } = useApp();
  const daemon = state?.daemon;
  const store = state?.store;
  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <h2>Runtime status</h2>
          <p>Daemon, store, and dashboard health for this Querion instance.</p>
        </div>
        <button className="button" type="button" onClick={() => void refresh()}>
          Refresh
        </button>
      </div>

      <div className="detail-grid">
        <section className="panel">
          <h3>Daemon</h3>
          <div className="status-list">
            <Row label="Status" value={daemon?.ok ? "Online" : "Offline"} />
            <Row label="Version" value={daemon?.version} />
            <Row label="Generation" value={daemon?.generation} />
            <Row label="Store state" value={daemon?.store_state} />
            <Row label="Store revision" value={daemon?.store_revision} />
            <Row label="Error" value={daemon?.error} />
          </div>
        </section>

        <section className="panel">
          <h3>Store</h3>
          <div className="status-list">
            <Row label="State" value={store?.state} />
            <Row label="Encryption" value={store?.encrypted ? "AES-256-GCM" : "Off"} />
            <Row label="Revision" value={store?.revision} />
            <Row label="Content hash" value={store?.content_hash} />
            <Row label="Error" value={store?.error} />
          </div>
        </section>

        <section className="panel">
          <h3>Dashboard</h3>
          <div className="status-list">
            <Row label="API" value="/api" />
            <Row label="Transport" value="Same-origin HTTP" />
            <Row label="Authentication" value="HttpOnly session cookie" />
            <Row label="CSRF" value="X-Querion-UI header required" />
            <Row label="Profiles" value={state?.profiles.length ?? 0} />
          </div>
        </section>
      </div>
    </section>
  );
}
