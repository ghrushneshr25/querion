import { useEffect, useState } from "react";
import { Link, NavLink, Outlet, useLocation } from "react-router-dom";
import { useApp } from "../context";

function Icon({ name }: { name: string }) {
  const paths: Record<string, string> = {
    connections:
      "M5 6h9a5 5 0 0 1 0 10H9l6 4M5 6v12",
    plus: "M12 5v14M5 12h14",
    status:
      "M12 4a8 8 0 1 0 8 8M12 8v4l3 2",
    sun: "M12 4V2M12 22v-2M4 12H2M22 12h-2M5.6 5.6 4.2 4.2M19.8 19.8l-1.4-1.4M5.6 18.4l-1.4 1.4M19.8 4.2l-1.4 1.4M16 12a4 4 0 1 1-8 0 4 4 0 0 1 8 0Z",
    moon: "M20 15.2A8 8 0 0 1 8.8 4 8 8 0 1 0 20 15.2Z",
    refresh:
      "M20 7v5h-5M4 17v-5h5M6.1 8.2A7 7 0 0 1 18.5 7M17.9 15.8A7 7 0 0 1 5.5 17",
  };
  return (
    <svg className="icon" viewBox="0 0 24 24" aria-hidden="true">
      <path
        d={paths[name] ?? paths.connections}
        fill="none"
        stroke="currentColor"
        strokeWidth="1.7"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

function ThemeToggle() {
  const [theme, setTheme] = useState(
    document.documentElement.dataset.theme === "light" ? "light" : "dark",
  );
  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    window.localStorage.setItem("querion-theme", theme);
  }, [theme]);
  return (
    <button
      className="icon-button"
      type="button"
      aria-label={`Switch to ${theme === "dark" ? "light" : "dark"} theme`}
      title={`Switch to ${theme === "dark" ? "light" : "dark"} theme`}
      onClick={() => setTheme(theme === "dark" ? "light" : "dark")}
    >
      <Icon name={theme === "dark" ? "sun" : "moon"} />
    </button>
  );
}

const titles: Record<string, string> = {
  "/": "Connections",
  "/status": "Runtime status",
};

export default function Layout() {
  const { state, entries, loading, error, pending, toast, dismissToast, apply, notify } =
    useApp();
  const location = useLocation();
  const [applying, setApplying] = useState(false);

  const title =
    titles[location.pathname] ??
    (location.pathname === "/connections/new"
      ? "New connection"
      : location.pathname.endsWith("/edit")
        ? "Edit connection"
        : location.pathname.startsWith("/connections/")
          ? "Connection"
          : "Not found");

  useEffect(() => {
    document.title = `${title} · Querion`;
  }, [title]);

  const daemon = state?.daemon;
  const store = state?.store;

  async function onApply() {
    setApplying(true);
    try {
      await apply();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Apply failed.", "error");
    } finally {
      setApplying(false);
    }
  }

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <Link className="brand" to="/" aria-label="Querion connections">
          <img
            src="/logo-full.png"
            alt=""
            className="brand-logo brand-logo-dark"
          />
          <img
            src="/logo-light.png"
            alt=""
            className="brand-logo brand-logo-light"
          />
        </Link>

        <nav className="nav" aria-label="Main navigation">
          <NavLink
            to="/"
            end
            className={({ isActive }) =>
              `nav-item${isActive ? " active" : ""}`
            }
          >
            <Icon name="connections" />
            <span>Connections</span>
            <span className="nav-count">{entries.length}</span>
          </NavLink>
          <NavLink
            to="/connections/new"
            className={({ isActive }) =>
              `nav-item${isActive ? " active" : ""}`
            }
          >
            <Icon name="plus" />
            <span>New connection</span>
          </NavLink>
          <NavLink
            to="/status"
            className={({ isActive }) =>
              `nav-item${isActive ? " active" : ""}`
            }
          >
            <Icon name="status" />
            <span>Runtime status</span>
          </NavLink>
        </nav>

        <div className="sidebar-footer">
          <div className="health-row">
            <span
              className={`status-dot ${daemon?.ok ? "ok" : "warn"}`}
              aria-hidden="true"
            />
            <span>{daemon?.ok ? "Daemon online" : "Daemon offline"}</span>
          </div>
          <div className="health-row muted">
            <span>Store</span>
            <span>{store?.state ?? "unknown"}</span>
          </div>
          <div className="health-row muted">
            <span>Generation</span>
            <span>{daemon?.ok ? daemon.generation : "—"}</span>
          </div>
        </div>
      </aside>

      <div className="main">
        <header className="topbar">
          <div>
            <p className="eyebrow">Web dashboard</p>
            <h1>{title}</h1>
          </div>
          <div className="topbar-actions">
            <button
              className={`button${pending ? " primary" : ""}`}
              type="button"
              disabled={!pending || applying}
              onClick={() => void onApply()}
            >
              {applying ? "Applying…" : pending ? "Apply changes" : "Up to date"}
            </button>
            <ThemeToggle />
          </div>
        </header>

        {error ? (
          <div className="banner error" role="alert">
            <strong>Could not refresh the dashboard.</strong>
            <span>{error}</span>
          </div>
        ) : null}
        {store?.error ? (
          <div className="banner error" role="alert">
            <strong>Store is unavailable.</strong>
            <span>{store.error}</span>
          </div>
        ) : null}
        {daemon && !daemon.ok && daemon.error ? (
          <div className="banner warn" role="status">
            <strong>Daemon unavailable.</strong>
            <span>{daemon.error}</span>
          </div>
        ) : null}

        <main className="content">
          {loading && !state ? (
            <div className="loading-card">
              <span className="spinner" aria-hidden="true" />
              Loading connections…
            </div>
          ) : (
            <Outlet />
          )}
        </main>

        <footer className="footer">
          <span>Querion web dashboard</span>
          <span>Same-origin API · session protected</span>
        </footer>
      </div>

      {toast ? (
        <div className={`toast ${toast.kind}`} role="status">
          <span>{toast.message}</span>
          <button
            className="toast-close"
            type="button"
            aria-label="Dismiss notification"
            onClick={dismissToast}
          >
            ×
          </button>
        </div>
      ) : null}
    </div>
  );
}
