import { apiRequest, type ApiErrorBody } from "./client";

export const keyTypes = ["string", "hash", "list", "set", "zset", "stream"] as const;

export type KeyGroup = {
  /** With its closing colon, such as `storefront:session:`. */
  prefix: string;
  count: number;
  deeper: boolean;
  printable?: boolean;
};

export type KeyGroups = {
  prefix: string;
  groups: KeyGroup[];
  /** Keys directly below the prefix, without a further colon. */
  single: number;
  scanned: number;
  db_size: number;
  complete: boolean;
};

export type KeyItem = {
  /** Stands for the raw name, which can hold any bytes. */
  id: string;
  name: string;
  printable: boolean;
  type: string;
  ttl_ms: number | null;
  size_bytes: number | null;
  length: number | null;
  preview: string | null;
};

export type KeyEntry = {
  field: string | null;
  value: string;
  cut: boolean;
  printable: boolean;
};

export type KeyValue = {
  key: KeyItem;
  text: string | null;
  cut?: boolean;
  printable?: boolean;
  entries: KeyEntry[] | null;
  cursor: string;
};

export type KeyChange =
  | { op: "set"; field?: string; value: string; expected?: string }
  | { op: "remove"; field: string; expected?: string };

const base = "/api/v1/redis/keys";

function query(params: Record<string, string | number | undefined>): string {
  const search = new URLSearchParams();
  for (const [name, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") {
      search.set(name, String(value));
    }
  }
  const text = search.toString();
  return text === "" ? "" : `?${text}`;
}

export async function fetchKeyGroups(prefix: string, init: RequestInit = {}) {
  return apiRequest<Partial<KeyGroups> & ApiErrorBody>(`${base}/groups${query({ prefix })}`, init);
}

export async function fetchKeys(
  params: { prefix?: string; q?: string; type?: string; cursor?: string; limit?: number },
  init: RequestInit = {},
) {
  return apiRequest<{ keys?: KeyItem[]; cursor?: string } & ApiErrorBody>(`${base}${query(params)}`, init);
}

export async function fetchKeyValue(id: string, cursor: string, init: RequestInit = {}) {
  return apiRequest<Partial<KeyValue> & ApiErrorBody>(`${base}/value${query({ id, cursor })}`, init);
}

/** `type` is the type that was read: the server refuses a key that was replaced. */
export async function changeKeyValue(
  id: string,
  type: string,
  changes: KeyChange[],
  ownerPassword: string,
  csrf: string,
  init: RequestInit = {},
) {
  return apiRequest<ApiErrorBody>(`${base}/value`, {
    ...init,
    method: "PATCH",
    csrf,
    body: JSON.stringify({ id, type, owner_password: ownerPassword, changes }),
  });
}

export async function changeKeyExpiry(
  id: string,
  ttlSeconds: number | null,
  ownerPassword: string,
  csrf: string,
  init: RequestInit = {},
) {
  return apiRequest<ApiErrorBody>(`${base}/expiry`, {
    ...init,
    method: "PATCH",
    csrf,
    body: JSON.stringify({ id, owner_password: ownerPassword, ttl_seconds: ttlSeconds }),
  });
}

export async function deleteKeys(ids: string[], ownerPassword: string, csrf: string, init: RequestInit = {}) {
  return apiRequest<{ deleted?: number } & ApiErrorBody>(base, {
    ...init,
    method: "DELETE",
    csrf,
    body: JSON.stringify({ ids, owner_password: ownerPassword }),
  });
}
