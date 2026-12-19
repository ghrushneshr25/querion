import type { PlatformSettings, PlatformStatus } from "../types";
import { apiGet, apiPut } from "./client";
import { asRecord, normalizeSettings } from "./normalize";

export async function getSettings(): Promise<PlatformSettings> {
  const data = await apiGet<unknown>("/api/v1/platform/settings");
  return normalizeSettings(data);
}

export async function updateSettings(
  patch: Partial<PlatformSettings>,
): Promise<PlatformSettings> {
  const data = await apiPut<unknown>("/api/v1/platform/settings", patch);
  const root = asRecord(data);
  const source = asRecord(root.settings ?? root);
  const keys = [
    "default_retention_days",
    "slow_query_threshold_ms",
    "query_text_mode",
    "audit_failure_policy",
  ];
  if (keys.some((key) => key in source)) {
    return normalizeSettings(data);
  }
  return getSettings();
}

export async function getPlatformStatus(): Promise<PlatformStatus> {
  const data = await apiGet<unknown>("/api/v1/platform/status");
  const obj = asRecord(data);
  const inner =
    obj.status && typeof obj.status === "object" ? asRecord(obj.status) : obj;
  return inner as PlatformStatus;
}
