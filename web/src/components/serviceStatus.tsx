import type { StatusComponent } from "../api/status";
import type { ServiceMark } from "./ServiceRow";

export type ServiceSpec = {
  id: StatusComponent["id"];
  title: string;
  about: string;
  mark: ServiceMark;
};

/** The parts of the server, named and described the same way on every page. */
export const SERVICES: readonly ServiceSpec[] = [
  { id: "redgres_state", title: "Redgres state", about: "This console and its own records", mark: "redgres" },
  { id: "postgres_direct", title: "PostgreSQL direct", about: "The databases themselves", mark: "postgres" },
  { id: "pgbouncer", title: "PgBouncer", about: "Pooled connections for busy apps", mark: "plugs" },
  { id: "redis", title: "Redis", about: "Caches, sessions and queues", mark: "redis" },
  { id: "tool_links", title: "Tool links", about: "pgAdmin and Redis Insight", mark: "tools" },
];

export type Tone = "ok" | "unavailable" | "warning";

/** An unknown or missing state is never shown as healthy. */
export function presentation(state: string | undefined): { text: string; tone: Tone } {
  switch (state) {
    case "ok":
      return { text: "Reachable", tone: "ok" };
    case "set_up":
      return { text: "Set up", tone: "warning" };
    case "not_configured":
      return { text: "Not set up", tone: "warning" };
    case "not_implemented":
      return { text: "Not connected", tone: "warning" };
    default:
      return { text: "Unavailable", tone: "unavailable" };
  }
}

export function StateText({ text, tone }: { text: string; tone: Tone }) {
  return (
    <p className={tone === "ok" ? "status-ok" : tone === "unavailable" ? "status-unavailable" : "not-connected"}>
      {text}
    </p>
  );
}

export function indexById(components: StatusComponent[] | null): Map<string, StatusComponent> {
  return new Map((components ?? []).map((item) => [item.id, item]));
}
