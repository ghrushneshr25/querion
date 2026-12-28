import { useState, type FormEvent } from "react";
import { errorMessage } from "../api";
import {
  createAWSProfile,
  deleteAWSProfile,
  importAWSProfileCredentials,
  listAWSProfiles,
  updateAWSProfile,
} from "../api";
import { useAuth } from "../auth/AuthContext";
import Modal from "../components/Modal";
import { ErrorBanner, ForbiddenState, LoadingCard } from "../components/States";
import { useApp } from "../context";
import { useAsyncData } from "../hooks";
import type { AWSProfile, AWSProfileInput } from "../types";

interface FormState {
  name: string;
  accessKeyID: string;
  secretAccessKey: string;
  sessionToken: string;
  region: string;
  output: string;
  stsRegionalEndpoints: string;
  clearSessionToken: boolean;
}

const EMPTY_FORM: FormState = {
  name: "",
  accessKeyID: "",
  secretAccessKey: "",
  sessionToken: "",
  region: "",
  output: "",
  stsRegionalEndpoints: "",
  clearSessionToken: false,
};

export default function AWSProfilesPage() {
  const { can } = useAuth();
  const { notify } = useApp();
  const { data, loading, error, reload } = useAsyncData(
    () => listAWSProfiles(),
    [],
  );
  const [showModal, setShowModal] = useState(false);
  const [editing, setEditing] = useState<AWSProfile | null>(null);
  const [inputMode, setInputMode] = useState<"paste" | "manual">("paste");
  const [pasteText, setPasteText] = useState("");
  const [form, setForm] = useState<FormState>(EMPTY_FORM);
  const [formError, setFormError] = useState("");
  const [saving, setSaving] = useState(false);
  const [deleting, setDeleting] = useState<string | null>(null);
  const canManage = can("connection.manage");

  const profiles = data ?? [];

  function update<K extends keyof FormState>(key: K, value: FormState[K]) {
    setForm((current) => ({ ...current, [key]: value }));
  }

  function openCreate() {
    setEditing(null);
    setInputMode("paste");
    setPasteText("");
    setForm(EMPTY_FORM);
    setFormError("");
    setShowModal(true);
  }

  function openEdit(profile: AWSProfile) {
    setEditing(profile);
    setInputMode("manual");
    setPasteText("");
    setForm({
      name: profile.name,
      accessKeyID: profile.access_key_id ?? "",
      secretAccessKey: "",
      sessionToken: "",
      region: profile.region ?? "",
      output: profile.output ?? "",
      stsRegionalEndpoints: profile.sts_regional_endpoints ?? "",
      clearSessionToken: false,
    });
    setFormError("");
    setShowModal(true);
  }

  function closeModal() {
    if (saving) return;
    setShowModal(false);
  }

  async function onSubmit(event: FormEvent) {
    event.preventDefault();
    setSaving(true);
    setFormError("");
    try {
      if (inputMode === "paste") {
        const raw = pasteText.trim();
        if (!raw) {
          setFormError("Paste an AWS credentials block first.");
          return;
        }
        const result = await importAWSProfileCredentials(raw, editing?.name);
        if (editing) {
          notify(`AWS profile ${editing.name} updated in ~/.aws.`, "ok");
        } else if (result.profiles.length === 1) {
          notify(
            `AWS profile ${result.profiles[0].name} added to ~/.aws.`,
            "ok",
          );
        } else {
          notify(
            `Imported ${result.profiles.length} AWS profiles: ${result.profiles.map((p) => p.name).join(", ")}.`,
            "ok",
          );
        }
        setShowModal(false);
        reload();
        return;
      }

      const name = form.name.trim();
      const accessKeyID = form.accessKeyID.trim();
      const secretAccessKey = form.secretAccessKey.trim();
      const sessionToken = form.sessionToken.trim();
      if (!editing) {
        if (!name) {
          setFormError("Profile name is required.");
          return;
        }
        if (!accessKeyID || !secretAccessKey) {
          setFormError("Access key ID and secret access key are required.");
          return;
        }
      }
      const payload: AWSProfileInput = {
        region: form.region.trim(),
        output: form.output.trim(),
        sts_regional_endpoints: form.stsRegionalEndpoints.trim(),
      };
      if (!editing) {
        payload.name = name;
        payload.access_key_id = accessKeyID;
        payload.secret_access_key = secretAccessKey;
        if (sessionToken) payload.session_token = sessionToken;
      } else {
        if (accessKeyID) payload.access_key_id = accessKeyID;
        if (secretAccessKey) payload.secret_access_key = secretAccessKey;
        if (form.clearSessionToken) {
          payload.clear_session_token = true;
        } else if (sessionToken) {
          payload.session_token = sessionToken;
        }
      }
      if (editing) {
        await updateAWSProfile(editing.name, payload);
        notify(`AWS profile ${editing.name} updated in ~/.aws.`, "ok");
      } else {
        await createAWSProfile(payload);
        notify(`AWS profile ${name} added to ~/.aws.`, "ok");
      }
      setShowModal(false);
      reload();
    } catch (err) {
      setFormError(errorMessage(err, "Could not save AWS profile."));
    } finally {
      setSaving(false);
    }
  }

  async function onDelete(profile: AWSProfile) {
    if (deleting) return;
    if (
      !window.confirm(
        `Delete AWS profile "${profile.name}" from ~/.aws/credentials and ~/.aws/config? Connections using it will stop authenticating until it is re-added.`,
      )
    ) {
      return;
    }
    setDeleting(profile.name);
    try {
      await deleteAWSProfile(profile.name);
      notify(`AWS profile ${profile.name} deleted from ~/.aws.`, "ok");
      reload();
    } catch (err) {
      notify(errorMessage(err, "Could not delete AWS profile."), "error");
    } finally {
      setDeleting(null);
    }
  }

  if (!can("connection.read") && !canManage) {
    return (
      <section className="page">
        <ForbiddenState message="Viewing AWS profiles requires dashboard connection access." />
      </section>
    );
  }

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <h2>AWS Profiles</h2>
          <p>
            Named AWS shared profiles stored in <code>~/.aws/credentials</code> and{" "}
            <code>~/.aws/config</code> inside the Querion container. Connection
            profiles reference these names for SSM tunnels, Secrets Manager, RDS IAM
            authentication, and OpenSearch SigV4.
          </p>
        </div>
        <div className="row-actions">
          <button
            className="button small"
            type="button"
            disabled={loading}
            onClick={reload}
          >
            Refresh
          </button>
          {canManage ? (
            <button
              className="button primary"
              type="button"
              onClick={openCreate}
            >
              Add AWS profile
            </button>
          ) : null}
        </div>
      </div>

      {error ? (
        <ErrorBanner
          title="Could not load AWS profiles."
          message={error}
          onRetry={reload}
        />
      ) : null}

      {loading && !data ? (
        <LoadingCard label="Loading AWS profiles…" />
      ) : profiles.length === 0 ? (
        <div className="empty-state">
          <h3>No AWS profiles yet</h3>
          <p>
            Add an AWS shared profile to make it available to connection profiles in
            this container. Secret values are written to{" "}
            <code>~/.aws/credentials</code> and never returned by the API.
          </p>
          {canManage ? (
            <button className="button primary" type="button" onClick={openCreate}>
              Add AWS profile
            </button>
          ) : null}
        </div>
      ) : (
        <section className="panel">
          <div className="panel-head">
            <div>
              <h3>Profiles in ~/.aws</h3>
              <p className="panel-sub">
                Changes are picked up automatically by the daemon so active SSM
                tunnels, Secrets Manager credentials, IAM tokens, and OpenSearch
                SigV4 clients refresh without a restart.
              </p>
            </div>
            <span className="badge badge-muted">{profiles.length} profiles</span>
          </div>
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Profile</th>
                  <th>Access key ID</th>
                  <th>Region</th>
                  <th>Credentials</th>
                  <th>Config</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {profiles.map((profile) => (
                  <tr key={profile.name}>
                    <td>
                      <strong>{profile.name}</strong>
                    </td>
                    <td className="mono-text">
                      {profile.access_key_id || "—"}
                    </td>
                    <td>{profile.region || "—"}</td>
                    <td>
                      <span
                        className={`badge ${profile.has_secret_access_key ? "badge-ok" : "badge-muted"}`}
                      >
                        {profile.has_secret_access_key ? "Secret set" : "No secret"}
                      </span>{" "}
                      <span
                        className={`badge ${profile.has_session_token ? "badge-ok" : "badge-muted"}`}
                      >
                        {profile.has_session_token ? "Session token" : "No token"}
                      </span>
                    </td>
                    <td>
                      <div className="cell-sub">
                        output: {profile.output || "—"}
                      </div>
                      <div className="cell-sub">
                        sts: {profile.sts_regional_endpoints || "—"}
                      </div>
                    </td>
                    <td>
                      {canManage ? (
                        <div className="row-actions">
                          <button
                            className="button small"
                            type="button"
                            onClick={() => openEdit(profile)}
                          >
                            Edit
                          </button>
                          <button
                            className="button small danger"
                            type="button"
                            disabled={deleting === profile.name}
                            onClick={() => void onDelete(profile)}
                          >
                            {deleting === profile.name ? "Deleting…" : "Delete"}
                          </button>
                        </div>
                      ) : null}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}

      {showModal ? (
        <Modal
          title={editing ? `Edit AWS profile ${editing.name}` : "Add AWS profile"}
          subtitle="Saved to ~/.aws/credentials and ~/.aws/config inside this container."
          onClose={closeModal}
          footer={
            <>
              <button
                className="button"
                type="button"
                disabled={saving}
                onClick={closeModal}
              >
                Cancel
              </button>
              <button
                className="button primary"
                type="submit"
                form="aws-profile-form"
                disabled={saving}
              >
                {saving ? "Saving…" : editing ? "Save changes" : "Add profile"}
              </button>
            </>
          }
        >
          <form
            id="aws-profile-form"
            className="form-stack"
            onSubmit={(event) => void onSubmit(event)}
          >
            <div
              className="segmented"
              role="group"
              aria-label="AWS profile input mode"
            >
              <button
                type="button"
                className={inputMode === "paste" ? "active" : ""}
                onClick={() => {
                  setInputMode("paste");
                  setFormError("");
                }}
              >
                Paste credentials
              </button>
              <button
                type="button"
                className={inputMode === "manual" ? "active" : ""}
                onClick={() => {
                  setInputMode("manual");
                  setFormError("");
                }}
              >
                Individual inputs
              </button>
            </div>

            {inputMode === "paste" ? (
              <label className="field">
                <span>Paste AWS credentials</span>
                <textarea
                  className="os-textarea"
                  rows={8}
                  value={pasteText}
                  disabled={saving}
                  spellCheck={false}
                  placeholder={`[your-profile-name]\naws_access_key_id=...\naws_secret_access_key=...\naws_session_token=...`}
                  onChange={(event) => setPasteText(event.target.value)}
                />
                <small>
                  The <code>[section]</code> name becomes the profile name in{" "}
                  <code>~/.aws/credentials</code>; existing profiles with the same
                  name are updated. You can paste multiple sections at once.
                  {editing ? (
                    <> When editing, the section name must be <code>[{editing.name}]</code> or omit the header.</>
                  ) : null}
                </small>
              </label>
            ) : (
              <div className="form-grid">
                <label className="field">
                  <span>
                    Profile name <em>*</em>
                  </span>
                  <input
                    value={form.name}
                    disabled={Boolean(editing) || saving}
                    placeholder="prod"
                    onChange={(event) => update("name", event.target.value)}
                  />
                  <small>
                    {editing
                      ? "Profile names are immutable while editing."
                      : "The name referenced by connection profiles, e.g. prod."}
                  </small>
                </label>
                <label className="field">
                  <span>
                    Access key ID {!editing ? <em>*</em> : null}
                  </span>
                  <input
                    value={form.accessKeyID}
                    disabled={saving}
                    placeholder="AKIA..."
                    autoComplete="off"
                    onChange={(event) =>
                      update("accessKeyID", event.target.value)
                    }
                  />
                </label>
                <label className="field">
                  <span>
                    Secret access key {!editing ? <em>*</em> : null}
                  </span>
                  <input
                    type="password"
                    value={form.secretAccessKey}
                    disabled={saving}
                    placeholder={editing ? "Leave blank to keep existing" : ""}
                    autoComplete="new-password"
                    onChange={(event) =>
                      update("secretAccessKey", event.target.value)
                    }
                  />
                  <small>
                    {editing
                      ? "Leave blank to keep the currently stored secret."
                      : "Stored in ~/.aws/credentials with 0600 permissions."}
                  </small>
                </label>
                <label className="field">
                  <span>Session token</span>
                  <input
                    type="password"
                    value={form.sessionToken}
                    disabled={saving || form.clearSessionToken}
                    placeholder={
                      editing && editing.has_session_token
                        ? "Leave blank to keep existing"
                        : "Optional"
                    }
                    autoComplete="new-password"
                    onChange={(event) =>
                      update("sessionToken", event.target.value)
                    }
                  />
                  {editing && editing.has_session_token ? (
                    <label className="check-field">
                      <input
                        type="checkbox"
                        checked={form.clearSessionToken}
                        disabled={saving}
                        onChange={(event) => {
                          update("clearSessionToken", event.target.checked);
                          if (event.target.checked) update("sessionToken", "");
                        }}
                      />
                      <span>Remove existing session token</span>
                    </label>
                  ) : null}
                </label>
                <label className="field">
                  <span>Default region</span>
                  <input
                    value={form.region}
                    disabled={saving}
                    placeholder="us-east-1"
                    onChange={(event) => update("region", event.target.value)}
                  />
                </label>
                <label className="field">
                  <span>Output format</span>
                  <input
                    value={form.output}
                    disabled={saving}
                    placeholder="json"
                    onChange={(event) => update("output", event.target.value)}
                  />
                </label>
                <label className="field">
                  <span>STS regional endpoints</span>
                  <input
                    value={form.stsRegionalEndpoints}
                    disabled={saving}
                    placeholder="regional"
                    onChange={(event) =>
                      update("stsRegionalEndpoints", event.target.value)
                    }
                  />
                </label>
              </div>
            )}
            {formError ? (
              <div className="form-message error" role="alert">
                {formError}
              </div>
            ) : null}
          </form>
        </Modal>
      ) : null}
    </section>
  );
}
