import { useCallback, useEffect, useMemo, useState } from "react";
import { errorMessage, getConnectionAccess, putConnectionAccess } from "../api";
import { useAuth } from "../auth/AuthContext";
import { useApp } from "../context";
import type { AccessGrant } from "../types";
import GrantEditor from "./GrantEditor";
import { ErrorBanner, ForbiddenState, LoadingCard } from "./States";

export default function ConnectionAccessPanel({
  connectionId,
}: {
  connectionId: string;
}) {
  const { can } = useAuth();
  const { notify } = useApp();
  const canManage = can("access.manage");
  const [saved, setSaved] = useState<AccessGrant[]>([]);
  const [draft, setDraft] = useState<AccessGrant[]>([]);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [tick, setTick] = useState(0);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const grants = await getConnectionAccess(connectionId);
      setSaved(grants);
      setDraft(grants);
      setError("");
    } catch (err) {
      setError(errorMessage(err, "Could not load connection access."));
    } finally {
      setLoading(false);
    }
  }, [connectionId]);

  useEffect(() => {
    if (!canManage) {
      setLoading(false);
      return;
    }
    void load();
  }, [canManage, load, tick]);

  const dirty = useMemo(
    () => JSON.stringify(saved) !== JSON.stringify(draft),
    [saved, draft],
  );

  if (!canManage) {
    return (
      <ForbiddenState
        title="Access management restricted"
        message="Managing connection access grants requires the access.manage scope."
      />
    );
  }

  async function onSave() {
    if (draft.some((grant) => !grant.principal_id.trim())) {
      setError("Every grant requires a principal identifier.");
      return;
    }
    if (
      !window.confirm(
        "Save connection access changes? Grants are enforced immediately and audited.",
      )
    ) {
      return;
    }
    setSaving(true);
    try {
      const next = await putConnectionAccess(connectionId, draft);
      setSaved(next);
      setDraft(next);
      setError("");
      notify("Connection access updated.", "ok");
    } catch (err) {
      setError(errorMessage(err, "Could not update connection access."));
    } finally {
      setSaving(false);
    }
  }

  return (
    <section className="panel">
      <div className="panel-head">
        <div>
          <h3>Connection access</h3>
          <p className="panel-sub">
            Grant per-principal access to this connection. Changes apply to
            subsequent requests and are recorded in the audit history.
          </p>
        </div>
        <div className="row-actions">
          <button
            className="button small"
            type="button"
            disabled={!dirty || saving}
            onClick={() => setDraft(saved)}
          >
            Discard
          </button>
          <button
            className="button small primary"
            type="button"
            disabled={!dirty || saving || loading}
            onClick={() => void onSave()}
          >
            {saving ? "Saving…" : "Save access"}
          </button>
        </div>
      </div>

      {error ? (
        <ErrorBanner
          title="Could not update connection access."
          message={error}
          onRetry={() => setTick((value) => value + 1)}
        />
      ) : null}

      {loading ? (
        <LoadingCard label="Loading connection access…" />
      ) : (
        <GrantEditor grants={draft} onChange={setDraft} disabled={saving} />
      )}
    </section>
  );
}
