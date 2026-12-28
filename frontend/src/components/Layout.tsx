import { useEffect, useState } from "react";
import { Link, NavLink, Outlet, useLocation, useNavigate } from "react-router-dom";
import { useAuth } from "../auth/AuthContext";
import { useApp } from "../context";
import { roleLabel } from "../format";
import ThemeToggle from "./ThemeToggle";
import { APP_VERSION } from "../version";

function Icon({ name }: { name: string }) {
  const paths: Record<string, string> = {
    overview: "M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z",
    connections: "M5 6h9a5 5 0 0 1 0 10H9l6 4M5 6v12",
    activity: "M3 12h4l2.5-6 4 12 2.5-6H21",
    history: "M4 6h16M4 12h10M4 18h7M17 14l3 3-3 3",
    roles:
      "M12 3 5 6v5c0 4.4 2.9 8.4 7 10 4.1-1.6 7-5.6 7-10V6l-7-3ZM9.5 12.2l1.8 1.8 3.5-3.8",
    access:
      "M16 19v-1.5a4 4 0 0 0-4-4H7a4 4 0 0 0-4 4V19M9.5 9.5a3 3 0 1 0 0-6 3 3 0 0 0 0 6ZM17 8a3 3 0 0 1 0 6M21 19v-1.5a4 4 0 0 0-3-3.8",
    settings: "M4 7h10M18 7h2M4 17h2M10 17h10M14 5v4M8 15v4",
    aws: "M15.5 8.5a3.5 3.5 0 1 1-3.3 4.7H9.5l-1 1h1.5v1.5H8v1.5H5.5l-2-2v-1.5l4-4h4.7a3.5 3.5 0 0 1 3.3-1.2Z",
    logout: "M15 12H4m0 0 3-3m-3 3 3 3M10 4h7a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-7",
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

function titleFor(pathname: string): string {
  const exact: Record<string, string> = {
    "/": "Overview",
    "/connections": "Connections",
    "/connections/new": "New connection",
    "/aws-profiles": "AWS Profiles",
    "/activity": "Activity Explorer",
    "/query-history": "Query History",
    "/roles": "Roles & Scopes",
    "/account": "MCP Credentials",
    "/access-control": "Access Control",
    "/settings": "Settings",
    "/status": "Runtime status",
  };
  if (exact[pathname]) return exact[pathname];
  if (/^\/connections\/[^/]+\/edit$/.test(pathname)) return "Edit connection";
  if (/^\/connections\/[^/]+$/.test(pathname)) return "Connection";
  if (/^\/activity\/requests\/[^/]+$/.test(pathname)) return "Request detail";
  if (/^\/activity\/executions\/[^/]+$/.test(pathname)) return "Execution detail";
  return "Not found";
}

function initials(label: string): string {
  const parts = label.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return "Q";
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
  return `${parts[0][0]}${parts[parts.length - 1][0]}`.toUpperCase();
}

export default function Layout() {
  const {
    state,
    entries,
    loading,
    error,
    pending,
    toast,
    dismissToast,
    apply,
    notify,
  } = useApp();
  const { session, can, logout, isPersonal } = useAuth();
  const location = useLocation();
  const navigate = useNavigate();
  const [applying, setApplying] = useState(false);
  const [loggingOut, setLoggingOut] = useState(false);

  const title = titleFor(location.pathname);
  useEffect(() => {
    document.title = `${title} · Querion`;
  }, [title]);

  const daemon = state?.daemon;
  const store = state?.store;

  const actor = session?.actor;
  const displayName =
    actor?.display_name || actor?.username || actor?.email || "Signed in";
  const roles = session?.roles ?? actor?.roles ?? [];
  const canManageConnections = can("connection.manage");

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

  async function onLogout() {
    setLoggingOut(true);
    try {
      await logout();
      navigate("/login", { replace: true });
    } finally {
      setLoggingOut(false);
    }
  }

  const navClass = ({ isActive }: { isActive: boolean }) =>
    `nav-item${isActive ? " active" : ""}`;

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <Link className="brand" to="/" aria-label="Querion overview">
          <img src="/logo-full.png" alt="" className="brand-logo brand-logo-dark" />
          <img src="/logo-light.png" alt="" className="brand-logo brand-logo-light" />
        </Link>

        <nav className="nav" aria-label="Main navigation">
          <NavLink to="/" end className={navClass}>
            <Icon name="overview" />
            <span>Overview</span>
          </NavLink>
          <NavLink to="/connections" className={navClass}>
            <Icon name="connections" />
            <span>Connections</span>
            <span className="nav-count">{entries.length}</span>
          </NavLink>
          {isPersonal ? (
            <NavLink to="/aws-profiles" className={navClass}>
              <Icon name="aws" />
              <span>AWS Profiles</span>
            </NavLink>
          ) : null}
          {!isPersonal ? (
            <>
              <NavLink to="/activity" className={navClass}>
                <Icon name="activity" />
                <span>Activity</span>
              </NavLink>
              <NavLink to="/query-history" className={navClass}>
                <Icon name="history" />
                <span>Query History</span>
              </NavLink>
              <NavLink to="/roles" className={navClass}>
                <Icon name="roles" />
                <span>Roles &amp; Scopes</span>
              </NavLink>
              <NavLink to="/access-control" className={navClass}>
                <Icon name="access" />
                <span>Access Control</span>
              </NavLink>
            </>
          ) : null}
          {!isPersonal ? (
            <NavLink to="/account" className={navClass}>
              <Icon name="access" />
              <span>MCP Credentials</span>
            </NavLink>
          ) : null}
          <NavLink to="/settings" className={navClass}>
            <Icon name="settings" />
            <span>Settings</span>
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
          <div className="user-panel">
            <span className="user-avatar" aria-hidden="true">
              {initials(displayName)}
            </span>
            <div className="user-meta">
              <strong title={displayName}>{displayName}</strong>
              <span title={roles.join(", ")}>
                {roles.length ? roles.map(roleLabel).join(" · ") : "No roles"}
              </span>
            </div>
          </div>
          <button
            className="button small sidebar-logout"
            type="button"
            disabled={loggingOut}
            onClick={() => void onLogout()}
          >
            <Icon name="logout" />
            {loggingOut ? "Signing out…" : "Logout"}
          </button>
        </div>
      </aside>

      <div className="main">
        <header className="topbar">
          <div>
            <p className="eyebrow">Web dashboard</p>
            <h1>{title}</h1>
          </div>
          <div className="topbar-actions">
            {canManageConnections ? (
              <button
                className={`button${pending ? " primary" : ""}`}
                type="button"
                disabled={!pending || applying}
                onClick={() => void onApply()}
              >
                {applying ? "Applying…" : pending ? "Apply changes" : "Up to date"}
              </button>
            ) : null}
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
              Loading workspace…
            </div>
          ) : (
            <Outlet />
          )}
        </main>

        <footer className="footer">
          <span>Querion web dashboard</span>
          <span>Same-origin API · authenticated session · {`v${APP_VERSION}`}</span>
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
