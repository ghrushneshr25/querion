import type {
  AWSProfile,
  AWSProfileInput,
  AWSProfileImportResponse,
  AWSProfileListResponse,
  AWSProfileResponse,
  AWSProfileDeleteResponse,
} from "../types";
import { apiDelete, apiGet, apiPost, apiPut } from "./client";

export async function listAWSProfiles(): Promise<AWSProfile[]> {
  const out = await apiGet<AWSProfileListResponse>("/api/v1/aws/profiles");
  return out.profiles ?? out.items ?? [];
}

export function createAWSProfile(
  input: AWSProfileInput,
): Promise<AWSProfileResponse> {
  return apiPost<AWSProfileResponse>("/api/v1/aws/profiles", input);
}

export function updateAWSProfile(
  name: string,
  input: AWSProfileInput,
): Promise<AWSProfileResponse> {
  return apiPut<AWSProfileResponse>(
    `/api/v1/aws/profiles/${encodeURIComponent(name)}`,
    input,
  );
}

export function deleteAWSProfile(
  name: string,
): Promise<AWSProfileDeleteResponse> {
  return apiDelete<AWSProfileDeleteResponse>(
    `/api/v1/aws/profiles/${encodeURIComponent(name)}`,
  );
}

export function importAWSProfileCredentials(
  credentialsINI: string,
  name?: string,
): Promise<AWSProfileImportResponse> {
  const payload: { credentials_ini: string; name?: string } = {
    credentials_ini: credentialsINI,
  };
  if (name) payload.name = name;
  return apiPost<AWSProfileImportResponse>(
    "/api/v1/aws/profiles/import",
    payload,
  );
}
