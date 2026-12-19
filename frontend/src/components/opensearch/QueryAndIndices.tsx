import { useCallback, useState } from "react";
import { formatNumber } from "../../format";
import {
  ActionBar,
  asArray,
  asRecord,
  asString,
  parseJsonBody,
  prettyJson,
  ReadOnlyNotice,
  ResultBlock,
  TextAreaField,
  TextInput,
  useOpenSearchRunner,
} from "./shared";

const DEFAULT_QUERY = `{
  "query": {
    "match_all": {}
  }
}`;

interface ConnectionPanelProps {
  connectionId: string;
  allowWrites: boolean;
}

function searchTotal(body: unknown): string {
  const root = asRecord(body);
  const hits = asRecord(root?.hits);
  const total = hits?.total;
  if (typeof total === "number") return formatNumber(total);
  const totalObj = asRecord(total);
  if (totalObj) return formatNumber(Number(totalObj.value));
  if (Array.isArray(hits?.hits)) return formatNumber(hits.hits.length);
  return "—";
}

function searchHits(body: unknown): Array<Record<string, unknown>> {
  const root = asRecord(body);
  const hits = asRecord(root?.hits);
  const list = asArray(hits?.hits);
  return list
    .map((item) => asRecord(item))
    .filter((item): item is Record<string, unknown> => Boolean(item));
}

export function QueryPanel({
  connectionId,
  canSearch,
}: ConnectionPanelProps & { canSearch: boolean }) {
  const runner = useOpenSearchRunner(connectionId);
  const [index, setIndex] = useState("");
  const [queryText, setQueryText] = useState(DEFAULT_QUERY);
  const [size, setSize] = useState("10");

  async function runSearch(operation: "search.execute" | "search.count" | "search.validate") {
    if (!canSearch) {
      runner.setError("Your role does not include opensearch.search.execute.");
      return;
    }
    const parsed = parseJsonBody(queryText);
    if (parsed.error) {
      runner.setError(parsed.error);
      return;
    }
    let body = parsed.value ?? {};
    if (operation === "search.execute" && size.trim() !== "") {
      const sizeNumber = Number(size);
      if (!Number.isFinite(sizeNumber) || sizeNumber < 0) {
        runner.setError("Size must be a non-negative number.");
        return;
      }
      const obj = asRecord(body);
      body = { ...(obj ?? {}), size: sizeNumber };
    }
    const params: Record<string, string> = {};
    if (index.trim()) params.index = index.trim();
    await runner.run(operation, { params, body });
  }

  const hits = runner.result?.operation === "search.execute" ? searchHits(runner.result.body) : [];
  const currentIndex =
    runner.result?.operation === "search.execute" ? index.trim() || "*" : "";

  return (
    <div className="detail-stack">
      {!canSearch ? (
        <div className="form-message info">
          Query execution requires the opensearch.search.execute capability.
        </div>
      ) : null}
      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Query DSL</h3>
            <p className="panel-sub">
              POST-based search operations are classified as READ and remain
              available on read-only connections.
            </p>
          </div>
        </div>
        <div className="form-grid">
          <TextInput
            label="Index, alias, or pattern"
            value={index}
            onChange={setIndex}
            placeholder="logs-* (leave empty for all indexes)"
          />
          <TextInput
            label="Result size"
            type="number"
            value={size}
            onChange={setSize}
            placeholder="10"
          />
        </div>
        <div style={{ marginTop: 14 }}>
          <TextAreaField
            label="Query DSL JSON"
            value={queryText}
            onChange={setQueryText}
            rows={12}
            placeholder={DEFAULT_QUERY}
          />
        </div>
        <ActionBar>
          <button
            className="button primary"
            type="button"
            disabled={Boolean(runner.busy) || !canSearch}
            onClick={() => void runSearch("search.execute")}
          >
            {runner.busy === "search.execute" ? "Searching…" : "Execute search"}
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canSearch}
            onClick={() => void runSearch("search.count")}
          >
            {runner.busy === "search.count" ? "Counting…" : "Count"}
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canSearch}
            onClick={() => void runSearch("search.validate")}
          >
            {runner.busy === "search.validate" ? "Validating…" : "Validate query"}
          </button>
          <button className="button" type="button" onClick={runner.clear}>
            Clear result
          </button>
        </ActionBar>
      </section>

      {runner.result?.operation === "search.execute" ? (
        <section className="panel">
          <div className="panel-head">
            <div>
              <h3>Hits</h3>
              <p className="panel-sub">
                {searchTotal(runner.result.body)} total matching documents for{" "}
                <code>{currentIndex}</code>.
              </p>
            </div>
          </div>
          {hits.length === 0 ? (
            <p className="table-empty">No hits were returned.</p>
          ) : (
            <div className="table-wrap">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>Index</th>
                    <th>ID</th>
                    <th>Score</th>
                    <th>Source</th>
                  </tr>
                </thead>
                <tbody>
                  {hits.map((hit, position) => (
                    <tr key={`${asString(hit._index)}-${asString(hit._id)}-${position}`}>
                      <td className="mono-text">{asString(hit._index) || "—"}</td>
                      <td className="mono-text">{asString(hit._id) || "—"}</td>
                      <td>{asString(hit._score) || "—"}</td>
                      <td>
                        <pre className="code-block compact">
                          {prettyJson(hit._source ?? hit.fields ?? {})}
                        </pre>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      ) : null}

      <ResultBlock runner={runner} />
    </div>
  );
}

export function IndicesPanel({
  connectionId,
  allowWrites,
  canRead,
  canManage,
}: ConnectionPanelProps & { canRead: boolean; canManage: boolean }) {
  const runner = useOpenSearchRunner(connectionId);
  const [rows, setRows] = useState<unknown[]>([]);
  const [index, setIndex] = useState("");
  const [bodyText, setBodyText] = useState(`{
  "settings": {
    "number_of_shards": 1
  }
}`);
  const run = runner.run;

  const reload = useCallback(async () => {
    if (!canRead) return;
    const response = await run("indices.list", {}, { quiet: true });
    if (response) setRows(asArray(response.body));
  }, [canRead, run]);

  async function runIndexOperation(
    operation: string,
    options: { confirm?: string } = {},
  ) {
    const target = index.trim();
    if (!target) {
      runner.setError("Index is required.");
      return;
    }
    await runner.run(
      operation,
      { params: { index: target } },
      { confirm: options.confirm, onSuccess: () => void reload() },
    );
  }

  async function onCreate() {
    const target = index.trim();
    if (!target) {
      runner.setError("Index is required.");
      return;
    }
    const parsed = parseJsonBody(bodyText);
    if (parsed.error) {
      runner.setError(parsed.error);
      return;
    }
    await runner.run(
      "indices.create",
      { params: { index: target }, body: parsed.value },
      { confirm: `Create index ${target}?`, onSuccess: () => void reload() },
    );
  }

  const writeAllowed = allowWrites && canManage;

  return (
    <div className="detail-stack">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Indexes</h3>
            <p className="panel-sub">
              Browse indexes from <code>_cat/indices</code> and inspect or manage
              a selected index.
            </p>
          </div>
          <div className="row-actions">
            <button
              className="button small"
              type="button"
              disabled={!canRead || Boolean(runner.busy)}
              onClick={() => void reload()}
            >
              Refresh indexes
            </button>
          </div>
        </div>
        {!canRead ? (
          <div className="form-message info">
            Reading indexes requires the opensearch.index.read capability.
          </div>
        ) : rows.length === 0 ? (
          <p className="table-empty">
            No index rows loaded. Choose Refresh indexes to query the cluster.
          </p>
        ) : (
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Index</th>
                  <th>Health</th>
                  <th>Status</th>
                  <th>Shards</th>
                  <th>Replicas</th>
                  <th>Docs</th>
                  <th>Store</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {rows.map((row) => {
                  const record = asRecord(row);
                  if (!record) return null;
                  const name = asString(record.index);
                  return (
                    <tr key={name}>
                      <td className="mono-text">{name || "—"}</td>
                      <td>{asString(record.health) || "—"}</td>
                      <td>{asString(record.status) || "—"}</td>
                      <td>{asString(record.pri) || "—"}</td>
                      <td>{asString(record.rep) || "—"}</td>
                      <td>{asString(record["docs.count"]) || "—"}</td>
                      <td>{asString(record["store.size"]) || "—"}</td>
                      <td>
                        <button
                          className="button small"
                          type="button"
                          onClick={() => setIndex(name)}
                        >
                          Select
                        </button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Selected index</h3>
            <p className="panel-sub">
              Inspect settings, mappings, stats, or lifecycle actions for one
              index.
            </p>
          </div>
        </div>
        <div className="form-grid">
          <TextInput
            label="Index"
            value={index}
            onChange={setIndex}
            placeholder="logs-2026.01.01"
          />
        </div>
        <ActionBar>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void runner.run("indices.get", { params: { index: index.trim() } })}
          >
            Inspect
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void runIndexOperation("indices.settings.get")}
          >
            Settings
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void runIndexOperation("indices.stats")}
          >
            Stats
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void runIndexOperation("mappings.get")}
          >
            Mapping
          </button>
        </ActionBar>

        <ReadOnlyNotice
          allowWrites={allowWrites}
          canWrite={canManage}
          capability="opensearch.index.manage"
        />

        <div style={{ marginTop: 14 }}>
          <TextAreaField
            label="Create index body (JSON)"
            value={bodyText}
            onChange={setBodyText}
            rows={8}
          />
        </div>
        <ActionBar>
          <button
            className="button primary"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void onCreate()}
          >
            Create index
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void runIndexOperation("indices.refresh")}
          >
            Refresh
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void runIndexOperation("indices.open")}
          >
            Open
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void runIndexOperation("indices.close")}
          >
            Close
          </button>
          <button
            className="button danger"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed || !index.trim()}
            onClick={() =>
              void runIndexOperation("indices.delete", {
                confirm: `Delete index ${index.trim()}? This cannot be undone.`,
              })
            }
          >
            Delete index
          </button>
        </ActionBar>
      </section>

      <ResultBlock runner={runner} />
    </div>
  );
}
