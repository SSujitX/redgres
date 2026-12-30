import { apiRequest, errorMessage, pause, type ApiErrorBody } from "./client";
import type { UrlReach } from "./postgresAccess";

export type DatabaseListItem = {
  name?: string;
  owner?: string;
  /** Empty for a database that the console may not open. */
  size?: string;
  size_bytes?: number | null;
  connection_count?: number;
  /** False when its user was made by hand, so that Redgres has no rights on it. */
  managed?: boolean;
};

export type DatabaseListPayload = {
  databases?: DatabaseListItem[];
  truncated?: boolean;
  /** Sizes are still being measured: some are empty, or from the look before. */
  sizes_pending?: boolean;
};

export type DatabaseDetails = {
  name?: string;
  owner?: string;
  size?: string;
  size_bytes?: number | null;
  collation?: string;
  ctype?: string;
  locale_provider?: string;
  locale?: string | null;
  connection_count?: number;
  managed?: boolean;
  /** One command on the server hands the user over to Redgres. */
  can_take_over?: boolean;
  /** How many connections the user may hold. Null for no limit. */
  connection_limit?: number | null;
  /** How many it holds now, over all databases. */
  owner_connections?: number;
  security?: {
    public_can_connect?: boolean;
    owner_is_superuser?: boolean;
    owner_can_login?: boolean;
    owner_createdb?: boolean;
    owner_createrole?: boolean;
    owner_replication?: boolean;
  };
  saved_credential?: {
    status?: string;
    reason?: string;
  };
};

export async function fetchPostgresDatabases(init: RequestInit = {}) {
  return apiRequest<DatabaseListPayload & ApiErrorBody>("/api/v1/postgres/databases", init);
}

/**
 * Asks again while PostgreSQL still measures the databases. `show` gets every answer, and the last one has all sizes.
 * With few databases there is only one. A slow disk may take minutes, and is then asked less often.
 */
export async function followPostgresDatabases(signal: AbortSignal, show: (result: Awaited<ReturnType<typeof fetchPostgresDatabases>>) => void) {
  for (let asked = 1; ; asked += 1) {
    const result = await fetchPostgresDatabases({ signal });
    if (signal.aborted) {
      return;
    }
    show(result);
    if (result.status !== 200 || result.body.sizes_pending !== true) {
      return;
    }
    await pause(asked < 30 ? 1_000 : 10_000, signal);
  }
}

export async function fetchPostgresDatabase(name: string, init: RequestInit = {}) {
  return apiRequest<{ database?: DatabaseDetails } & ApiErrorBody>(`/api/v1/postgres/databases/${encodeURIComponent(name)}`, init);
}

export type DatabaseConnection = {
  database?: string;
  owner?: string;
  saved_credential?: {
    status?: string;
    reason?: string;
  };
  masked_direct_url?: string;
  masked_pooled_url?: string;
  reach?: UrlReach;
  request_id?: string;
};

export async function fetchPostgresConnection(name: string, init: RequestInit = {}) {
  return apiRequest<DatabaseConnection & ApiErrorBody>(`/api/v1/postgres/databases/${encodeURIComponent(name)}/connection`, init);
}

export type PostgresRevealCredential = {
  username?: string;
  password?: string;
  one_time?: boolean;
  /** Only there when Redgres could not ask PostgreSQL whether the password still works. */
  unchecked?: boolean;
  urls?: {
    direct?: string;
    /** Missing without PgBouncer. */
    pooled?: string;
    reach?: UrlReach;
  };
};

export type PostgresRevealPayload = {
  resource?: { type?: string; name?: string };
  credential?: PostgresRevealCredential;
  request_id?: string;
};

export async function revealPostgresConnection(name: string, csrf: string, init: RequestInit = {}) {
  return apiRequest<PostgresRevealPayload & ApiErrorBody>(`/api/v1/postgres/databases/${encodeURIComponent(name)}/connection/reveal`, {
    ...init,
    method: "POST",
    csrf,
  });
}

export type PostgresCreatePayload = PostgresRevealPayload;

export type PostgresRotatePayload = PostgresRevealPayload;

export async function rotatePostgresCredentials(name: string, confirmation: string, csrf: string, init: RequestInit = {}) {
  return apiRequest<PostgresRotatePayload & ApiErrorBody>(`/api/v1/postgres/databases/${encodeURIComponent(name)}/credentials/rotate`, {
    ...init,
    method: "POST",
    csrf,
    body: JSON.stringify({ confirmation }),
  });
}

/** Null takes the limit away. */
export async function setPostgresConnectionLimit(name: string, limit: number | null, csrf: string, init: RequestInit = {}) {
  return apiRequest<ApiErrorBody>(`/api/v1/postgres/databases/${encodeURIComponent(name)}/connection-limit`, {
    ...init,
    method: "PUT",
    csrf,
    body: JSON.stringify({ connection_limit: limit }),
  });
}

export async function createPostgresDatabase(database: string, owner: string, csrf: string, init: RequestInit = {}) {
  return apiRequest<PostgresCreatePayload & ApiErrorBody>("/api/v1/postgres/databases", {
    ...init,
    method: "POST",
    csrf,
    body: JSON.stringify({ database, owner }),
  });
}

export type PostgresDuplicateOperation = {
  id?: string;
  status?: string;
};

export type PostgresDuplicatePayload = PostgresRevealPayload & {
  operation?: PostgresDuplicateOperation;
};

export async function duplicatePostgresDatabase(source: string, database: string, owner: string, csrf: string, init: RequestInit = {}) {
  return apiRequest<PostgresDuplicatePayload & ApiErrorBody>(`/api/v1/postgres/databases/${encodeURIComponent(source)}/duplicate`, {
    ...init,
    method: "POST",
    csrf,
    body: JSON.stringify({ database, owner }),
  });
}

export type TableItem = {
  schema?: string;
  name?: string;
  owner?: string;
  /** False when the user of the database has no rights on it. */
  readable?: boolean;
  /** From PostgreSQL's statistics; null until it has gathered some. */
  estimated_rows?: number | null;
  size_bytes?: number | null;
};

export type TableListPayload = {
  tables?: TableItem[];
  truncated?: boolean;
};

export async function fetchPostgresTables(name: string, init: RequestInit = {}) {
  return apiRequest<TableListPayload & ApiErrorBody>(`/api/v1/postgres/databases/${encodeURIComponent(name)}/tables`, init);
}

export type ColumnDetail = {
  name: string;
  type: string;
  nullable: boolean;
  has_default: boolean;
  primary_key: boolean;
  editable: boolean;
  sortable: boolean;
};

export type RowPage = {
  columns?: string[];
  column_details?: ColumnDetail[];
  rows?: Array<Record<string, unknown>>;
  /** One opaque row version for each row. A change names the version that was read. */
  refs?: string[];
  /** For each row, the columns whose value was cut. */
  cut?: string[][];
  total?: number;
  total_exact?: boolean;
  offset?: number;
  limit?: number;
  request_id?: string;
};

export type RowQuery = {
  q?: string;
  column?: string;
  sort?: string;
  dir?: "asc" | "desc";
  offset?: number;
  limit?: number;
};

function tablePath(db: string, schema: string, table: string): string {
  return `/api/v1/postgres/databases/${encodeURIComponent(db)}/tables/${encodeURIComponent(schema)}/${encodeURIComponent(table)}`;
}

export async function fetchPostgresRows(db: string, schema: string, table: string, params: RowQuery = {}, init: RequestInit = {}) {
  const search = new URLSearchParams();
  if (params.q) {
    search.set("q", params.q);
    if (params.column) {
      search.set("column", params.column);
    }
  }
  if (params.sort) {
    search.set("sort", params.sort);
    search.set("dir", params.dir ?? "asc");
  }
  if (params.offset !== undefined && params.offset > 0) {
    search.set("offset", String(params.offset));
  }
  if (params.limit !== undefined) {
    search.set("limit", String(params.limit));
  }
  const query = search.toString();
  const path = `${tablePath(db, schema, table)}/rows`;
  return apiRequest<RowPage & ApiErrorBody>(query ? `${path}?${query}` : path, init);
}

export type RowPayload = {
  column_details?: ColumnDetail[];
  row?: Record<string, unknown>;
  ref?: string;
  cut?: string[];
};

/** One row with its long values whole. */
export async function fetchPostgresRow(db: string, schema: string, table: string, ref: string, init: RequestInit = {}) {
  return apiRequest<RowPayload & ApiErrorBody>(`${tablePath(db, schema, table)}/row?ref=${encodeURIComponent(ref)}`, init);
}

export async function insertPostgresRow(
  db: string,
  schema: string,
  table: string,
  values: Record<string, string | null>,
  csrf: string,
  init: RequestInit = {},
) {
  return apiRequest<{ inserted?: number } & ApiErrorBody>(`${tablePath(db, schema, table)}/rows`, {
    ...init,
    method: "POST",
    csrf,
    body: JSON.stringify({ values }),
  });
}

export type RowChange = { ref: string; set: Record<string, string | null> };

export async function updatePostgresRows(
  db: string,
  schema: string,
  table: string,
  changes: RowChange[],
  ownerPassword: string,
  csrf: string,
  init: RequestInit = {},
) {
  return apiRequest<{ updated?: number } & ApiErrorBody>(`${tablePath(db, schema, table)}/rows`, {
    ...init,
    method: "PATCH",
    csrf,
    body: JSON.stringify({ owner_password: ownerPassword, changes }),
  });
}

export async function deletePostgresRows(
  db: string,
  schema: string,
  table: string,
  refs: string[],
  tableConfirmation: string,
  ownerPassword: string,
  csrf: string,
  init: RequestInit = {},
) {
  return apiRequest<{ deleted?: number } & ApiErrorBody>(`${tablePath(db, schema, table)}/rows`, {
    ...init,
    method: "DELETE",
    csrf,
    body: JSON.stringify({
      table_confirmation: tableConfirmation,
      owner_password: ownerPassword,
      refs,
    }),
  });
}

export async function truncatePostgresTable(
  db: string,
  schema: string,
  table: string,
  tableConfirmation: string,
  ownerPassword: string,
  csrf: string,
  init: RequestInit = {},
) {
  return apiRequest<ApiErrorBody>(`${tablePath(db, schema, table)}/truncate`, {
    ...init,
    method: "POST",
    csrf,
    body: JSON.stringify({ table_confirmation: tableConfirmation, owner_password: ownerPassword }),
  });
}

export type PostgresTruncatePayload = {
  truncated?: number;
  failed?: string[];
  total_tables?: number;
  request_id?: string;
};

export async function truncatePostgresDatabase(name: string, databaseConfirmation: string, ownerPassword: string, csrf: string, init: RequestInit = {}) {
  return apiRequest<PostgresTruncatePayload & ApiErrorBody>(`/api/v1/postgres/databases/${encodeURIComponent(name)}/truncate`, {
    ...init,
    method: "POST",
    csrf,
    body: JSON.stringify({
      database_confirmation: databaseConfirmation,
      owner_password: ownerPassword,
    }),
  });
}

export type PostgresDropPayload = {
  dropped?: string;
  dropped_role?: string;
  request_id?: string;
};

export async function dropPostgresDatabase(
  name: string,
  databaseConfirmation: string,
  ownerPassword: string,
  /** The owner says that the downloaded backup is on his computer. */
  haveFile: boolean,
  csrf: string,
  init: RequestInit = {},
) {
  return apiRequest<PostgresDropPayload & ApiErrorBody>(`/api/v1/postgres/databases/${encodeURIComponent(name)}`, {
    ...init,
    method: "DELETE",
    csrf,
    body: JSON.stringify({
      database_confirmation: databaseConfirmation,
      owner_password: ownerPassword,
      ...(haveFile ? { have_file: true } : {}),
    }),
  });
}

export type PostgresSecuritySummary = {
  database_count?: number;
  public_connect_count?: number;
  active_connection_count?: number;
  connection_group_count?: number;
  missing_password_count?: number;
};

export type PostgresSecurityDatabase = {
  name?: string;
  owner?: string;
  protected?: boolean;
  public_can_connect?: boolean;
  owner_is_superuser?: boolean;
  owner_can_login?: boolean;
  owner_createdb?: boolean;
  owner_createrole?: boolean;
  owner_replication?: boolean;
  active_connections?: number;
  rotation_eligible?: boolean;
};

export type PostgresSecurityConnection = {
  database?: string;
  user?: string;
  client?: string;
  application?: string;
  state?: string;
  count?: number;
};

export type PostgresSecurityPayload = {
  summary?: PostgresSecuritySummary;
  saved_credential?: {
    status?: string;
    reason?: string;
  };
  databases?: PostgresSecurityDatabase[];
  connections?: PostgresSecurityConnection[];
  truncated?: boolean;
  request_id?: string;
};

export type PostgresServerMetrics = {
  version: string;
  uptime_seconds: number;
  connections: number;
  max_connections: number;
  latency_ms: number;
  cache_hit_percent?: number;
};

export type PgBouncerMetrics = {
  version: string;
  pool_mode: string;
  clients: number;
  max_clients: number;
  server_connections: number;
  waiting_clients: number;
  queries_per_second: number;
  latency_ms: number;
};

export type PostgresStatusPayload = {
  state?: string;
  reason?: string;
  /** With the reason too_many_connections: how many there are, when that is known. */
  limit?: number;
  metrics?: PostgresServerMetrics;
  pooled?: { state?: string; reason?: string; limit?: number; metrics?: PgBouncerMetrics };
  request_id?: string;
};

export async function fetchPostgresStatus(init: RequestInit = {}) {
  return apiRequest<PostgresStatusPayload & ApiErrorBody>("/api/v1/postgres/status", init);
}

export async function fetchPostgresSecurity(init: RequestInit = {}) {
  return apiRequest<PostgresSecurityPayload & ApiErrorBody>("/api/v1/postgres/security", init);
}

export { errorMessage };
