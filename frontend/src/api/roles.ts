import type { Role, RoleInput, ScopeInfo } from "../types";
import { apiGet, apiPost, apiPut } from "./client";
import {
  asRecord,
  normalizeRole,
  normalizeScope,
  pickArray,
  toListResponse,
} from "./normalize";

export async function getRoles(): Promise<Role[]> {
  const data = await apiGet<unknown>("/api/v1/roles");
  return toListResponse<unknown>(data, ["items", "roles"]).items.map(normalizeRole);
}

export async function getScopes(): Promise<ScopeInfo[]> {
  const data = await apiGet<unknown>("/api/v1/scopes");
  let list = pickArray<unknown>(data, ["items", "scopes"]);
  if (list.length === 0) {
    const obj = asRecord(data);
    const scopesObj = obj.scopes;
    if (scopesObj && typeof scopesObj === "object" && !Array.isArray(scopesObj)) {
      list = Object.entries(asRecord(scopesObj)).map(([name, description]) => ({
        name,
        description: typeof description === "string" ? description : undefined,
      }));
    }
  }
  return list
    .map(normalizeScope)
    .filter((scope): scope is ScopeInfo => scope !== null);
}

export async function createRole(input: RoleInput): Promise<Role> {
  const payload = {
    name: input.name.trim(),
    description: input.description.trim(),
    scopes: input.scopes,
  };
  const data = await apiPost<unknown>("/api/v1/roles", payload);
  const obj = asRecord(data);
  return normalizeRole(obj.role ?? (Object.keys(obj).length ? obj : payload));
}

export async function updateRole(
  roleName: string,
  input: RoleInput,
): Promise<Role> {
  const payload = {
    name: input.name.trim(),
    description: input.description.trim(),
    scopes: input.scopes,
  };
  const data = await apiPut<unknown>(
    `/api/v1/roles/${encodeURIComponent(roleName)}`,
    payload,
  );
  const obj = asRecord(data);
  return normalizeRole(obj.role ?? (Object.keys(obj).length ? obj : payload));
}
