/**
 * The page Databases with what goes wrong on real servers: a database that somebody made
 * by hand and closed, tables of another user, and a user whose connections are all in use.
 */
import type { Page, Route } from "@playwright/test";

export const databasePassword = "canary-7Yx2mQ9vK4tR8wZ1nB6cL3pD";

const security = {
  public_can_connect: false,
  owner_is_superuser: false,
  owner_can_login: true,
  owner_createdb: false,
  owner_createrole: false,
  owner_replication: false,
};

export const shop = {
  name: "shop",
  owner: "app_shop",
  size: "214 MB",
  connection_count: 7,
  managed: true,
  can_take_over: true,
  connection_limit: 20 as number | null,
  owner_connections: 7,
  security,
  saved_credential: { status: "present", reason: "" },
};

/** Closed to everybody but its user, as a careful administrator does it in psql. */
export const byHand = {
  ...shop,
  name: "customer_portal",
  owner: "customer_portal_owner",
  size: "",
  connection_count: 3,
  managed: false,
  connection_limit: null,
  owner_connections: 3,
  saved_credential: { status: "missing", reason: "" },
};

const table = (name: string, owner: string, estimated_rows: number, readable = true) => ({
  schema: "public",
  name,
  owner,
  readable,
  estimated_rows,
  size: "8192 bytes",
  size_bytes: 8192,
});

export const ownTables = ["carts", "customers", "order_items", "orders", "payments", "products"].map((name, index) => table(name, "app_shop", index * 1200));
/** Somebody restored two tables as the administrator. */
export const foreignTables = [...ownTables, table("invoices", "postgres", 48_210, false), table("invoice_lines", "postgres", 391_004, false)];

/** The answer of the security overview: who can reach these databases, and who is connected, from addresses of all lengths. */
export const securityOf = (names: string[]) => ({
  summary: {
    database_count: names.length,
    public_connect_count: 0,
    active_connection_count: 9,
    connection_group_count: 4,
    missing_password_count: 0,
  },
  databases: names.map((name) => ({
    ...security,
    name,
    owner: `${name}_app`,
    protected: name === "shop",
    owner_createdb: true,
    active_connections: 4,
    rotation_eligible: true,
  })),
  connections: ["172.18.0.4/32", "255.255.255.255/32", "2001:db8:85a3:8d3:1319:8a2e:370:7348/128", "local"].map((client, index) => ({
    database: names[index % names.length],
    user: `${names[index % names.length]}_app`,
    client,
    application: ["node", "psql", "pgAdmin 4 - CONN:5012345", ""][index],
    state: ["idle", "idle in transaction", "idle in transaction (aborted)", "active"][index],
    count: 1200 + index,
  })),
  saved_credential: { status: "ok", reason: "" },
  truncated: false,
});

type Shown = { database: typeof shop | typeof byHand; tables?: typeof ownTables; refusal?: { status: number; message: string } };

/** Answers for one open database beside two others, and returns what the page sends. */
export async function stubDatabase(page: Page, { database, tables = ownTables, refusal }: Shown) {
  const sent: { method: string; path: string; body: unknown }[] = [];
  const now = { ...database };
  const json = (route: Route, body: unknown, status = 200) => route.fulfill({ status, json: body });
  const base = "**/api/v1/postgres/databases";
  const listed = [
    { name: "blog", owner: "app_blog", size: "38 MB", size_bytes: 38 << 20, connection_count: 2, managed: true },
    { name: "wiki", owner: "app_wiki", size: "9012 kB", size_bytes: 9012 << 10, connection_count: 0, managed: true },
    ...[shop, byHand].map(({ name, owner, size, connection_count, managed }) => ({
      name,
      owner,
      size,
      size_bytes: size ? 214 << 20 : null,
      connection_count,
      managed,
    })),
  ].sort((a, b) => a.name.localeCompare(b.name));
  await page.route(base, (route) => json(route, { databases: listed, truncated: false }));
  await page.route(`${base}/${now.name}`, (route) => json(route, { database: now }));
  await page.route(`${base}/${now.name}/tables`, (route) =>
    now.size
      ? json(route, { tables, truncated: false })
      : json(route, { error: { code: "dependency_unavailable", message: "This database is closed to Redgres." } }, 503),
  );
  const url = (password: string, port: number) => `postgresql://${now.owner}:${password}@127.0.0.1:${port}/${now.name}?sslmode=require`;
  await page.route(`${base}/${now.name}/connection`, (route) =>
    json(
      route,
      now.saved_credential.status === "present"
        ? {
            database: now.name,
            owner: now.owner,
            saved_credential: now.saved_credential,
            masked_direct_url: url("********", 5432),
            masked_pooled_url: url("********", 6432),
            reach: "server",
          }
        : { database: now.name, owner: now.owner, saved_credential: now.saved_credential },
    ),
  );
  await page.route(`${base}/${now.name}/connection/reveal`, (route) =>
    json(route, {
      credential: {
        username: now.owner,
        password: databasePassword,
        urls: { direct: url(databasePassword, 5432), pooled: url(databasePassword, 6432), reach: "server" },
      },
    }),
  );
  await page.route(`${base}/${now.name}/connection-limit`, (route) => {
    const body = route.request().postDataJSON() as { connection_limit: number | null };
    sent.push({ method: route.request().method(), path: new URL(route.request().url()).pathname, body });
    if (refusal) {
      return json(route, { error: { code: "dependency_unavailable", message: refusal.message } }, refusal.status);
    }
    now.connection_limit = body.connection_limit;
    return json(route, { database: now.name, owner: now.owner, ...body });
  });
  return sent;
}
