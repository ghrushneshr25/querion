import type {
  Profile,
  ReloadApply,
  SavedResponse,
  StateResponse,
  TestResult,
} from "./types";

export class APIError extends Error {
  status: number;
  data: unknown;

  constructor(message: string, status: number, data: unknown) {
    super(message);
    this.name = "APIError";
    this.status = status;
    this.data = data;
  }
}

async function api<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  headers.set("X-Querion-UI", "1");
  if (init.body) headers.set("Content-Type", "application/json");
  const response = await fetch(path, {
    credentials: "same-origin",
    ...init,
    headers,
  });
  const text = await response.text();
  let data: unknown = {};
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { error: text };
    }
  }
  if (!response.ok) {
    const message =
      typeof data === "object" && data !== null && "error" in data
        ? String((data as { error: unknown }).error)
        : response.statusText || "request failed";
    throw new APIError(message, response.status, data);
  }
  return data as T;
}

export function getState(): Promise<StateResponse> {
  return api<StateResponse>("/api/state");
}

export function testDraft(profile: Profile): Promise<TestResult> {
  return api<TestResult>("/api/test", {
    method: "POST",
    body: JSON.stringify({ profile }),
  });
}

export function testSaved(profileId: string): Promise<TestResult> {
  return api<TestResult>("/api/test", {
    method: "POST",
    body: JSON.stringify({ profile_id: profileId }),
  });
}

export function saveProfile(
  profile: Profile,
  expectedRevision: string,
  profileId?: string,
): Promise<SavedResponse> {
  if (profileId) {
    return api<SavedResponse>("/api/connections/update", {
      method: "POST",
      body: JSON.stringify({
        expected_revision: expectedRevision,
        profile_id: profileId,
        profile,
      }),
    });
  }
  return api<SavedResponse>("/api/connections", {
    method: "POST",
    body: JSON.stringify({
      expected_revision: expectedRevision,
      profile,
    }),
  });
}

export function deleteProfile(
  profileId: string,
  expectedRevision: string,
): Promise<SavedResponse> {
  return api<SavedResponse>("/api/connections/delete", {
    method: "POST",
    body: JSON.stringify({
      expected_revision: expectedRevision,
      profile_id: profileId,
    }),
  });
}

export function applyChanges(
  revision: string,
  contentHash: string,
): Promise<ReloadApply> {
  return api<ReloadApply>("/api/apply", {
    method: "POST",
    body: JSON.stringify({ revision, content_hash: contentHash }),
  });
}
