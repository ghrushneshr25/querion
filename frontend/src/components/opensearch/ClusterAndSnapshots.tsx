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

const DEFAULT_CLUSTER_SETTINGS = `{
  "persistent": {},
  "transient": {}
}`;

const DEFAULT_REROUTE = `{
  "commands": []
}`;

const DEFAULT_SNAPSHOT_BODY = `{}`;

export function ClusterPanel({
  connectionId,
  allowWrites,
  canRead,
  canManage,
}: ConnectionPanelProps & { canRead: boolean; canManage: boolean }) {
  const runner = useOpenSearchRunner(connectionId);
  const [settingsText, setSettingsText] = useState(DEFAULT_CLUSTER_SETTINGS);
  const [rerouteText, setRerouteText] = useState(DEFAULT_REROUTE);
  const [taskId, setTaskId] = useState("");
  const writeAllowed = allowWrites && canManage;

  async function read(operation: string) {
    if (!canRead) {
      runner.setError("Your role does not include opensearch.cluster.read.");
      return;
    }
    await runner.run(operation);
  }

  async function write(operation: string, text: string, confirm: string) {
    const parsed = parseJsonBody(text);
    if (parsed.error) {
      runner.setError(parsed.error);
      return;
    }
    await runner.run(operation, { body: parsed.value }, { confirm });
  }

  async function cancelTask() {
    const target = taskId.trim();
    if (!target) {
      runner.setError("Task ID is required.");
      return;
    }
    await runner.run(
      "cluster.task.cancel",
      { params: { task_id: target } },
      { confirm: `Cancel task ${target}?` },
    );
  }

  return (
    <div className="detail-stack">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Cluster monitoring</h3>
            <p className="panel-sub">
              Inspect cluster information, health, nodes, shards, tasks, and
              settings.
            </p>
          </div>
        </div>
        <ActionBar>
          <button className="button" type="button" disabled={Boolean(runner.busy) || !canRead} onClick={() => void read("cluster.info")}>
            Cluster info
          </button>
          <button className="button" type="button" disabled={Boolean(runner.busy) || !canRead} onClick={() => void read("cluster.health")}>
            Health
          </button>
          <button className="button" type="button" disabled={Boolean(runner.busy) || !canRead} onClick={() => void read("cluster.stats")}>
            Stats
          </button>
          <button className="button" type="button" disabled={Boolean(runner.busy) || !canRead} onClick={() => void read("cluster.nodes")}>
            Nodes
          </button>
          <button className="button" type="button" disabled={Boolean(runner.busy) || !canRead} onClick={() => void read("cluster.nodes.stats")}>
            Node stats
          </button>
          <button className="button" type="button" disabled={Boolean(runner.busy) || !canRead} onClick={() => void read("cluster.shards")}>
            Shards
          </button>
          <button className="button" type="button" disabled={Boolean(runner.busy) || !canRead} onClick={() => void read("cluster.pending_tasks")}>
            Pending tasks
          </button>
          <button className="button" type="button" disabled={Boolean(runner.busy) || !canRead} onClick={() => void read("cluster.tasks")}>
            Active tasks
          </button>
          <button className="button" type="button" disabled={Boolean(runner.busy) || !canRead} onClick={() => void read("cluster.settings.get")}>
            Settings
          </button>
          <button className="button" type="button" disabled={Boolean(runner.busy) || !canRead} onClick={() => void read("cluster.recovery")}>
            Recovery
          </button>
          <button className="button" type="button" disabled={Boolean(runner.busy) || !canRead} onClick={() => void read("cluster.thread_pool")}>
            Thread pools
          </button>
          <button className="button" type="button" disabled={Boolean(runner.busy) || !canRead} onClick={() => void read("cluster.allocation.explain")}>
            Allocation explain
          </button>
        </ActionBar>
      </section>

      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Cluster administration</h3>
            <p className="panel-sub">
              Administrative mutations require both <code>allow_writes</code> and
              the opensearch.cluster.manage capability.
            </p>
          </div>
        </div>
        <ReadOnlyNotice
          allowWrites={allowWrites}
          canWrite={canManage}
          capability="opensearch.cluster.manage"
        />
        <div className="form-grid">
          <TextAreaField
            label="Cluster settings JSON"
            value={settingsText}
            onChange={setSettingsText}
            rows={8}
          />
          <TextAreaField
            label="Reroute commands JSON"
            value={rerouteText}
            onChange={setRerouteText}
            rows={8}
          />
        </div>
        <ActionBar>
          <button
            className="button primary"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void write("cluster.settings.update", settingsText, "Update cluster settings?")}
          >
            Update settings
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed}
            onClick={() => void write("cluster.reroute", rerouteText, "Apply cluster reroute?")}
          >
            Reroute
          </button>
        </ActionBar>
        <div className="form-grid" style={{ marginTop: 14 }}>
          <TextInput
            label="Task ID"
            value={taskId}
            onChange={setTaskId}
            placeholder="node-id:task-number"
          />
        </div>
        <ActionBar>
          <button
            className="button danger"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed || !taskId.trim()}
            onClick={() => void cancelTask()}
          >
            Cancel task
          </button>
        </ActionBar>
      </section>

      <ResultBlock runner={runner} />
    </div>
  );
}

export function SnapshotsPanel({
  connectionId,
  allowWrites,
  canRead,
  canManage,
}: ConnectionPanelProps & { canRead: boolean; canManage: boolean }) {
  const runner = useOpenSearchRunner(connectionId);
  const [repository, setRepository] = useState("");
  const [snapshot, setSnapshot] = useState("");
  const [bodyText, setBodyText] = useState(DEFAULT_SNAPSHOT_BODY);
  const writeAllowed = allowWrites && canManage;

  async function read(operation: string, params: Record<string, string> = {}) {
    if (!canRead) {
      runner.setError("Your role does not include opensearch.snapshot.read.");
      return;
    }
    await runner.run(operation, { params });
  }

  async function write(operation: string, params: Record<string, string>, confirm: string) {
    const parsed = parseJsonBody(bodyText);
    if (parsed.error) {
      runner.setError(parsed.error);
      return;
    }
    await runner.run(operation, { params, body: parsed.value }, { confirm });
  }

  function targetRepository(): string | null {
    const target = repository.trim();
    if (!target) {
      runner.setError("Repository is required.");
      return null;
    }
    return target;
  }

  function targetSnapshot(): { repository: string; snapshot: string } | null {
    const repo = targetRepository();
    if (!repo) return null;
    const name = snapshot.trim();
    if (!name) {
      runner.setError("Snapshot name is required.");
      return null;
    }
    return { repository: repo, snapshot: name };
  }

  return (
    <div className="detail-stack">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h3>Snapshots</h3>
            <p className="panel-sub">
              Inspect repositories and snapshots, or register repositories,
              create/restore/delete snapshots when writes are enabled.
            </p>
          </div>
        </div>
        <div className="form-grid">
          <TextInput
            label="Repository"
            value={repository}
            onChange={setRepository}
            placeholder="s3-backups"
          />
          <TextInput
            label="Snapshot"
            value={snapshot}
            onChange={setSnapshot}
            placeholder="snapshot-2026-01-01"
          />
        </div>
        <div style={{ marginTop: 14 }}>
          <TextAreaField
            label="Snapshot, repository, or restore JSON"
            value={bodyText}
            onChange={setBodyText}
            rows={8}
          />
        </div>
        <ActionBar>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void read("snapshots.repositories.list")}
          >
            List repositories
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead || !repository.trim()}
            onClick={() => {
              const repo = targetRepository();
              if (repo) void read("snapshots.repositories.get", { repository: repo });
            }}
          >
            Get repository
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead || !repository.trim()}
            onClick={() => {
              const repo = targetRepository();
              if (repo) void read("snapshots.list", { repository: repo });
            }}
          >
            List snapshots
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !canRead}
            onClick={() => void read("snapshots.status")}
          >
            Status
          </button>
        </ActionBar>
        <ReadOnlyNotice
          allowWrites={allowWrites}
          canWrite={canManage}
          capability="opensearch.snapshot.manage"
        />
        <ActionBar>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed || !repository.trim()}
            onClick={() => {
              const repo = targetRepository();
              if (repo) void write("snapshots.repositories.create", { repository: repo }, `Register repository ${repo}?`);
            }}
          >
            Register repository
          </button>
          <button
            className="button primary"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed || !repository.trim() || !snapshot.trim()}
            onClick={() => {
              const target = targetSnapshot();
              if (target) void write("snapshots.create", target, `Create snapshot ${target.snapshot}?`);
            }}
          >
            Create snapshot
          </button>
          <button
            className="button"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed || !repository.trim() || !snapshot.trim()}
            onClick={() => {
              const target = targetSnapshot();
              if (target) void write("snapshots.restore", target, `Restore snapshot ${target.snapshot}?`);
            }}
          >
            Restore snapshot
          </button>
          <button
            className="button danger"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed || !repository.trim() || !snapshot.trim()}
            onClick={() => {
              const target = targetSnapshot();
              if (target) void write("snapshots.delete", target, `Delete snapshot ${target.snapshot}?`);
            }}
          >
            Delete snapshot
          </button>
          <button
            className="button danger"
            type="button"
            disabled={Boolean(runner.busy) || !writeAllowed || !repository.trim()}
            onClick={() => {
              const repo = targetRepository();
              if (repo) void write("snapshots.repositories.delete", { repository: repo }, `Delete repository ${repo}?`);
            }}
          >
            Delete repository
          </button>
        </ActionBar>
      </section>
      <ResultBlock runner={runner} />
    </div>
  );
}
