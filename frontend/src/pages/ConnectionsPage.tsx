import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import ConnectionCard from "../components/ConnectionCard";
import BrandArtwork from "../components/BrandArtwork";
import { useApp } from "../context";

type View = "all" | "direct" | "ssm";

export default function ConnectionsPage() {
  const { entries, testSaved, remove, notify, state } = useApp();
  const [filter, setFilter] = useState("");
  const [view, setView] = useState<View>("all");
  const [sort, setSort] = useState("name");
  const [testing, setTesting] = useState<string | null>(null);
  const [removing, setRemoving] = useState<string | null>(null);

  const visible = useMemo(() => {
    const needle = filter.trim().toLowerCase();
    return entries
      .filter((entry) => {
        const tunnel = Boolean(entry.profile.aws?.ssm_tunnel);
        if (view === "ssm" && !tunnel) return false;
        if (view === "direct" && tunnel) return false;
        if (!needle) return true;
        const p = entry.profile;
        return [p.name, p.connection.database, p.connection.host, p.connection.user, p.id]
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
    setTesting(id);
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
      setTesting(null);
    }
  }

  async function onDelete(id: string, name: string) {
    if (!window.confirm(`Remove ${name}? This cannot be undone.`)) return;
    setRemoving(id);
    try {
      await remove(id);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Remove failed.", "error");
    } finally {
      setRemoving(null);
    }
  }

  const storeState = state?.store.state ?? "unknown";
  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <h2>Connection profiles</h2>
          <p>
            {entries.length} configured · store {storeState} ·{" "}
            {state?.daemon.ok ? "daemon online" : "daemon offline"}
          </p>
        </div>
        <Link className="button primary" to="/connections/new">
          New connection
        </Link>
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
            placeholder="Search name, database, host, or user"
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
          <h3>No connections yet</h3>
          <p>
            Add your first PostgreSQL profile. Querion validates it through the
            daemon before saving.
          </p>
          <Link className="button primary" to="/connections/new">
            Create a connection
          </Link>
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
              testing={testing === entry.profile.id}
              onTest={() => void onTest(entry.profile.id!)}
              onDelete={() => void onDelete(entry.profile.id!, entry.profile.name)}
            />
          ))}
          {removing ? <p className="sr-only">Removing connection…</p> : null}
        </div>
      )}
    </section>
  );
}
