import { useState } from "react";
import {
  ActionBar,
  parseJsonBody,
  ReadOnlyNotice,
  ResultBlock,
  TextAreaField,
  TextInput,
  useOpenSearchRunner,
} from "./shared";

interface ConnectionPanelProps {
  connectionId: string;
  allowWrites: boolean;
}

const DEFAULT_DOCUMENT = `{
  "message": "hello from Querion"
}`;

const DEFAULT_ALIAS_BODY = `{
  "actions": []
}`;

const DEFAULT_TEMPLATE_BODY = `{
  "index_patterns": ["logs-*"],
  "template": {
    "settings": { "number_of_shards": 1 }
  }
}`;

const DEFAULT_PIPELINE_BODY = `{
  "processors": [
    { "set": { "field": "ingested_by", "value": "querion" } }
  ]
}`;

const DEFAULT_SIMULATE_BODY = `{
  "docs": [
    { "_source": { "message": "hello" } }
  ]
}`;

const DEFAULT_BULK_BODY = `{"index":{"_index":"logs","_id":"1"}}
{"message":"hello"}
`;

export function DocumentsPanel({
  connectionId,
  allowWrites,
  canRead,
  canWrite,
}: ConnectionPanelProps & { canRead: boolean; canWrite: boolean }) {
  const runner = useOpenSearchRunner(connectionId);
  const [index, setIndex] = useState("");
  const [documentId, setDocumentId] = useState("");
  const [bodyText, setBodyText] = useState(DEFAULT_DOCUMENT);
  const [bulkText, setBulkText] = useState(DEFAULT_BULK_BODY);
  const writeAllowed = allowWrites && canWrite;

  function parsedBody(): unknown | null {
    const parsed = parseJsonBody(bodyText);
    if (parsed.error) {
      runner.setError(parsed.error);
      return null;
    }
    return parsed.value;
  }

  async function docOperation(
    operation: string,
    requiresDocumentId: boolean,
    options: { confirm?: string } = {},
  ) {
    if (!canRead) {
      runner.setError("Your role does not include opensearch.document.read.");
      return;
    }
    const target = index.trim();
    if (!target) {
      runner.setError("Index is required.");
      return;
    }
    const id = documentId.trim();
    if (requiresDocumentId && !id) {
      runner.setError("Document ID is required for this operation.");
      return;
    }
    const params: Record<string, string> = { index: target };
    if (id) params.doc_id = id;
    const needsBody = ![
      "documents.get",
      "documents.exists",
      "documents.delete",
    ].includes(operation);
    let body: unknown;
    if (needsBody) {
      body = parsedBody();
      if (body === null) return;
    }
    await runner.run(operation, { params, body }, options);
  }

  async function executeBulk() {
    if (!bulkText.trim()) {
      runner.setError("Bulk body is required.");
      return;
    }
    const target = index.trim();
    const params: Record<string, string> = {};
    const operation = target ? "documents.bulk_index" : "documents.bulk";
    if (target) params.index = target;
    await runner.run(
      operation,
      { params, rawBody: bulkText },
      { confirm: "Execute bulk request?", onSuccess: () => undefined },
    );
  }

  return (
    <div className="detail-stack">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Document operations</h3>
            <p className="panel-sub">
              Read, index, update, or delete documents by index and ID. Document
              bodies accept any JSON object.
            </p>
          </div>
        </div>
        <div className="form-grid">
          <TextInput
            label="Index"
            value={index}
            onChange={setIndex}
            placeholder="logs"
          />
          <TextInput
            label="Document ID"
            value={documentId}
            onChange={setDocumentId}
            placeholder="Optional for auto-generated IDs"
          />
        </div>
        <div style={{ marginTop: 14 }}>
          <TextAreaField
            label="Document or query JSON"
            value={bodyText}
            onChange={setBodyText}
            rows={10}
          />
        </div>
        <ActionBar>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void docOperation("documents.get", true)}
          >
            Get document
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void docOperation("documents.exists", true)}
          >
            Check exists
          </button>
        </ActionBar>

        <ReadOnlyNotice
          allowWrites={allowWrites}
          canWrite={canWrite}
          capability="opensearch.document.write"
        />

        <ActionBar>
          <button
            className="button primary"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void docOperation("documents.index", true, { confirm: "Index document with this ID?" })}
          >
            Index with ID
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void docOperation("documents.create", false, { confirm: "Create document with an auto-generated ID?" })}
          >
            Create (auto ID)
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void docOperation("documents.update", true, { confirm: "Update document?" })}
          >
            Update
          </button>
          <button
            className="button danger"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void docOperation("documents.delete", true, { confirm: "Delete document?" })}
          >
            Delete
          </button>
          <button
            className="button danger"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed || !index.trim()}
            onClick={() => void docOperation("documents.delete_by_query", false, { confirm: "Delete all documents matching this query?" })}
          >
            Delete by query
          </button>
        </ActionBar>
      </section>

      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Bulk NDJSON</h3>
            <p className="panel-sub">
              Provide action and source lines. When an index is set above the
              request targets <code>/{"{index}"}/_bulk</code>; otherwise it
              uses <code>/_bulk</code>.
            </p>
          </div>
        </div>
        <TextAreaField
          label="Bulk NDJSON"
          value={bulkText}
          onChange={setBulkText}
          rows={8}
          help="One JSON action/source document per line."
        />
        <ActionBar>
          <button
            className="button primary"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void executeBulk()}
          >
            {runner.busy === "documents.bulk" || runner.busy === "documents.bulk_index"
              ? "Executing bulk…"
              : "Execute bulk"}
          </button>
        </ActionBar>
      </section>

      <ResultBlock runner={runner} />
    </div>
  );
}

export function MappingsPanel({
  connectionId,
  allowWrites,
  canRead,
  canWrite,
}: ConnectionPanelProps & { canRead: boolean; canWrite: boolean }) {
  const runner = useOpenSearchRunner(connectionId);
  const [index, setIndex] = useState("");
  const [bodyText, setBodyText] = useState(`{
  "properties": {
    "message": { "type": "text" }
  }
}`);
  const writeAllowed = allowWrites && canWrite;

  async function getMappings() {
    if (!canRead) {
      runner.setError("Your role does not include opensearch.index.read.");
      return;
    }
    const params: Record<string, string> = {};
    if (index.trim()) params.index = index.trim();
    await runner.run("mappings.get", { params });
  }

  async function updateMappings() {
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
      "mappings.update",
      { params: { index: target }, body: parsed.value },
      { confirm: `Update mapping for ${target}?`, onSuccess: () => undefined },
    );
  }

  return (
    <div className="detail-stack">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Mappings</h3>
            <p className="panel-sub">
              Inspect field mappings for one index or all indexes, and add new
              fields where the mapping allows updates.
            </p>
          </div>
        </div>
        <div className="form-grid">
          <TextInput
            label="Index"
            value={index}
            onChange={setIndex}
            placeholder="logs (empty for all indexes)"
          />
        </div>
        <div style={{ marginTop: 14 }}>
          <TextAreaField
            label="Mapping update JSON"
            value={bodyText}
            onChange={setBodyText}
            rows={10}
          />
        </div>
        <ActionBar>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void getMappings()}
          >
            Get mappings
          </button>
        </ActionBar>
        <ReadOnlyNotice
          allowWrites={allowWrites}
          canWrite={canWrite}
          capability="opensearch.index.manage"
        />
        <ActionBar>
          <button
            className="button primary"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed || !index.trim()}
            onClick={() => void updateMappings()}
          >
            Update mapping
          </button>
        </ActionBar>
      </section>
      <ResultBlock runner={runner} />
    </div>
  );
}

export function AliasesPanel({
  connectionId,
  allowWrites,
  canRead,
  canWrite,
}: ConnectionPanelProps & { canRead: boolean; canWrite: boolean }) {
  const runner = useOpenSearchRunner(connectionId);
  const [index, setIndex] = useState("");
  const [alias, setAlias] = useState("");
  const [bodyText, setBodyText] = useState(DEFAULT_ALIAS_BODY);
  const writeAllowed = allowWrites && canWrite;

  async function run(operation: string, confirm?: string) {
    if (operation === "aliases.list" || operation === "aliases.get") {
      if (!canRead) {
        runner.setError("Your role does not include opensearch.index.read.");
        return;
      }
      const params: Record<string, string> = {};
      if (operation === "aliases.get" && index.trim()) params.index = index.trim();
      await runner.run(operation, { params });
      return;
    }
    const targetIndex = index.trim();
    const targetAlias = alias.trim();
    if (["aliases.create", "aliases.delete"].includes(operation) && (!targetIndex || !targetAlias)) {
      runner.setError("Index and alias are required for this operation.");
      return;
    }
    const params: Record<string, string> = {};
    if (targetIndex) params.index = targetIndex;
    if (targetAlias) params.alias = targetAlias;
    let body: unknown;
    if (operation === "aliases.update") {
      const parsed = parseJsonBody(bodyText);
      if (parsed.error) {
        runner.setError(parsed.error);
        return;
      }
      body = parsed.value;
    } else if (operation === "aliases.create") {
      body = {};
    }
    await runner.run(operation, { params, body }, { confirm });
  }

  return (
    <div className="detail-stack">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Aliases</h3>
            <p className="panel-sub">
              List aliases, or create, delete, and atomically update alias
              actions.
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
          <TextInput
            label="Alias"
            value={alias}
            onChange={setAlias}
            placeholder="logs-current"
          />
        </div>
        <div style={{ marginTop: 14 }}>
          <TextAreaField
            label="Alias actions JSON"
            value={bodyText}
            onChange={setBodyText}
            rows={8}
            help='Example: {"actions":[{"add":{"index":"logs-1","alias":"logs"}}]}'
          />
        </div>
        <ActionBar>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void run("aliases.list")}
          >
            List aliases
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void run("aliases.get")}
          >
            Get index aliases
          </button>
        </ActionBar>
        <ReadOnlyNotice
          allowWrites={allowWrites}
          canWrite={canWrite}
          capability="opensearch.index.manage"
        />
        <ActionBar>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void run("aliases.create", "Create alias?")}
          >
            Create alias
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void run("aliases.update", "Apply alias actions?")}
          >
            Apply alias actions
          </button>
          <button
            className="button danger"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void run("aliases.delete", "Delete alias from index?")}
          >
            Delete alias
          </button>
        </ActionBar>
      </section>
      <ResultBlock runner={runner} />
    </div>
  );
}

export function TemplatesPanel({
  connectionId,
  allowWrites,
  canRead,
  canWrite,
}: ConnectionPanelProps & { canRead: boolean; canWrite: boolean }) {
  const runner = useOpenSearchRunner(connectionId);
  const [kind, setKind] = useState<"templates" | "component_templates">("templates");
  const [name, setName] = useState("");
  const [bodyText, setBodyText] = useState(DEFAULT_TEMPLATE_BODY);
  const writeAllowed = allowWrites && canWrite;

  async function run(suffix: string, requiresName: boolean, confirm?: string) {
    if (suffix === "list" || suffix === "get") {
      if (!canRead) {
        runner.setError("Your role does not include opensearch.index.read.");
        return;
      }
      const params: Record<string, string> = {};
      if (requiresName) {
        const target = name.trim();
        if (!target) {
          runner.setError("Template name is required.");
          return;
        }
        params.template = target;
      }
      await runner.run(`${kind}.${suffix}`, { params });
      return;
    }
    const target = name.trim();
    if (!target) {
      runner.setError("Template name is required.");
      return;
    }
    let body: unknown;
    if (suffix === "create") {
      const parsed = parseJsonBody(bodyText);
      if (parsed.error) {
        runner.setError(parsed.error);
        return;
      }
      body = parsed.value;
    }
    await runner.run(
      `${kind}.${suffix}`,
      { params: { template: target }, body },
      { confirm },
    );
  }

  return (
    <div className="detail-stack">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Templates</h3>
            <p className="panel-sub">
              Manage composable index templates and reusable component
              templates.
            </p>
          </div>
        </div>
        <div className="form-grid">
          <label className="field">
            <span>Template kind</span>
            <select value={kind} onChange={(event) => setKind(event.target.value as typeof kind)}>
              <option value="templates">Index templates</option>
              <option value="component_templates">Component templates</option>
            </select>
          </label>
          <TextInput
            label="Template name"
            value={name}
            onChange={setName}
            placeholder="logs-template"
          />
        </div>
        <div style={{ marginTop: 14 }}>
          <TextAreaField
            label="Template body JSON"
            value={bodyText}
            onChange={setBodyText}
            rows={10}
          />
        </div>
        <ActionBar>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void run("list", false)}
          >
            List templates
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void run("get", true)}
          >
            Get template
          </button>
        </ActionBar>
        <ReadOnlyNotice
          allowWrites={allowWrites}
          canWrite={canWrite}
          capability="opensearch.index.manage"
        />
        <ActionBar>
          <button
            className="button primary"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void run("create", true, "Create or replace template?")}
          >
            Save template
          </button>
          <button
            className="button danger"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void run("delete", true, "Delete template?")}
          >
            Delete template
          </button>
        </ActionBar>
      </section>
      <ResultBlock runner={runner} />
    </div>
  );
}

export function DataStreamsPanel({
  connectionId,
  allowWrites,
  canRead,
  canWrite,
}: ConnectionPanelProps & { canRead: boolean; canWrite: boolean }) {
  const runner = useOpenSearchRunner(connectionId);
  const [name, setName] = useState("");
  const writeAllowed = allowWrites && canWrite;

  async function run(operation: string, requiresName: boolean, confirm?: string) {
    if (operation === "data_streams.list" || operation === "data_streams.get") {
      if (!canRead) {
        runner.setError("Your role does not include opensearch.index.read.");
        return;
      }
      const params: Record<string, string> = {};
      if (requiresName) {
        const target = name.trim();
        if (!target) {
          runner.setError("Data stream name is required.");
          return;
        }
        params.data_stream = target;
      }
      await runner.run(operation, { params });
      return;
    }
    const target = name.trim();
    if (!target) {
      runner.setError("Data stream name is required.");
      return;
    }
    await runner.run(
      operation,
      { params: { data_stream: target } },
      { confirm },
    );
  }

  return (
    <div className="detail-stack">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Data streams</h3>
            <p className="panel-sub">
              Inspect data streams, roll them over, or remove a stream when
              writes are enabled.
            </p>
          </div>
        </div>
        <div className="form-grid">
          <TextInput
            label="Data stream name"
            value={name}
            onChange={setName}
            placeholder="logs-production"
          />
        </div>
        <ActionBar>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void run("data_streams.list", false)}
          >
            List data streams
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void run("data_streams.get", true)}
          >
            Get data stream
          </button>
        </ActionBar>
        <ReadOnlyNotice
          allowWrites={allowWrites}
          canWrite={canWrite}
          capability="opensearch.index.manage"
        />
        <ActionBar>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void run("data_streams.create", true, "Create data stream?")}
          >
            Create data stream
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void run("data_streams.rollover", true, "Roll over data stream?")}
          >
            Rollover
          </button>
          <button
            className="button danger"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void run("data_streams.delete", true, "Delete data stream and its backing indexes?")}
          >
            Delete data stream
          </button>
        </ActionBar>
      </section>
      <ResultBlock runner={runner} />
    </div>
  );
}

export function PipelinesPanel({
  connectionId,
  allowWrites,
  canRead,
  canWrite,
}: ConnectionPanelProps & { canRead: boolean; canWrite: boolean }) {
  const runner = useOpenSearchRunner(connectionId);
  const [pipelineId, setPipelineId] = useState("");
  const [bodyText, setBodyText] = useState(DEFAULT_PIPELINE_BODY);
  const [simulateText, setSimulateText] = useState(DEFAULT_SIMULATE_BODY);
  const writeAllowed = allowWrites && canWrite;

  async function run(operation: string, requiresId: boolean, confirm?: string) {
    if (operation === "ingest.list" || operation === "ingest.get" || operation === "ingest.simulate") {
      if (!canRead) {
        runner.setError("Your role does not include opensearch.cluster.read.");
        return;
      }
      const params: Record<string, string> = {};
      if (requiresId) {
        const target = pipelineId.trim();
        if (!target) {
          runner.setError("Pipeline ID is required.");
          return;
        }
        params.pipeline_id = target;
      }
      let body: unknown;
      if (operation === "ingest.simulate") {
        const parsed = parseJsonBody(simulateText);
        if (parsed.error) {
          runner.setError(parsed.error);
          return;
        }
        body = parsed.value;
      }
      await runner.run(operation, { params, body });
      return;
    }
    const target = pipelineId.trim();
    if (!target) {
      runner.setError("Pipeline ID is required.");
      return;
    }
    let body: unknown;
    if (operation === "ingest.create") {
      const parsed = parseJsonBody(bodyText);
      if (parsed.error) {
        runner.setError(parsed.error);
        return;
      }
      body = parsed.value;
    }
    await runner.run(
      operation,
      { params: { pipeline_id: target }, body },
      { confirm },
    );
  }

  return (
    <div className="detail-stack">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Ingest pipelines</h3>
            <p className="panel-sub">
              Inspect, simulate, create, or delete ingest pipelines.
            </p>
          </div>
        </div>
        <div className="form-grid">
          <TextInput
            label="Pipeline ID"
            value={pipelineId}
            onChange={setPipelineId}
            placeholder="logs-enrich"
          />
        </div>
        <div className="form-grid" style={{ marginTop: 14 }}>
          <TextAreaField
            label="Pipeline definition JSON"
            value={bodyText}
            onChange={setBodyText}
            rows={8}
          />
          <TextAreaField
            label="Simulate request JSON"
            value={simulateText}
            onChange={setSimulateText}
            rows={8}
          />
        </div>
        <ActionBar>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void run("ingest.list", false)}
          >
            List pipelines
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void run("ingest.get", true)}
          >
            Get pipeline
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void run("ingest.simulate", false)}
          >
            Simulate
          </button>
        </ActionBar>
        <ReadOnlyNotice
          allowWrites={allowWrites}
          canWrite={canWrite}
          capability="opensearch.cluster.manage"
        />
        <ActionBar>
          <button
            className="button primary"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void run("ingest.create", true, "Create or replace pipeline?")}
          >
            Save pipeline
          </button>
          <button
            className="button danger"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void run("ingest.delete", true, "Delete pipeline?")}
          >
            Delete pipeline
          </button>
        </ActionBar>
      </section>
      <ResultBlock runner={runner} />
    </div>
  );
}
