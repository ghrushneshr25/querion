import { apiGet, apiPost, apiRequest } from "./client";
import type {
  OpenSearchAuditRecord,
  OpenSearchCapabilities,
  OpenSearchOperationInfo,
  OpenSearchOperationResponse,
  Profile,
  TestResult,
} from "../types";

function connectionPath(id: string): string {
  return `/api/connections/${encodeURIComponent(id)}`;
}

export function getOpenSearchConnection(id: string): Promise<Profile> {
  return apiGet<Profile>(connectionPath(id));
}

export function updateOpenSearchConnection(
  id: string,
  patch: Record<string, unknown>,
): Promise<Profile> {
  return apiRequest<Profile>(connectionPath(id), {
    method: "PATCH",
    body: JSON.stringify(patch),
  });
}

export function testOpenSearchConnection(id: string): Promise<TestResult> {
  return apiPost<TestResult>(`${connectionPath(id)}/test`, {});
}

export function getOpenSearchCapabilities(
  id: string,
): Promise<OpenSearchCapabilities> {
  return apiGet<OpenSearchCapabilities>(`${connectionPath(id)}/capabilities`);
}

export interface OpenSearchOperationRequest {
  params?: Record<string, string>;
  query?: Record<string, string>;
  body?: unknown;
  rawBody?: string;
}

export function executeOpenSearchOperation(
  id: string,
  operation: string,
  request: OpenSearchOperationRequest = {},
): Promise<OpenSearchOperationResponse> {
  const encodedOperation = operation
    .split("/")
    .map((part) => encodeURIComponent(part))
    .join("/");
  return apiPost<OpenSearchOperationResponse>(
    `${connectionPath(id)}/opensearch/${encodedOperation}`,
    {
      params: request.params,
      query: request.query,
      body: request.body,
      raw_body: request.rawBody,
    },
  );
}

export function getOpenSearchOperations(
  id: string,
): Promise<{ operations: OpenSearchOperationInfo[] }> {
  return apiGet(`${connectionPath(id)}/operations`);
}

export function getOpenSearchAudit(
  id: string,
  limit = 100,
): Promise<{ items: OpenSearchAuditRecord[]; events: OpenSearchAuditRecord[] }> {
  return apiGet(`${connectionPath(id)}/audit?limit=${limit}`);
}
