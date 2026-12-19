import type { AccessGrant } from "../types";
import { apiGet, apiPut } from "./client";
import { normalizeConnectionAccess } from "./normalize";

export async function getConnectionAccess(
  connectionId: string,
): Promise<AccessGrant[]> {
  const data = await apiGet<unknown>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/access`,
  );
  return normalizeConnectionAccess(data);
}

export async function putConnectionAccess(
  connectionId: string,
  grants: AccessGrant[],
): Promise<AccessGrant[]> {
  const payload = {
    grants: grants.map((grant) => ({
      principal_type: grant.principal_type,
      principal_id: grant.principal_id.trim(),
      access_level: grant.access_level,
    })),
  };
  const data = await apiPut<unknown>(
    `/api/v1/connections/${encodeURIComponent(connectionId)}/access`,
    payload,
  );
  const normalized = normalizeConnectionAccess(data);
  if (normalized.length > 0) return normalized;
  return grants.map((grant) => ({
    ...grant,
    principal_id: grant.principal_id.trim(),
  }));
}
