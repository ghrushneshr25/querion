import { useMemo, useState, type FormEvent } from "react";
import {
  createRole,
  errorMessage,
  getRoles,
  getScopes,
  updateRole,
} from "../api";
import { useAuth } from "../auth/AuthContext";
import Modal from "../components/Modal";
import {
  ErrorBanner,
  ForbiddenState,
  LoadingCard,
} from "../components/States";
import { useApp } from "../context";
import { useAsyncData } from "../hooks";
import {
  SCOPE_CATALOG,
  type Role,
  type RoleInput,
  type ScopeInfo,
} from "../types";
import { APP_VERSION } from "../version";

interface RoleFormState {
  originalName: string | null;
  name: string;
  description: string;
  scopes: string[];
}

const EMPTY_FORM: RoleFormState = {
  originalName: null,
  name: "",
  description: "",
  scopes: [],
};

function validateRoleName(name: string): string | null {
  const trimmed = name.trim();
  if (!trimmed) return "Role name is required.";
  if (!/^[a-zA-Z0-9][a-zA-Z0-9_-]*$/.test(trimmed)) {
    return "Use letters, numbers, underscores or hyphens (starting with a letter or number).";
  }
  return null;
}

export default function RolesPage() {
  const { can } = useAuth();
  const { notify } = useApp();
  const canManage = can("roles.manage") || can("platform.manage");
  const query = useAsyncData(async () => {
    const [roles, scopes] = await Promise.all([
      getRoles(),
      getScopes().catch(() => [] as ScopeInfo[]),
    ]);
    return { roles, scopes };
  }, []);
  const [form, setForm] = useState<RoleFormState | null>(null);
  const [saving, setSaving] = useState(false);
  const [formError, setFormError] = useState("");

  const catalog = useMemo<ScopeInfo[]>(() => {
    const map = new Map<string, ScopeInfo>();
    for (const scope of SCOPE_CATALOG) map.set(scope.name, scope);
    for (const scope of query.data?.scopes ?? []) {
      const existing = map.get(scope.name);
      map.set(scope.name, {
        name: scope.name,
        description: scope.description ?? existing?.description,
      });
    }
    for (const role of query.data?.roles ?? []) {
      for (const scope of role.scopes) {
        if (!map.has(scope)) map.set(scope, { name: scope });
      }
    }
    if (form) {
      for (const scope of form.scopes) {
        if (!map.has(scope)) map.set(scope, { name: scope });
      }
    }
    return Array.from(map.values());
  }, [query.data, form]);

  if (query.errorStatus === 403 && !query.data) {
    return (
      <section className="page">
        <ForbiddenState message="Viewing roles requires an authenticated administrator role." />
      </section>
    );
  }

  function openCreate() {
    setFormError("");
    setForm({ ...EMPTY_FORM, scopes: [] });
  }

  function openEdit(role: Role) {
    if (role.built_in) return;
    setFormError("");
    setForm({
      originalName: role.name,
      name: role.name,
      description: role.description,
      scopes: [...role.scopes],
    });
  }

  function closeForm() {
    if (saving) return;
    setForm(null);
    setFormError("");
  }

  function toggleScope(scope: string) {
    if (!form) return;
    setForm({
      ...form,
      scopes: form.scopes.includes(scope)
        ? form.scopes.filter((item) => item !== scope)
        : [...form.scopes, scope],
    });
  }

  async function onSubmit(event: FormEvent) {
    event.preventDefault();
    if (!form) return;
    const nameProblem = validateRoleName(form.name);
    if (nameProblem) {
      setFormError(nameProblem);
      return;
    }
    const input: RoleInput = {
      name: form.name.trim(),
      description: form.description.trim(),
      scopes: catalog
        .filter((scope) => form.scopes.includes(scope.name))
        .map((scope) => scope.name),
    };
    setSaving(true);
    setFormError("");
    try {
      if (form.originalName) {
        await updateRole(form.originalName, input);
        notify(`Role ${input.name} updated.`, "ok");
      } else {
        await createRole(input);
        notify(`Role ${input.name} created.`, "ok");
      }
      setForm(null);
      query.reload();
    } catch (err) {
      setFormError(errorMessage(err, "Could not save the role."));
    } finally {
      setSaving(false);
    }
  }

  const roles = query.data?.roles ?? [];

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <h2>Roles & Scopes</h2>
          <p>
            Querion authorizes dashboard users with database-backed roles and scopes.
            SSO token roles (querion_roles claim) map to these role names; connection access is enforced
            separately through ACL grants.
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
          {canManage ? (
            <button className="button primary" type="button" onClick={openCreate}>
              New custom role
            </button>
          ) : null}
        </div>
      </div>

      {!canManage ? (
        <div className="form-message info">
          You can inspect roles and their scopes. Creating or editing roles requires
          the roles.manage or platform.manage scope.
        </div>
      ) : null}

      {query.error && query.errorStatus !== 403 ? (
        <ErrorBanner
          title="Could not load roles."
          message={query.error}
          onRetry={query.reload}
        />
      ) : null}

      {query.loading && !query.data ? (
        <LoadingCard label="Loading roles and scopes…" />
      ) : (
        <>
          <div className="role-cards">
            {roles.map((role) => (
              <article key={role.name} className="panel role-card">
                <div className="panel-head">
                  <div>
                    <h3 className="role-name">
                      {role.name}
                      <span
                        className={`badge ${
                          role.built_in ? "badge-muted" : "badge-info"
                        }`}
                      >
                        {role.built_in ? "Built-in" : "Custom"}
                      </span>
                    </h3>
                    <p className="panel-sub">
                      {role.description || "No description provided."}
                    </p>
                  </div>
                  {canManage && !role.built_in ? (
                    <button
                      className="button small"
                      type="button"
                      onClick={() => openEdit(role)}
                    >
                      Edit role
                    </button>
                  ) : null}
                </div>
                <div className="scope-chips">
                  {role.scopes.length > 0 ? (
                    role.scopes.map((scope) => (
                      <span key={scope} className="scope-chip" title={scope}>
                        {scope}
                      </span>
                    ))
                  ) : (
                    <span className="muted small">No scopes assigned.</span>
                  )}
                </div>
                {role.built_in ? (
                  <p className="muted small role-note">
                    {`Built-in roles are seeded by Querion and cannot be edited in v${APP_VERSION}.`}
                  </p>
                ) : null}
              </article>
            ))}
          </div>

          {roles.length === 0 && !query.loading ? (
            <div className="empty-state">
              <h3>No roles returned</h3>
              <p>The platform did not return any roles.</p>
            </div>
          ) : null}

          <section className="panel">
            <div className="panel-head">
              <div>
                <h3>Scope catalog</h3>
                <p className="panel-sub">
                  Backend endpoints enforce these scopes; UI controls follow the
                  capabilities returned by the session API.
                </p>
              </div>
            </div>
            <div className="scope-catalog">
              {catalog.map((scope) => (
                <div key={scope.name} className="scope-catalog-item">
                  <code>{scope.name}</code>
                  <span>{scope.description || "Custom or API-provided scope."}</span>
                </div>
              ))}
            </div>
          </section>
        </>
      )}

      {form ? (
        <Modal
          title={form.originalName ? `Edit role ${form.originalName}` : "Create custom role"}
          subtitle="Assign the Querion scopes this role grants. Changes are audited and take effect on the next session refresh."
          onClose={closeForm}
          size="wide"
          footer={
            <>
              <button
                className="button"
                type="button"
                disabled={saving}
                onClick={closeForm}
              >
                Cancel
              </button>
              <button
                className="button primary"
                type="submit"
                form="role-form"
                disabled={saving}
              >
                {saving ? "Saving…" : form.originalName ? "Save role" : "Create role"}
              </button>
            </>
          }
        >
          <form id="role-form" className="form-stack" onSubmit={(event) => void onSubmit(event)}>
            <div className="form-grid">
              <label className="field">
                <span>Role name</span>
                <input
                  value={form.name}
                  disabled={saving}
                  placeholder="analyst"
                  autoComplete="off"
                  onChange={(event) => setForm({ ...form, name: event.target.value })}
                />
                <small>
                  Matches the SSO role name mapped to this Querion role. Renaming
                  updates the role key sent to the backend.
                </small>
              </label>
              <label className="field">
                <span>Description</span>
                <input
                  value={form.description}
                  disabled={saving}
                  placeholder="What this role is for"
                  onChange={(event) =>
                    setForm({ ...form, description: event.target.value })
                  }
                />
              </label>
            </div>

            <div className="scope-picker">
              <div className="panel-head">
                <div>
                  <h4>Scopes</h4>
                  <p className="panel-sub">
                    {form.scopes.length} selected. Select every scope the role should
                    grant.
                  </p>
                </div>
                <div className="row-actions">
                  <button
                    className="button small"
                    type="button"
                    disabled={saving}
                    onClick={() =>
                      setForm({ ...form, scopes: catalog.map((scope) => scope.name) })
                    }
                  >
                    Select all
                  </button>
                  <button
                    className="button small"
                    type="button"
                    disabled={saving}
                    onClick={() => setForm({ ...form, scopes: [] })}
                  >
                    Clear
                  </button>
                </div>
              </div>
              <div className="scope-options">
                {catalog.map((scope) => (
                  <label key={scope.name} className="check-field scope-option">
                    <input
                      type="checkbox"
                      checked={form.scopes.includes(scope.name)}
                      disabled={saving}
                      onChange={() => toggleScope(scope.name)}
                    />
                    <span>
                      <code>{scope.name}</code>
                      {scope.description ? <small>{scope.description}</small> : null}
                    </span>
                  </label>
                ))}
              </div>
            </div>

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
