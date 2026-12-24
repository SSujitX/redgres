import { apiRequest, errorMessage, type ApiErrorBody } from "./client";

export { errorMessage };

export type ApiKey = {
  id: string;
  name: string;
  /** Its first characters, which do not open anything. */
  prefix: string;
  capabilities: string[];
  created_at: string;
  expires_at: string;
  last_used_at: string | null;
  last_used_from: string | null;
  expired: boolean;
};

/** Where a client reaches this server. `https` is null until a domain is connected. */
export type ApiEndpoint = { https: string | null; loopback: string };

export type ApiKeyList = {
  keys: ApiKey[];
  limit: number;
  endpoint: ApiEndpoint;
  /** False when this page was opened without encryption: then no key can be made. */
  secure: boolean;
};

export type NewApiKey = { name: string; capabilities: string[]; expires_in_days: number; owner_password: string };

export function fetchApiKeys(signal?: AbortSignal) {
  return apiRequest<Partial<ApiKeyList> & ApiErrorBody>("/api/v1/api-keys", { method: "GET", signal });
}

export function createApiKey(csrf: string, key: NewApiKey) {
  return apiRequest<{ key?: ApiKey; secret?: string } & ApiErrorBody>("/api/v1/api-keys", {
    method: "POST",
    csrf,
    body: JSON.stringify(key),
  });
}

export function deleteApiKey(csrf: string, id: string) {
  return apiRequest<ApiErrorBody>(`/api/v1/api-keys/${encodeURIComponent(id)}`, { method: "DELETE", csrf });
}

export const openApiPath = "/api/v1/openapi.json";

export function fetchOpenApi(signal?: AbortSignal) {
  return apiRequest<unknown>(openApiPath, { method: "GET", signal });
}
