import type { AccessLevel, Capability, SessionResponse } from "./types";

export const CONNECTION_SCOPES: ReadonlySet<Capability> = new Set<Capability>([
  "connection.read",
  "connection.execute_read",
  "connection.execute_write",
  "activity.read",
  "activity.query_text.read",
]);

export function roleSet(session: SessionResponse | null): Set<string> {
  const set = new Set<string>();
  for (const role of session?.roles ?? []) set.add(role.toLowerCase());
  for (const role of session?.actor.roles ?? []) set.add(role.toLowerCase());
  return set;
}

export function isAdminSession(session: SessionResponse | null): boolean {
  return roleSet(session).has("admin");
}

export function capabilitySet(session: SessionResponse | null): Set<string> {
  return new Set((session?.capabilities ?? []) as string[]);
}

export function resolveAccessLevel(
  session: SessionResponse | null,
  connectionOverrides: Record<string, AccessLevel>,
  connectionId: string,
): AccessLevel | "none" {
  if (!session) return "none";
  if (isAdminSession(session)) return "full";
  const level =
    connectionOverrides[connectionId] ?? session.connection_access?.[connectionId];
  if (level === "read" || level === "write" || level === "full") return level;
  return "none";
}

export function canCapability(
  session: SessionResponse | null,
  connectionOverrides: Record<string, AccessLevel>,
  capability: Capability,
  connectionId?: string,
): boolean {
  if (!session || !capabilitySet(session).has(capability)) return false;
  if (!connectionId || isAdminSession(session) || !CONNECTION_SCOPES.has(capability)) {
    return true;
  }
  const level = resolveAccessLevel(session, connectionOverrides, connectionId);
  if (capability === "connection.execute_write") {
    return level === "write" || level === "full";
  }
  return level !== "none";
}

export function canEditConnection(
  session: SessionResponse | null,
  connectionOverrides: Record<string, AccessLevel>,
  connectionId: string,
): boolean {
  if (!session) return false;
  if (isAdminSession(session)) return true;
  return (
    resolveAccessLevel(session, connectionOverrides, connectionId) === "full" ||
    capabilitySet(session).has("connection.manage")
  );
}
