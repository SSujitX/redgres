import { useEffect, useRef, useState } from "react";
import { errorMessage, fetchStatus, isStatusPayload, type StatusComponent } from "../../api/status";
import Icon, { EngineMark, type IconName } from "../../components/icons";
import BackupPanel from "./BackupPanel";

type ServiceSpec = {
  id: string;
  title: string;
  about: string;
  mark: "postgres" | "redis" | IconName;
};

const SERVICES: ServiceSpec[] = [
  { id: "redgres_state", title: "Redgres state", about: "Sign-ins, the audit log and running operations", mark: "overview" },
  { id: "postgres_direct", title: "PostgreSQL direct", about: "Every project database", mark: "postgres" },
  { id: "pgbouncer", title: "PgBouncer", about: "Pooled connections to the same databases", mark: "pooler" },
  { id: "redis", title: "Redis", about: "Every key and ACL user", mark: "redis" },
  { id: "tool_links", title: "Tool links", about: "The addresses of pgAdmin and Redis Insight", mark: "tools" },
];

type Tone = "ok" | "unavailable" | "warning";

const sessionExpired = "Your session has expired. Sign in again to continue.";
const statusUnavailable = "Component status is unavailable. Try again.";

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

function presentation(state: string | undefined): { text: string; tone: Tone } {
  switch (state) {
    case "ok":
      return { text: "Reachable", tone: "ok" };
    case "unavailable":
      return { text: "Unavailable", tone: "unavailable" };
    case "not_configured":
      return { text: "Not configured", tone: "warning" };
    case "not_implemented":
      return { text: "Not connected", tone: "warning" };
    default:
      return { text: "Unavailable", tone: "unavailable" };
  }
}

function indexById(components: StatusComponent[]): Map<string, StatusComponent> {
  const out = new Map<string, StatusComponent>();
  for (const item of components) {
    out.set(item.id, item);
  }
  return out;
}

export default function SystemPage({
  onStatus,
}: {
  onStatus?: (components: StatusComponent[] | null, error: string) => void;
}) {
  const [components, setComponents] = useState<StatusComponent[] | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [refreshNonce, setRefreshNonce] = useState(0);
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    abortRef.current = controller;
    void load(controller);
    return () => {
      controller.abort();
    };
  }, []);

  async function load(controller: AbortController) {
    setLoading(true);
    setError("");
    setComponents(null);
    try {
      const result = await fetchStatus({ signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 && isStatusPayload(result.body)) {
        setComponents(result.body.components);
        setError("");
        onStatus?.(result.body.components, "");
        return;
      }
      if (result.status === 401) {
        setError(sessionExpired);
        return;
      }
      const message = errorMessage(result.body, statusUnavailable);
      setError(message);
      onStatus?.(null, message);
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setError(statusUnavailable);
      onStatus?.(null, statusUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setLoading(false);
      }
    }
  }

  function refresh() {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setRefreshNonce((value) => value + 1);
    void load(controller);
  }

  const byId = components ? indexById(components) : new Map<string, StatusComponent>();
  const showCards = !error && components !== null;

  return (
    <article>
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1>System</h1>
            <p>Is everything running, and could you get it back after a loss?</p>
          </div>
          <button type="button" className="text-button" onClick={refresh}>
            <Icon name="refresh" size={16} />
            Refresh
          </button>
        </div>
      </header>
      {error ? (
        <p className="form-warning" role="alert">
          {error}
        </p>
      ) : null}
      {loading && components === null && !error ? (
        <p className="visually-hidden" role="status">
          Loading component status.
        </p>
      ) : null}
      {error ? null : (
        <ul className="service-list" aria-busy={loading ? "true" : "false"}>
          {SERVICES.map((service) => {
            const { text, tone } = presentation(byId.get(service.id)?.state);
            return (
              <li key={service.id} className="service-row" aria-label={showCards ? `${service.title}: ${text}` : undefined}>
                <span className="service-mark">
                  {service.mark === "postgres" || service.mark === "redis" ? (
                    <EngineMark service={service.mark} size={20} />
                  ) : (
                    <Icon name={service.mark} size={20} />
                  )}
                </span>
                <div className="service-name">
                  <h2>{service.title}</h2>
                  <p className="muted-copy">{service.about}</p>
                </div>
                {showCards ? (
                  <p
                    className={
                      tone === "ok" ? "status-ok" : tone === "unavailable" ? "status-unavailable" : "not-connected"
                    }
                  >
                    {text}
                  </p>
                ) : (
                  <span className="loading-line service-loading" aria-hidden="true" />
                )}
              </li>
            );
          })}
        </ul>
      )}
      <BackupPanel refreshNonce={refreshNonce} />
    </article>
  );
}
