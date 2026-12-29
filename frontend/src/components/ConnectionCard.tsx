import { Link } from "react-router-dom";
import type { Profile, ProfileEntry } from "../types";

export function isOpenSearchProfile(profile: Profile | undefined): boolean {
  return (profile?.connection.engine || "postgres").toLowerCase() === "opensearch";
}

export function deploymentLabel(value: string | undefined): string {
  switch (value) {
    case "aws_service":
      return "AWS OpenSearch Service";
    case "aws_serverless":
      return "AWS OpenSearch Serverless";
    default:
      return "Self-managed OpenSearch";
  }
}

export function providerLabel(entry: ProfileEntry): string {
  if (isOpenSearchProfile(entry.profile)) {
    switch (entry.profile.connection.auth_type) {
      case "basic":
        return "Basic auth";
      case "api_key":
        return entry.has_inline_secret ? "API key (stored)" : "API key";
      case "aws_sigv4":
        return "AWS SigV4";
      default:
        return "No authentication";
    }
  }
  if (entry.profile.credentials.provider === "inline") {
    return entry.has_inline_secret ? "Inline secret" : "Environment reference";
  }
  if (entry.profile.credentials.provider === "aws_secrets_manager") {
    return "Secrets Manager";
  }
  if (entry.profile.credentials.provider === "aws_iam") {
    return "AWS IAM";
  }
  return entry.profile.credentials.provider || "Unknown";
}

export function transportLabel(entry: ProfileEntry): string {
  if (isOpenSearchProfile(entry.profile)) {
    return deploymentLabel(entry.profile.connection.deployment_type);
  }
  return entry.profile.aws?.ssm_tunnel ? "AWS SSM tunnel" : "Direct TCP";
}

interface Props {
  entry: ProfileEntry;
  testing: boolean;
  removing: boolean;
  canManage: boolean;
  onTest: () => void;
  onDelete: () => void;
}

export default function ConnectionCard({
  entry,
  testing,
  removing,
  canManage,
  onTest,
  onDelete,
}: Props) {
  const profile = entry.profile;
  const openSearch = isOpenSearchProfile(profile);
  const tunnel = openSearch ? undefined : profile.aws?.ssm_tunnel;
  const disabledTitle = canManage
    ? undefined
    : "Requires full connection access or an administrator role";
  return (
    <article className="connection-card">
      <div className="card-head">
        <div className="card-icon" aria-hidden="true">
          <svg viewBox="0 0 24 24">
            <ellipse cx="12" cy="6" rx="6.5" ry="2.5" />
            <path d="M5.5 6v12c0 1.4 2.9 2.5 6.5 2.5s6.5-1.1 6.5-2.5V6M5.5 12c0 1.4 2.9 2.5 6.5 2.5s6.5-1.1 6.5-2.5" />
          </svg>
        </div>
        <div className="card-title">
          <h2>
            <Link to={`/connections/${profile.id}`}>{profile.name}</Link>
          </h2>
          <p>
            {openSearch
              ? profile.connection.endpoint
              : `${profile.connection.database} · ${profile.connection.user || "no user"}`}
          </p>
        </div>
        <span className={`pill ${profile.allow_writes ? "write" : "read"}`}>
          {profile.allow_writes ? "Read/write" : "Read-only"}
        </span>
      </div>

      <dl className="card-details">
        <div>
          <dt>Endpoint</dt>
          <dd>
            {openSearch
              ? profile.connection.endpoint
              : `${profile.connection.host}:${profile.connection.port}`}
          </dd>
        </div>
        <div>
          <dt>Engine</dt>
          <dd>{openSearch ? "OpenSearch" : profile.connection.engine || "postgres"}</dd>
        </div>
        <div>
          <dt>Transport</dt>
          <dd>{transportLabel(entry)}</dd>
        </div>
        <div>
          <dt>Credentials</dt>
          <dd>{providerLabel(entry)}</dd>
        </div>
      </dl>

      {tunnel ? (
        <p className="card-note">
          SSM target <code>{tunnel.target}</code>
        </p>
      ) : null}

      <div className="card-actions">
        <Link className="button small" to={`/connections/${profile.id}`}>
          View
        </Link>
        <Link
          className={`button small${canManage ? "" : " disabled-link"}`}
          to={canManage ? `/connections/${profile.id}/edit` : `/connections/${profile.id}`}
          aria-disabled={!canManage}
          title={disabledTitle}
        >
          Edit
        </Link>
        <Link
          className={`button small${canManage ? "" : " disabled-link"}`}
          to={
            canManage
              ? `/connections/new?clone=${profile.id}`
              : `/connections/${profile.id}`
          }
          aria-disabled={!canManage}
          title={disabledTitle}
        >
          Clone
        </Link>
        <button
          className="button small"
          type="button"
          disabled={testing || !canManage}
          title={disabledTitle}
          onClick={onTest}
        >
          {testing ? "Testing…" : "Test"}
        </button>
        <button
          className="button small danger"
          type="button"
          disabled={!canManage || removing}
          title={disabledTitle}
          onClick={onDelete}
        >
          {removing ? "Removing…" : "Remove"}
        </button>
      </div>
    </article>
  );
}
