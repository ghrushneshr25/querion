import { useState, type FormEvent } from "react";
import { formatDateTime } from "../format";
import {
  ACCESS_LEVELS,
  ACCESS_LEVEL_LABELS,
  type AccessGrant,
  type AccessLevel,
  type PrincipalType,
} from "../types";

export default function GrantEditor({
  grants,
  onChange,
  disabled = false,
}: {
  grants: AccessGrant[];
  onChange: (next: AccessGrant[]) => void;
  disabled?: boolean;
}) {
  const [principalType, setPrincipalType] = useState<PrincipalType>("user");
  const [principalId, setPrincipalId] = useState("");
  const [accessLevel, setAccessLevel] = useState<AccessLevel>("read");
  const [error, setError] = useState("");

  function updateGrant(index: number, patch: Partial<AccessGrant>) {
    onChange(
      grants.map((grant, current) => (current === index ? { ...grant, ...patch } : grant)),
    );
  }

  function removeGrant(index: number) {
    onChange(grants.filter((_, current) => current !== index));
  }

  function addGrant(event: FormEvent) {
    event.preventDefault();
    const id = principalId.trim();
    if (!id) {
      setError("Enter a user subject/username or service-account client ID.");
      return;
    }
    if (
      grants.some(
        (grant) =>
          grant.principal_type === principalType &&
          grant.principal_id.trim().toLowerCase() === id.toLowerCase(),
      )
    ) {
      setError("A grant for this principal already exists.");
      return;
    }
    setError("");
    onChange([
      ...grants,
      {
        principal_type: principalType,
        principal_id: id,
        access_level: accessLevel,
      },
    ]);
    setPrincipalId("");
  }

  return (
    <div className="grant-editor">
      {grants.length > 0 ? (
        <div className="table-wrap">
          <table className="data-table compact-table">
            <thead>
              <tr>
                <th>Principal type</th>
                <th>Principal</th>
                <th>Access level</th>
                <th>Granted</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {grants.map((grant, index) => (
                <tr key={index}>
                  <td>
                    <span
                      className={`badge ${
                        grant.principal_type === "user" ? "badge-info" : "badge-muted"
                      }`}
                    >
                      {grant.principal_type === "user" ? "User" : "Service account"}
                    </span>
                  </td>
                  <td>
                    <input
                      className="table-input"
                      value={grant.principal_id}
                      disabled={disabled}
                      aria-label="Principal"
                      placeholder={
                        grant.principal_type === "user"
                          ? "User subject / username"
                          : "Service account client ID"
                      }
                      onChange={(event) =>
                        updateGrant(index, { principal_id: event.target.value })
                      }
                    />
                  </td>
                  <td>
                    <select
                      className="table-input"
                      value={grant.access_level}
                      disabled={disabled}
                      aria-label="Access level"
                      onChange={(event) =>
                        updateGrant(index, {
                          access_level: event.target.value as AccessLevel,
                        })
                      }
                    >
                      {ACCESS_LEVELS.map((level) => (
                        <option key={level} value={level}>
                          {ACCESS_LEVEL_LABELS[level]}
                        </option>
                      ))}
                    </select>
                  </td>
                  <td className="nowrap">
                    {grant.granted_at ? formatDateTime(grant.granted_at) : "—"}
                  </td>
                  <td>
                    <button
                      className="button small danger"
                      type="button"
                      disabled={disabled}
                      onClick={() => removeGrant(index)}
                    >
                      Remove
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <p className="table-empty">
          No access grants yet. Default deny applies until a user or service account
          is granted access.
        </p>
      )}

      <form className="grant-add" onSubmit={addGrant}>
        <label className="field">
          <span>Principal type</span>
          <select
            value={principalType}
            disabled={disabled}
            onChange={(event) => setPrincipalType(event.target.value as PrincipalType)}
          >
            <option value="user">User (subject / username)</option>
            <option value="service_account">Service account (OAuth client ID)</option>
          </select>
        </label>
        <label className="field">
          <span>Principal</span>
          <input
            value={principalId}
            disabled={disabled}
            placeholder={
              principalType === "user"
                ? "User subject, username or email"
                : "Service account client ID"
            }
            onChange={(event) => setPrincipalId(event.target.value)}
          />
        </label>
        <label className="field">
          <span>Access level</span>
          <select
            value={accessLevel}
            disabled={disabled}
            onChange={(event) => setAccessLevel(event.target.value as AccessLevel)}
          >
            {ACCESS_LEVELS.map((level) => (
              <option key={level} value={level}>
                {ACCESS_LEVEL_LABELS[level]}
              </option>
            ))}
          </select>
        </label>
        <button className="button small" type="submit" disabled={disabled}>
          Add grant
        </button>
      </form>

      {error ? (
        <div className="form-message error" role="alert">
          {error}
        </div>
      ) : null}

      <p className="muted small">
        Admin role bypasses connection ACLs with implicit full access. Users and
        service accounts without a grant have no access (default deny). Read allows
        metadata and read queries, write adds DML when the connection allows writes,
        and full also allows connection management and retention overrides.
      </p>
    </div>
  );
}
