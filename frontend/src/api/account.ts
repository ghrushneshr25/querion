import { apiDelete, apiGet, apiPost } from "./client";

export interface MCPCredential {
  id: string;
  label: string;
  client_id: string;
  client_secret?: string;
  created_at?: string;
  expires_at?: string | null;
  revoked_at?: string | null;
  last_used_at?: string | null;
}

function normalize(raw: unknown): MCPCredential {
  const r = raw && typeof raw === "object" ? (raw as Record<string, unknown>) : {};
  return {
    id: String(r.id ?? ""),
    label: String(r.label ?? ""),
    client_id: String(r.client_id ?? r.clientId ?? ""),
    client_secret:
      typeof r.client_secret === "string"
        ? r.client_secret
        : typeof r.clientSecret === "string"
          ? r.clientSecret
          : undefined,
    created_at: typeof r.created_at === "string" ? r.created_at : undefined,
    expires_at: typeof r.expires_at === "string" ? r.expires_at : null,
    revoked_at: typeof r.revoked_at === "string" ? r.revoked_at : null,
    last_used_at: typeof r.last_used_at === "string" ? r.last_used_at : null,
  };
}

export async function getMCPCredentials(): Promise<MCPCredential[]> {
  const data = await apiGet<unknown>("/api/v1/account/mcp-credentials");
  const obj = data && typeof data === "object" ? (data as Record<string, unknown>) : {};
  const list = Array.isArray(data)
    ? data
    : Array.isArray(obj.items)
      ? obj.items
      : Array.isArray(obj.credentials)
        ? obj.credentials
        : [];
  return list.map(normalize).filter((c) => c.id !== "");
}

export async function createMCPCredential(
  label: string,
  expiresInDays?: number,
): Promise<MCPCredential> {
  const data = await apiPost<unknown>("/api/v1/account/mcp-credentials", {
    label,
    expires_in_days: expiresInDays && expiresInDays > 0 ? expiresInDays : undefined,
  });
  return normalize(data);
}

export async function revokeMCPCredential(id: string): Promise<void> {
  await apiDelete<unknown>(`/api/v1/account/mcp-credentials/${encodeURIComponent(id)}`);
}
