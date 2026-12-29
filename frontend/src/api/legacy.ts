import type {
  Profile,
  ReloadApply,
  SavedResponse,
  StateResponse,
  TestResult,
} from "../types";
import { apiGet, apiPost } from "./client";

/* Legacy v0.1 connection endpoints kept working with session auth. */

export function getState(): Promise<StateResponse> {
  return apiGet<StateResponse>("/api/state");
}

export function testDraft(
  profile: Profile,
  cloneFrom?: string,
): Promise<TestResult> {
  return apiPost<TestResult>(
    "/api/test",
    cloneFrom ? { profile, clone_from: cloneFrom } : { profile },
  );
}

export function testSaved(profileId: string): Promise<TestResult> {
  return apiPost<TestResult>("/api/test", { profile_id: profileId });
}

export function saveProfile(
  profile: Profile,
  expectedRevision: string,
  profileId?: string,
  cloneFrom?: string,
): Promise<SavedResponse> {
  if (profileId) {
    return apiPost<SavedResponse>("/api/connections/update", {
      expected_revision: expectedRevision,
      profile_id: profileId,
      profile,
    });
  }
  return apiPost<SavedResponse>("/api/connections", {
    expected_revision: expectedRevision,
    profile,
    ...(cloneFrom ? { clone_from: cloneFrom } : {}),
  });
}

export function deleteProfile(
  profileId: string,
  expectedRevision: string,
): Promise<SavedResponse> {
  return apiPost<SavedResponse>("/api/connections/delete", {
    expected_revision: expectedRevision,
    profile_id: profileId,
  });
}

export function applyChanges(
  revision: string,
  contentHash: string,
): Promise<ReloadApply> {
  return apiPost<ReloadApply>("/api/apply", {
    revision,
    content_hash: contentHash,
  });
}
