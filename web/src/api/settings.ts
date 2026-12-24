import { apiRequest, type ApiErrorBody } from "./client";

/** What the console may change. Each kind starts turned off. */
export type ChangeKind =
  | "postgres_row_edit"
  | "postgres_row_delete"
  | "postgres_truncate"
  | "postgres_drop"
  | "redis_key_edit"
  | "redis_key_delete";

export type ChangeSwitch = {
  name: ChangeKind;
  allowed: boolean;
  /** `server` when an environment variable decides it, so the console cannot. */
  set_by: "console" | "server";
};

export async function fetchChangeSwitches(init: RequestInit = {}) {
  return apiRequest<{ switches?: ChangeSwitch[] } & ApiErrorBody>("/api/v1/settings/changes", init);
}

export async function setChangeSwitch(
  name: ChangeKind,
  allowed: boolean,
  ownerPassword: string,
  csrf: string,
  init: RequestInit = {},
) {
  return apiRequest<{ switch?: ChangeSwitch } & ApiErrorBody>(`/api/v1/settings/changes/${name}`, {
    ...init,
    method: "PUT",
    csrf,
    body: JSON.stringify(allowed ? { allowed, owner_password: ownerPassword } : { allowed }),
  });
}
