import type { IntegrationCatalogResponse } from "../types";
import { apiGet } from "./client";

/** Common integration catalog + declarative connection form schema. */
export function getIntegrations(): Promise<IntegrationCatalogResponse> {
  return apiGet<IntegrationCatalogResponse>("/api/integrations");
}
