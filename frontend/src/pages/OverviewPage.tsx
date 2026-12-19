import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { errorMessage, getOverview } from "../api";
import { useAuth } from "../auth/AuthContext";
import { UnifiedActivityTable } from "../components/activity/ActivityTables";
import { ErrorBanner, ForbiddenState, LoadingCard } from "../components/States";
import {
  formatDuration,
  formatNumber,
} from "../format";
import type { OverviewResponse } from "../types";

const RANGES = [
  { id: "1h", label: "Last hour", ms: 60 * 60 * 1000 },
  { id: "24h", label: "Last 24 hours", ms: 24 * 60 * 60 * 1000 },
  { id: "7d", label: "Last 7 days", ms: 7 * 24 * 60 * 60 * 1000 },
  { id: "30d", label: "Last 30 days", ms: 30 * 24 * 60 * 60 * 1000 },
] as const;

type RangeId = (typeof RANGES)[number]["id"];

export default function OverviewPage() {
  const { can } = useAuth();
  const allowed = can("activity.read");
  const [range, setRange] = useState<RangeId>("24h");
  const [data, setData] = useState<OverviewResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [tick, setTick] = useState(0);

  useEffect(() => {
    if (!allowed) return;
    let active = true;
    const rangeMs = RANGES.find((item) => item.id === range)?.ms ?? 86400000;
    const run = async (initial: boolean) => {
      const now = new Date();
      const from = new Date(now.getTime() - rangeMs).toISOString();
      const to = now.toISOString();
      if (initial) setLoading(true);
      try {
        const next = await getOverview({ from, to });
        if (!active) return;
        setData(next);
        setError("");
      } catch (err) {
        if (!active) return;
        setError(errorMessage(err, "Could not load the overview."));
      } finally {
        if (active && initial) setLoading(false);
      }
    };
    void run(true);
    const poll = window.setInterval(() => void run(false), 20000);
    return () => {
      active = false;
      window.clearInterval(poll);
    };
  }, [allowed, range, tick]);

  if (!allowed) {
    return (
      <section className="page">
        <ForbiddenState message="Your role does not include the activity.read capability, so the overview is unavailable." />
      </section>
    );
  }

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <h2>Overview</h2>
          <p>Platform activity summary for the selected time range · refreshes every 20 seconds.</p>
        </div>
        <div className="row-actions">
          <div className="segmented" role="group" aria-label="Overview time range">
            {RANGES.map((item) => (
              <button
                key={item.id}
                type="button"
                className={range === item.id ? "active" : ""}
                onClick={() => setRange(item.id)}
              >
                {item.label.replace("Last ", "")}
              </button>
            ))}
          </div>
          <button
            className="button small"
            type="button"
            onClick={() => setTick((value) => value + 1)}
          >
            Refresh
          </button>
        </div>
      </div>

      {error ? (
        <ErrorBanner
          title="Could not refresh overview."
          message={error}
          onRetry={() => setTick((value) => value + 1)}
        />
      ) : null}

      {loading && !data ? (
        <LoadingCard label="Loading overview…" />
      ) : data ? (
        <>
          <div className="metric-grid">
            <article className="metric-card">
              <span className="metric-label">Connections</span>
              <strong className="metric-value">{formatNumber(data.connections.total)}</strong>
              <div className="metric-meta">
                <span>
                  <i className="dot ok" aria-hidden="true" /> {formatNumber(data.connections.healthy)} healthy
                </span>
                <span>
                  <i className="dot danger" aria-hidden="true" /> {formatNumber(data.connections.unhealthy)} unhealthy
                </span>
                <span>
                  <i className="dot muted" aria-hidden="true" /> {formatNumber(data.connections.unknown)} unknown
                </span>
              </div>
            </article>

            <article className="metric-card">
              <span className="metric-label">Requests</span>
              <strong className="metric-value">{formatNumber(data.requests.total)}</strong>
              <div className="metric-meta">
                <span>{formatNumber(data.requests.failed)} failed</span>
                <span>{formatNumber(data.requests.denied)} denied</span>
                <span>Avg {formatDuration(data.requests.avg_duration_ms)}</span>
                <span>p95 {formatDuration(data.requests.p95_duration_ms)}</span>
              </div>
            </article>

            <article className="metric-card">
              <span className="metric-label">Query executions</span>
              <strong className="metric-value">{formatNumber(data.executions.total)}</strong>
              <div className="metric-meta">
                <span>{formatNumber(data.executions.failed)} failed</span>
                <span>{formatNumber(data.executions.denied)} denied</span>
                <span>{formatNumber(data.executions.slow)} slow</span>
                <span>Avg {formatDuration(data.executions.avg_duration_ms)}</span>
              </div>
            </article>

            <article className="metric-card">
              <span className="metric-label">Active users</span>
              <strong className="metric-value">{formatNumber(data.active_users)}</strong>
              <div className="metric-meta">
                <span>Distinct users in range</span>
              </div>
            </article>

            <article className="metric-card">
              <span className="metric-label">Active service accounts</span>
              <strong className="metric-value">
                {formatNumber(data.active_service_accounts)}
              </strong>
              <div className="metric-meta">
                <span>Distinct service accounts in range</span>
              </div>
            </article>
          </div>

          <section className="panel">
            <div className="panel-head">
              <div>
                <h3>Recent activity</h3>
                <p className="panel-sub">
                  Latest requests, query executions and audit events visible to your role.
                </p>
              </div>
              <div className="row-actions">
                <Link className="button small" to="/activity">
                  Activity Explorer
                </Link>
                <Link className="button small" to="/query-history">
                  Query History
                </Link>
              </div>
            </div>
            <UnifiedActivityTable items={data.recent_activity.slice(0, 15)} />
          </section>
        </>
      ) : (
        <div className="empty-state">
          <h3>No overview data</h3>
          <p>No activity has been recorded for this time range yet.</p>
        </div>
      )}
    </section>
  );
}
