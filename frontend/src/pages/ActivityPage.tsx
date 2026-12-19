import { useEffect, useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import {
  applyFiltersToParams,
  filtersFromParams,
  withCursorParam,
} from "../activityParams";
import {
  getOverview,
  getSettings,
  listAudit,
  listExecutions,
  listRequests,
} from "../api";
import ActivityFilters, {
  defaultActivityRange,
} from "../components/activity/ActivityFilters";
import {
  AuditTable,
  ExecutionsTable,
  Pagination,
  RequestsTable,
  UnifiedActivityTable,
} from "../components/activity/ActivityTables";
import {
  ErrorBanner,
  ForbiddenState,
  LoadingCard,
} from "../components/States";
import Tabs, { type TabItem } from "../components/Tabs";
import { useAsyncData } from "../hooks";
import type {
  ActivityFilters as ActivityFilterValues,
  AuditEvent,
  ExecutionRecord,
  ListResponse,
  RequestRecord,
  UnifiedActivity,
} from "../types";

type ViewId = "recent" | "requests" | "query-history" | "denied" | "slow";

const VIEWS: TabItem[] = [
  { id: "recent", label: "Recent activity" },
  { id: "requests", label: "Requests" },
  { id: "query-history", label: "Query history" },
  { id: "denied", label: "Denied & security" },
  { id: "slow", label: "Slow queries" },
];

type ViewData =
  | { view: "recent"; recent: UnifiedActivity[] }
  | { view: "requests"; page: ListResponse<RequestRecord> }
  | {
      view: "query-history" | "slow";
      page: ListResponse<ExecutionRecord>;
      threshold?: number;
    }
  | { view: "denied"; page: ListResponse<AuditEvent> };

function isView(value: string | null): value is ViewId {
  return (
    value === "recent" ||
    value === "requests" ||
    value === "query-history" ||
    value === "denied" ||
    value === "slow"
  );
}

export default function ActivityPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const [cursorStack, setCursorStack] = useState<string[]>([]);

  const viewParam = searchParams.get("view");
  const activeView: ViewId = isView(viewParam) ? viewParam : "recent";
  const cursor = searchParams.get("cursor") ?? undefined;

  useEffect(() => {
    if (!searchParams.has("from") && !searchParams.has("to")) {
      const range = defaultActivityRange();
      const next = new URLSearchParams(searchParams);
      next.set("from", range.from);
      next.set("to", range.to);
      setSearchParams(next, { replace: true });
    }
  }, [searchParams, setSearchParams]);

  const filters = useMemo<ActivityFilterValues>(() => {
    const parsed = filtersFromParams(searchParams);
    if (!parsed.from && !parsed.to) {
      const range = defaultActivityRange();
      parsed.from = range.from;
      parsed.to = range.to;
    }
    return parsed;
  }, [searchParams]);
  const filtersKey = useMemo(() => JSON.stringify(filters), [filters]);

  useEffect(() => {
    setCursorStack([]);
  }, [filtersKey, activeView]);

  const query = useAsyncData<ViewData>(async () => {
    switch (activeView) {
      case "recent": {
        const overview = await getOverview({ from: filters.from, to: filters.to });
        return { view: "recent", recent: overview.recent_activity };
      }
      case "requests": {
        const page = await listRequests({ ...filters, cursor, limit: 50 });
        return { view: "requests", page };
      }
      case "query-history": {
        const page = await listExecutions({ ...filters, cursor, limit: 50 });
        return { view: "query-history", page };
      }
      case "slow": {
        const [page, settings] = await Promise.all([
          listExecutions({ ...filters, cursor, limit: 100 }),
          getSettings().catch(() => null),
        ]);
        const threshold = settings?.slow_query_threshold_ms ?? 1000;
        return {
          view: "slow",
          threshold,
          page: {
            ...page,
            items: page.items.filter(
              (item) => (item.duration_ms ?? 0) >= threshold,
            ),
          },
        };
      }
      case "denied": {
        const effectiveFilters = {
          ...filters,
          status: filters.status || "denied",
          cursor,
          limit: 50,
        };
        const page = await listAudit(effectiveFilters);
        return { view: "denied", page };
      }
    }
  }, [activeView, filtersKey, cursor]);

  if (query.errorStatus === 403 && !query.data) {
    return (
      <section className="page">
        <ForbiddenState message="Activity Explorer requires the activity.read scope." />
      </section>
    );
  }

  const currentData = query.data && query.data.view === activeView ? query.data : null;

  function setView(nextView: string) {
    if (!isView(nextView)) return;
    const next = new URLSearchParams(searchParams);
    if (nextView === "recent") next.delete("view");
    else next.set("view", nextView);
    next.delete("cursor");
    setCursorStack([]);
    setSearchParams(next);
  }

  function handleApply(nextFilters: ActivityFilterValues) {
    const next = applyFiltersToParams(searchParams, nextFilters);
    if (activeView === "recent") next.delete("view");
    else next.set("view", activeView);
    setCursorStack([]);
    setSearchParams(next);
  }

  function handleNext(nextCursor: string) {
    setCursorStack((stack) => [...stack, cursor ?? ""]);
    setSearchParams(withCursorParam(searchParams, nextCursor));
  }

  function handlePrevious() {
    if (cursorStack.length === 0) return;
    const previous = cursorStack[cursorStack.length - 1];
    setCursorStack((stack) => stack.slice(0, -1));
    setSearchParams(withCursorParam(searchParams, previous || undefined));
  }

  const pageData =
    currentData && currentData.view !== "recent" ? currentData.page : null;
  const showPagination = activeView !== "recent" && pageData !== null;
  const loadingCurrent = query.loading || !currentData;
  const queryHistoryParams = applyFiltersToParams(new URLSearchParams(), filters);

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <h2>Activity Explorer</h2>
          <p>
            Requests, query executions and audit events visible to your role.
            Visibility is filtered by connection access.
          </p>
        </div>
        <div className="row-actions">
          {activeView === "query-history" || activeView === "slow" ? (
            <Link
              className="button small"
              to={`/query-history${
                queryHistoryParams.toString() ? `?${queryHistoryParams.toString()}` : ""
              }`}
            >
              Open Query History
            </Link>
          ) : null}
          <button
            className="button small"
            type="button"
            disabled={query.loading}
            onClick={query.reload}
          >
            Refresh
          </button>
        </div>
      </div>

      <Tabs
        items={VIEWS}
        active={activeView}
        onChange={setView}
        label="Activity views"
      />

      <ActivityFilters
        value={filters}
        onApply={handleApply}
        loading={query.loading}
        timeOnly={activeView === "recent"}
      />

      {query.error && query.errorStatus !== 403 ? (
        <ErrorBanner
          title="Could not load activity."
          message={query.error}
          onRetry={query.reload}
        />
      ) : null}

      {query.errorStatus === 403 && query.data ? (
        <ForbiddenState message="Activity Explorer requires the activity.read scope." />
      ) : loadingCurrent && !query.error ? (
        <LoadingCard label="Loading activity…" />
      ) : currentData ? (
        <section className="panel">
          {activeView === "recent" && currentData.view === "recent" ? (
            <>
              <div className="panel-head">
                <div>
                  <h3>Recent activity</h3>
                  <p className="panel-sub">
                    Latest requests, query executions and audit events in the time
                    range.
                  </p>
                </div>
                <span className="muted small">
                  {currentData.recent.length} events
                </span>
              </div>
              <UnifiedActivityTable items={currentData.recent} />
            </>
          ) : null}

          {activeView === "requests" && currentData.view === "requests" ? (
            <>
              <div className="panel-head">
                <div>
                  <h3>Requests</h3>
                  <p className="panel-sub">
                    One row per tracked API, MCP or control request. Select a request
                    ID for linked query executions.
                  </p>
                </div>
                <span className="muted small">
                  {currentData.page.items.length} on this page
                </span>
              </div>
              <RequestsTable items={currentData.page.items} />
            </>
          ) : null}

          {(activeView === "query-history" || activeView === "slow") &&
          currentData.view === activeView ? (
            <>
              <div className="panel-head">
                <div>
                  <h3>
                    {activeView === "slow" ? "Slow queries" : "Query history"}
                  </h3>
                  <p className="panel-sub">
                    {activeView === "slow"
                      ? `Executions at or above ${currentData.threshold ?? 1000} ms from the latest page (client-filtered).`
                      : "Query executions with fingerprints. Raw query text is available in execution detail when your role permits activity.query_text.read."}
                  </p>
                </div>
                <span className="muted small">
                  {currentData.page.items.length} on this page
                </span>
              </div>
              <ExecutionsTable items={currentData.page.items} />
            </>
          ) : null}

          {activeView === "denied" && currentData.view === "denied" ? (
            <>
              <div className="panel-head">
                <div>
                  <h3>Denied & security events</h3>
                  <p className="panel-sub">
                    Audit events. The status filter defaults to denied; change it to
                    inspect all security events.
                  </p>
                </div>
                <span className="muted small">
                  {currentData.page.items.length} on this page
                </span>
              </div>
              <AuditTable items={currentData.page.items} />
            </>
          ) : null}

          {showPagination && pageData ? (
            <Pagination
              hasPrevious={cursorStack.length > 0}
              hasNext={Boolean(pageData.next_cursor)}
              onPrevious={handlePrevious}
              onNext={() => {
                if (pageData.next_cursor) handleNext(pageData.next_cursor);
              }}
              loading={query.loading}
            />
          ) : null}
        </section>
      ) : null}
    </section>
  );
}
