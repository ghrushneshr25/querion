import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { useAuth } from "../auth/AuthContext";
import BrandArtwork from "../components/BrandArtwork";
import ConnectionCard from "../components/ConnectionCard";
import { ForbiddenState } from "../components/States";
import { useApp } from "../context";

type View = "all" | "direct" | "ssm";

export default function ConnectionsPage() {
  const { entries, testSaved, remove, notify, state } = useApp();
  const { can, canEditConnection } = useAuth();
  const [filter, setFilter] = useState("");
  const [view, setView] = useState<View>("all");
  const [sort, setSort] = useState("name");
  const [testing, setTesting] = useState<Set<string>>(() => new Set());
  const [removing, setRemoving] = useState<Set<string>>(() => new Set());
  const canCreate = can("connection.manage");
  const allowed = can("connection.read");

  const visible = useMemo(() => {
    const needle = filter.trim().toLowerCase();
    return entries
      .filter((entry) => {
        const tunnel = Boolean(entry.profile.aws?.ssm_tunnel);
        if (view === "ssm" && !tunnel) return false;
        if (view === "direct" && tunnel) return false;
        if (!needle) return true;
        const p = entry.profile;
        return [
          p.name,
          p.connection.database,
          p.connection.host,
          p.connection.user,
          p.connection.endpoint,
          p.connection.engine,
          p.id,
        ]
          .filter(Boolean)
          .join(" ")
          .toLowerCase()
          .includes(needle);
      })
      .sort((a, b) => {
        if (sort === "database") {
          return a.profile.connection.database.localeCompare(
            b.profile.connection.database,
          );
        }
        if (sort === "tls") {
          return (a.profile.connection.sslmode || "").localeCompare(
            b.profile.connection.sslmode || "",
          );
        }
        return a.profile.name.localeCompare(b.profile.name);
      });
  }, [entries, filter, sort, view]);

  async function onTest(id: string) {
    if (!canEditConnection(id) || testing.has(id)) return;
    setTesting((current) => new Set(current).add(id));
    try {
      const result = await testSaved(id);
      if (result.ok) {
        notify(`Connection passed in ${result.latency_ms}ms.`, "ok");
      } else {
        notify(result.error || "Connection test failed.", "error");
      }
    } catch (err) {
      notify(err instanceof Error ? err.message : "Connection test failed.", "error");
    } finally {
      setTesting((current) => {
        const next = new Set(current);
        next.delete(id);
        return next;
      });
    }
  }

  async function onDelete(id: string, name: string) {
    if (!canEditConnection(id) || removing.has(id)) return;
    if (!window.confirm(`Remove ${name}? This cannot be undone.`)) return;
    setRemoving((current) => new Set(current).add(id));
    try {
      await remove(id);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Remove failed.", "error");
    } finally {
      setRemoving((current) => {
        const next = new Set(current);
        next.delete(id);
        return next;
      });
    }
  }

  const storeState = state?.store.state ?? "unknown";

  if (!allowed) {
    return (
      <section className="page">
        <ForbiddenState message="Viewing connections requires the connection.read scope." />
      </section>
    );
  }

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <h2>Connection profiles</h2>
          <p>
            {entries.length} accessible · store {storeState} ·{" "}
            {state?.daemon.ok ? "daemon online" : "daemon offline"}
          </p>
        </div>
        {canCreate ? (
          <Link className="button primary" to="/connections/new">
            New connection
          </Link>
        ) : (
          <span className="muted small">
            Creating connections requires the connection.manage capability.
          </span>
        )}
      </div>

      <div className="toolbar">
        <label className="search">
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <circle cx="11" cy="11" r="6" />
            <path d="m16 16 4 4" />
          </svg>
          <input
            value={filter}
            onChange={(event) => setFilter(event.target.value)}
            placeholder="Search name, endpoint, database, host, or user"
            aria-label="Filter connections"
          />
        </label>
        <div className="segmented" role="group" aria-label="Connection transport">
          {(["all", "direct", "ssm"] as View[]).map((item) => (
            <button
              key={item}
              type="button"
              className={view === item ? "active" : ""}
              onClick={() => setView(item)}
            >
              {item === "all" ? "All" : item === "direct" ? "Direct" : "SSM"}
            </button>
          ))}
        </div>
        <label className="select-label">
          Sort
          <select value={sort} onChange={(event) => setSort(event.target.value)}>
            <option value="name">Name</option>
            <option value="database">Database</option>
            <option value="tls">TLS mode</option>
          </select>
        </label>
      </div>

      {entries.length === 0 ? (
        <div className="empty-state empty-state-branded">
          <BrandArtwork />
          <h3>No connections available</h3>
          <p>
            {canCreate
              ? "Add your first PostgreSQL or OpenSearch connection. Querion validates it through the daemon before saving."
              : "You do not have access to any connections yet. Ask an administrator to grant read, write, or full access."}
          </p>
          {canCreate ? (
            <Link className="button primary" to="/connections/new">
              Create a connection
            </Link>
          ) : null}
        </div>
      ) : visible.length === 0 ? (
        <div className="empty-state">
          <h3>No matches</h3>
          <p>Try another search or transport filter.</p>
        </div>
      ) : (
        <div className="card-grid">
          {visible.map((entry) => (
            <ConnectionCard
              key={entry.profile.id}
              entry={entry}
              testing={testing.has(entry.profile.id ?? "")}
              removing={removing.has(entry.profile.id ?? "")}
              canManage={canEditConnection(entry.profile.id ?? "")}
              onTest={() => void onTest(entry.profile.id!)}
              onDelete={() => void onDelete(entry.profile.id!, entry.profile.name)}
            />
          ))}
          {removing.size > 0 ? <p className="sr-only">Removing connection…</p> : null}
        </div>
      )}
    </section>
  );
}
