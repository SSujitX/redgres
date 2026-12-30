import { apiRequest, errorMessage, type ApiErrorBody } from "./client";
import type { UrlReach } from "./postgresAccess";

export type RedisStatusMetrics = {
  version: string;
  uptime_seconds: number;
  connected_clients: number;
  used_memory_bytes: number;
  max_memory_bytes: number;
  max_memory_policy?: string;
  ops_per_sec: number;
  db_size: number;
  latency_ms: number;
};

export type RedisStatusPayload = {
  state?: string;
  reason?: string;
  metrics?: RedisStatusMetrics;
  acl_persistence?: string;
  request_id?: string;
};

export async function fetchRedisStatus(init: RequestInit = {}) {
  return apiRequest<RedisStatusPayload & ApiErrorBody>("/api/v1/redis/status", init);
}

export type RedisAclUserListItem = {
  username?: string;
  enabled?: boolean;
  key_pattern?: string;
  preset?: string;
  protected?: boolean;
  rule_fidelity?: string;
};

export type RedisAclUsersPayload = {
  state?: string;
  users?: RedisAclUserListItem[];
  /** How many there are on all pages. Redgres before 1.6.3 did not say. */
  total?: number;
  truncated?: boolean;
  /** Where the next page begins. */
  next_cursor?: string;
  reason?: string;
  request_id?: string;
};

export type RedisAclUserDetail = RedisAclUserListItem & {
  queue_kind?: string;
  commands?: string[];
  categories?: string[];
  channels?: string[];
  /** Rules that somebody added outside of Redgres. Saving other permissions takes them away. */
  by_hand?: string[];
};

export type RedisAclUserDetailPayload = {
  state?: string;
  user?: RedisAclUserDetail;
  reason?: string;
  request_id?: string;
};

/** One page, 500 users at most, sorted by name. */
export async function fetchRedisUsers({ q = "", cursor = "" }: { q?: string; cursor?: string } = {}, init: RequestInit = {}) {
  const query = new URLSearchParams();
  if (q !== "") {
    query.set("q", q);
  }
  if (cursor !== "") {
    query.set("cursor", cursor);
  }
  const asked = query.toString();
  return apiRequest<RedisAclUsersPayload & ApiErrorBody>(`/api/v1/redis/users${asked && `?${asked}`}`, init);
}

export async function fetchRedisUser(username: string, init: RequestInit = {}) {
  return apiRequest<RedisAclUserDetailPayload & ApiErrorBody>(`/api/v1/redis/users/${encodeURIComponent(username)}`, init);
}

export type RedisCreateCredential = {
  username?: string;
  password?: string;
  one_time?: boolean;
  /** `containers` is missing where Redis is in no network for them. */
  urls?: { primary?: string; containers?: string; reach?: UrlReach };
};

export type RedisCreateUserPayload = {
  resource?: { type?: string; name?: string };
  user?: RedisAclUserListItem;
  credential?: RedisCreateCredential;
  acl_persisted?: boolean;
  request_id?: string;
};

export type RedisAclPreset = "app" | "cache-read-write" | "read-only" | "queue-worker" | "custom";
export type RedisAclQueueKind = "lists" | "streams" | "sorted-sets";

export type RedisCreateUserOptions = {
  preset: RedisAclPreset;
  queueKind?: RedisAclQueueKind;
  commands?: string[];
};

export async function createRedisUser(username: string, keyPattern: string, csrf: string, options: RedisCreateUserOptions, init: RequestInit = {}) {
  const body: {
    username: string;
    key_pattern: string;
    preset: RedisAclPreset;
    queue_kind?: RedisAclQueueKind;
    commands?: string[];
  } = {
    username,
    key_pattern: keyPattern,
    preset: options.preset,
  };
  if (options.preset === "queue-worker") {
    body.queue_kind = options.queueKind ?? "lists";
  }
  if (options.preset === "custom") {
    body.commands = options.commands ?? [];
  }
  return apiRequest<RedisCreateUserPayload & ApiErrorBody>("/api/v1/redis/users", {
    ...init,
    method: "POST",
    csrf,
    body: JSON.stringify(body),
  });
}

export type RedisToggleUserPayload = {
  user?: RedisAclUserDetail;
  acl_persisted?: boolean;
  /** Missing when none had to end, or when Redis did not do it. */
  connections_ended?: number;
  request_id?: string;
};

export async function enableRedisUser(username: string, csrf: string, init: RequestInit = {}) {
  return apiRequest<RedisToggleUserPayload & ApiErrorBody>(`/api/v1/redis/users/${encodeURIComponent(username)}/enable`, {
    ...init,
    method: "POST",
    csrf,
  });
}

export async function disableRedisUser(username: string, csrf: string, init: RequestInit = {}) {
  return apiRequest<RedisToggleUserPayload & ApiErrorBody>(`/api/v1/redis/users/${encodeURIComponent(username)}/disable`, {
    ...init,
    method: "POST",
    csrf,
  });
}

export type RedisRotateUserPayload = RedisCreateUserPayload & { connections_ended?: number };

export async function rotateRedisUser(username: string, csrf: string, endConnections: boolean, init: RequestInit = {}) {
  return apiRequest<RedisRotateUserPayload & ApiErrorBody>(`/api/v1/redis/users/${encodeURIComponent(username)}/credentials/rotate`, {
    ...init,
    method: "POST",
    csrf,
    body: JSON.stringify({ end_connections: endConnections }),
  });
}

export type RedisUserConnection = {
  username?: string;
  saved_credential?: { status?: string; reason?: string };
  masked_url?: string;
  masked_containers_url?: string;
  reach?: UrlReach;
  request_id?: string;
};

export async function fetchRedisUserConnection(username: string, init: RequestInit = {}) {
  return apiRequest<RedisUserConnection & ApiErrorBody>(`/api/v1/redis/users/${encodeURIComponent(username)}/connection`, init);
}

export type RedisRevealPayload = Pick<RedisCreateUserPayload, "resource" | "credential" | "request_id">;

export async function revealRedisUser(username: string, csrf: string, init: RequestInit = {}) {
  return apiRequest<RedisRevealPayload & ApiErrorBody>(`/api/v1/redis/users/${encodeURIComponent(username)}/connection/reveal`, {
    ...init,
    method: "POST",
    csrf,
  });
}

export type RedisPatchUserPayload = RedisToggleUserPayload;

export type RedisPatchUserOptions = {
  keyPattern: string;
  preset: RedisAclPreset;
  queueKind?: RedisAclQueueKind;
  commands?: string[];
  /** The rules added by hand that the owner has seen and lets go. */
  dropRules?: string[];
};

export async function patchRedisUser(username: string, csrf: string, options: RedisPatchUserOptions, init: RequestInit = {}) {
  const body: {
    key_pattern: string;
    preset: RedisAclPreset;
    queue_kind?: RedisAclQueueKind;
    commands?: string[];
    drop_rules?: string[];
  } = {
    key_pattern: options.keyPattern,
    preset: options.preset,
  };
  if (options.dropRules && options.dropRules.length > 0) {
    body.drop_rules = options.dropRules;
  }
  if (options.preset === "queue-worker") {
    body.queue_kind = options.queueKind ?? "lists";
  }
  if (options.preset === "custom") {
    body.commands = options.commands ?? [];
  }
  return apiRequest<RedisPatchUserPayload & ApiErrorBody>(`/api/v1/redis/users/${encodeURIComponent(username)}`, {
    ...init,
    method: "PATCH",
    csrf,
    body: JSON.stringify(body),
  });
}

export type RedisCommandGroup = { id?: string; commands?: string[] };

export type RedisCommandsPayload = {
  commands?: string[];
  /** The same commands in parts that belong together. */
  groups?: RedisCommandGroup[];
  request_id?: string;
};

export async function fetchRedisCommands(init: RequestInit = {}) {
  return apiRequest<RedisCommandsPayload & ApiErrorBody>("/api/v1/redis/commands", init);
}

/** What Redis refused a user lately. Never the whole name of a key, and never a value. */
export type RedisRefusal = {
  reason?: "command" | "key" | "channel" | "auth";
  command?: string;
  name_start?: string;
  printable?: boolean;
  /** The name begins with the prefix of the user and was refused all the same. */
  below_prefix?: boolean;
  in_script?: boolean;
  count?: number;
  first_at?: string;
  last_at?: string;
  can_allow?: boolean;
};

export type RedisRefusedPayload = { refused?: RedisRefusal[]; request_id?: string };

export async function fetchRedisRefused(username: string, init: RequestInit = {}) {
  return apiRequest<RedisRefusedPayload & ApiErrorBody>(`/api/v1/redis/users/${encodeURIComponent(username)}/refused`, init);
}

export type RedisUserKeysPayload = {
  prefix?: string;
  keys?: number;
  /** An estimate from some of the keys. */
  bytes?: number;
  /** False when there was no time to see every key. */
  complete?: boolean;
  databases?: number[];
  /** Other users whose prefix covers some of the same keys. */
  others?: string[];
  request_id?: string;
};

export async function fetchRedisUserKeys(username: string, init: RequestInit = {}) {
  return apiRequest<RedisUserKeysPayload & ApiErrorBody>(`/api/v1/redis/users/${encodeURIComponent(username)}/keys`, init);
}

export type RedisClearKeysPayload = { deleted?: number; complete?: boolean; request_id?: string };

export async function clearRedisUserKeys(username: string, csrf: string, prefixConfirmation: string, ownerPassword: string, init: RequestInit = {}) {
  return apiRequest<RedisClearKeysPayload & ApiErrorBody>(`/api/v1/redis/users/${encodeURIComponent(username)}/keys/clear`, {
    ...init,
    method: "POST",
    csrf,
    body: JSON.stringify({ prefix_confirmation: prefixConfirmation, owner_password: ownerPassword }),
  });
}

export type RedisPresetCatalogItem = {
  preset?: string;
  queue_kind?: string;
  commands?: string[];
};

export type RedisPresetsPayload = {
  presets?: RedisPresetCatalogItem[];
  request_id?: string;
};

export async function fetchRedisPresets(init: RequestInit = {}) {
  return apiRequest<RedisPresetsPayload & ApiErrorBody>("/api/v1/redis/presets", init);
}

export type RedisDeleteUserPayload = {
  acl_persisted?: boolean;
  request_id?: string;
};

export async function deleteRedisUser(username: string, csrf: string, usernameConfirmation: string, ownerPassword: string, init: RequestInit = {}) {
  return apiRequest<RedisDeleteUserPayload & ApiErrorBody>(`/api/v1/redis/users/${encodeURIComponent(username)}`, {
    ...init,
    method: "DELETE",
    csrf,
    body: JSON.stringify({
      username_confirmation: usernameConfirmation,
      owner_password: ownerPassword,
    }),
  });
}

export { errorMessage };
