import { apiRequest, type ApiErrorBody } from "./client";

export type Storage = {
  /** The file system with the state of Redgres. Null when its size cannot be told. */
  disk: { total_bytes: number; free_bytes: number } | null;
  logs: {
    limit_mb: number;
    choices_mb: number[];
    /** Null when the helper that measures them does not answer. */
    used: { system_bytes: number; database_bytes: number } | null;
  };
  audit: {
    keep_days: number;
    choices_days: number[];
    max_events: number;
    events: number;
    oldest_at: string | null;
  };
};

/** `installed_at` is when Redgres came to this server. The audit log is older when it came from another one. */
export async function fetchStorage(init: RequestInit = {}) {
  return apiRequest<Partial<Storage> & { installed_at?: string } & ApiErrorBody>("/api/v1/storage", init);
}

/** A smaller number deletes records, so it takes the owner's password. */
export async function setLogLimit(limitMb: number, ownerPassword: string, csrf: string) {
  return put("logs", { limit_mb: limitMb }, ownerPassword, csrf);
}

export async function setAuditDays(keepDays: number, ownerPassword: string, csrf: string) {
  return put("audit", { keep_days: keepDays }, ownerPassword, csrf);
}

function put(what: "logs" | "audit", value: Record<string, number>, ownerPassword: string, csrf: string) {
  return apiRequest<ApiErrorBody>(`/api/v1/storage/${what}`, {
    method: "PUT",
    csrf,
    body: JSON.stringify(ownerPassword ? { ...value, owner_password: ownerPassword } : value),
  });
}
