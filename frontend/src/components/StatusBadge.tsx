import { formatStatusLabel } from "../format";

export type BadgeTone = "ok" | "warn" | "danger" | "muted" | "info";

export function toneForStatus(status?: string | null): BadgeTone {
  switch ((status ?? "").toLowerCase()) {
    case "success":
    case "ok":
    case "active":
    case "enabled":
    case "healthy":
    case "online":
    case "up":
      return "ok";
    case "failure":
    case "failed":
    case "error":
    case "denied":
    case "revoked":
    case "disabled":
    case "unhealthy":
    case "offline":
    case "down":
      return "danger";
    case "in_progress":
    case "running":
    case "pending":
    case "timeout":
    case "timed_out":
    case "expired":
    case "locked":
    case "cancelled":
    case "canceled":
    case "degraded":
      return "warn";
    case "info":
      return "info";
    default:
      return "muted";
  }
}

export default function StatusBadge({
  status,
  label,
  tone,
}: {
  status?: string | null;
  label?: string;
  tone?: BadgeTone;
}) {
  const resolvedTone = tone ?? toneForStatus(status);
  return (
    <span className={`badge badge-${resolvedTone}`}>
      {label ?? formatStatusLabel(status)}
    </span>
  );
}
