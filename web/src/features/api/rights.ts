import type { ChangeKind, ChangeSwitch } from "../../api/settings";
import { permissions } from "../data/useChangeSwitches";

/** The rows of the grid. `about` says what the word means for each service. */
export const actions = [
  { id: "read", label: "Read", about: "Databases, tables, rows. Redis users, keys, values." },
  { id: "provision", label: "Create", about: "Databases. Redis users, and what they may do." },
  { id: "credentials", label: "Show and renew passwords", about: "Those of Redis can only be renewed." },
  { id: "destructive", label: "Change and delete", about: "Rows, tables, databases. Redis keys and users." },
] as const;

export const services = [
  { id: "postgres", label: "PostgreSQL" },
  { id: "redis", label: "Redis" },
] as const;

export const serverRights = [
  { capability: "platform.logs", label: "Logs of the server", inText: "the logs" },
  { capability: "audit.read", label: "Audit log", inText: "the audit log" },
] as const;

type ServiceId = (typeof services)[number]["id"];
type ActionId = (typeof actions)[number]["id"];

function verb(action: ActionId, where: readonly ServiceId[]): string {
  switch (action) {
    case "read":
      return "read";
    case "provision":
      return "create";
    case "credentials":
      return where.includes("postgres") ? "show and renew passwords" : "renew passwords";
    case "destructive":
      return "change and delete";
  }
}

function list(words: readonly string[]): string {
  return words.length < 2 ? words.join("") : `${words.slice(0, -1).join(", ")} and ${words.at(-1)}`;
}

function sentence(verbs: readonly string[]): string {
  const text = verbs.some((word) => word.includes(" and ")) ? verbs.join(", ") : list(verbs);
  return `${text.charAt(0).toUpperCase()}${text.slice(1)}`;
}

/** What a key may do, in words: "Read PostgreSQL and Redis". */
export function rightsText(capabilities: readonly string[]): string {
  const parts: string[] = [];
  // What holds for both services is said once.
  for (const where of [["postgres", "redis"], ["postgres"], ["redis"]] as ServiceId[][]) {
    const verbs = actions
      .filter(({ id }) => {
        const having = services.filter((service) => capabilities.includes(`${service.id}.${id}`));
        return having.map((service) => service.id).join() === where.join();
      })
      .map(({ id }) => verb(id, where));
    if (verbs.length > 0) {
      const names = list(services.filter((service) => where.includes(service.id)).map((service) => service.label));
      parts.push(verbs.join() === "read" ? `Read ${names}` : `${sentence(verbs)} in ${names}`);
    }
  }
  const server = serverRights.filter((right) => capabilities.includes(right.capability)).map((right) => right.inText);
  if (server.length > 0) {
    parts.push(`Read ${list(server)}`);
  }
  return parts.length === 0 ? "See the state of the services" : parts.join(". ");
}

const switchesOf: Record<ServiceId, ChangeKind[]> = {
  postgres: ["postgres_row_edit", "postgres_row_delete", "postgres_truncate", "postgres_drop"],
  redis: ["redis_key_edit", "redis_key_delete"],
};

/** What follows from the ticks, for whoever is about to make the key. `switches` is null when they are not known. */
export function consequences(capabilities: readonly string[], switches: readonly ChangeSwitch[] | null): string {
  const can = (capability: string) => capabilities.includes(capability);
  const reads = [
    "the state of the services",
    ...(can("postgres.read") ? ["rows"] : []),
    ...(can("redis.read") ? ["keys and values"] : []),
    ...(can("platform.logs") ? ["log lines"] : []),
    ...(can("audit.read") ? ["the audit log"] : []),
  ];
  const out = [`What an assistant reads with this key goes to the company that runs it: ${reads.join(", ")}.`];
  if (services.some(({ id }) => can(`${id}.provision`) || can(`${id}.credentials`))) {
    out.push("It also receives passwords in plain text.");
  }
  const changing = services.filter(({ id }) => can(`${id}.destructive`));
  if (changing.length > 0) {
    const kinds = changing.flatMap(({ id }) => switchesOf[id]);
    const on = switches?.filter((item) => item.allowed && kinds.includes(item.name)).map((item) => permissions[item.name].label);
    out.push(
      "It can change and delete data without asking for your password, as far as the switches in System allow.",
      on === undefined
        ? "Which of them are on is not known."
        : on.length === 0
          ? "All of them are off now."
          : `On now: ${on.join(", ")}.`,
    );
  }
  // These have no switch, so nothing else would stop them.
  const users = [
    ...(can("redis.provision") ? ["change", "turn off"] : []),
    ...(can("redis.destructive") ? ["delete"] : []),
  ];
  if (users.length > 0) {
    out.push(`It can ${list(users)} Redis users. No switch guards that.`);
  }
  const blind = changing.filter(({ id }) => !can(`${id}.read`));
  if (blind.length > 0) {
    out.push(`Without Read for ${list(blind.map((service) => service.label))} it cannot find what to change.`);
  }
  return out.join(" ");
}
