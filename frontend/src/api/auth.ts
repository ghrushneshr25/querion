import type { SessionResponse } from "../types";
import { apiGet, apiPost } from "./client";
import { normalizeSession } from "./normalize";

const sessionOptions = { skipAuthRedirect: true };

export async function getSession(): Promise<SessionResponse> {
  const data = await apiGet<unknown>("/api/v1/auth/session", sessionOptions);
  return normalizeSession(data);
}

/** Browser navigation URL that starts direct OIDC SSO via the BFF. */
export function ssoLoginUrl(): string {
  return "/auth/login";
}

export async function logout(): Promise<void> {
  await apiPost<unknown>("/auth/logout");
}

export interface AuthConfig {
  edition?: string;
  provider?: string;
  auth_mode?: string;
  allow_local_auth?: boolean;
  setup_required?: boolean;
  configured?: boolean;
  needs_setup?: boolean;
}

export interface AuthProvider {
  slug: string;
  name: string;
}

export async function getAuthConfig(): Promise<AuthConfig> {
  const data = await apiGet<unknown>("/auth/config", { skipAuthRedirect: true });
  return (data && typeof data === "object" ? data : {}) as AuthConfig;
}

export async function getAuthProviders(): Promise<AuthProvider[]> {
  const data = await apiGet<unknown>("/auth/providers", { skipAuthRedirect: true });
  const obj = data && typeof data === "object" ? (data as Record<string, unknown>) : {};
  const raw = Array.isArray(data)
    ? data
    : Array.isArray(obj.items)
      ? obj.items
      : Array.isArray(obj.providers)
        ? obj.providers
        : [];
  return raw
    .map((item) => {
      const r = item && typeof item === "object" ? (item as Record<string, unknown>) : {};
      const slug = String(r.slug ?? r.id ?? "").trim();
      const name = String(r.name ?? slug).trim();
      return slug ? { slug, name } : null;
    })
    .filter((item): item is AuthProvider => item !== null);
}

export async function localLogin(username: string, password: string): Promise<void> {
  await apiPost<unknown>("/auth/local/login", { username, password }, { skipAuthRedirect: true });
}
