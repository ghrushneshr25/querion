import { useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import {
  applyFiltersToParams,
  filtersFromParams,
  withCursorParam,
} from "../activityParams";
import { listExecutions } from "../api";
import ActivityFilters, {
  defaultActivityRange,
} from "../components/activity/ActivityFilters";
import {
  ExecutionsTable,
  Pagination,
} from "../components/activity/ActivityTables";
import {
  ErrorBanner,
  ForbiddenState,
  LoadingCard,
} from "../components/States";
import { useAsyncData } from "../hooks";
import type { ActivityFilters as ActivityFilterValues } from "../types";

export default function QueryHistoryPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const [cursorStack, setCursorStack] = useState<string[]>([]);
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
  }, [filtersKey]);

  const query = useAsyncData(
    () => listExecutions({ ...filters, cursor, limit: 50 }),
    [filtersKey, cursor],
  );

  function handleApply(nextFilters: ActivityFilterValues) {
    setCursorStack([]);
    setSearchParams(applyFiltersToParams(searchParams, nextFilters));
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

  if (query.errorStatus === 403 && !query.data) {
    return (
      <section className="page">
        <ForbiddenState message="Query History requires the activity.read scope." />
      </section>
    );
  }

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <h2>Query History</h2>
          <p>
            Focused view of query executions. Fingerprints group identical query
            shapes; raw SQL text is shown in execution detail only when your role has
            the activity.query_text.read scope.
          </p>
        </div>
        <div className="row-actions">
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

      <ActivityFilters
        value={filters}
        onApply={handleApply}
        loading={query.loading}
      />

      {query.error && query.errorStatus !== 403 ? (
        <ErrorBanner
          title="Could not load query history."
          message={query.error}
          onRetry={query.reload}
        />
      ) : null}

      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Query executions</h3>
            <p className="panel-sub">
              Filter by time range, connection, principal, status, request/execution
              ID or query fingerprint.
            </p>
          </div>
          <span className="muted small">
            {query.data ? `${query.data.items.length} on this page` : ""}
          </span>
        </div>
        {query.loading && !query.data ? (
          <LoadingCard label="Loading query history…" />
        ) : query.data ? (
          <>
            <ExecutionsTable items={query.data.items} />
            <Pagination
              hasPrevious={cursorStack.length > 0}
              hasNext={Boolean(query.data.next_cursor)}
              onPrevious={handlePrevious}
              onNext={() => {
                if (query.data?.next_cursor) handleNext(query.data.next_cursor);
              }}
              loading={query.loading}
            />
          </>
        ) : !query.error ? (
          <LoadingCard label="Loading query history…" />
        ) : null}
      </section>
    </section>
  );
}
