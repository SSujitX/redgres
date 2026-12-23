import { useEffect, useRef, useState } from "react";
import { errorMessage, fetchStatus, isStatusPayload, type StatusComponent } from "../../api/status";
import Icon from "../../components/icons";
import ServiceLead from "../../components/ServiceRow";
import { indexById, presentation, SERVICES, StateText } from "../../components/serviceStatus";
import type { SettingsPart } from "../../nav";
import BackupPanel from "./BackupPanel";
import StoragePanel from "./StoragePanel";

const sessionExpired = "Your session has expired. Sign in again to continue.";
const statusUnavailable = "Component status is unavailable. Try again.";

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

export default function SystemPage({
  onStatus,
  onOpenSettings,
  onSelectArticle,
}: {
  csrf?: string;
  onStatus?: (components: StatusComponent[] | null, error: string) => void;
  /** Where the owner says how much of the disk the records may take. */
  onOpenSettings?: (part: SettingsPart) => void;
  onSelectArticle?: (id: string, place?: string) => void;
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
    // The last answer stays on the page until the new one arrives.
    setLoading(true);
    setError("");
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
        setComponents(null);
        setError(sessionExpired);
        return;
      }
      setComponents(null);
      const message = errorMessage(result.body, statusUnavailable);
      setError(message);
      onStatus?.(null, message);
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setComponents(null);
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

  const byId = indexById(components);
  const showCards = !error && components !== null;

  return (
    <article>
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1>Health and backups</h1>
            <p>Is everything running, could you get it back after a loss, and is there space on the disk?</p>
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
        <ul className="service-list" aria-busy={loading && components !== null}>
          {SERVICES.map((service) => {
            const { text, tone } = presentation(byId.get(service.id)?.state);
            return (
              <li key={service.id} className="service-row" aria-label={showCards ? `${service.title}: ${text}` : undefined}>
                <ServiceLead mark={service.mark}>
                  <h2>{service.title}</h2>
                  <p className="muted-copy">{service.about}</p>
                </ServiceLead>
                {showCards ? (
                  <StateText text={text} tone={tone} />
                ) : (
                  <span className="loading-line service-loading" aria-hidden="true" />
                )}
              </li>
            );
          })}
        </ul>
      )}
      <BackupPanel refreshNonce={refreshNonce} />
      <StoragePanel refreshNonce={refreshNonce} onOpenSettings={onOpenSettings} onSelectArticle={onSelectArticle} />
    </article>
  );
}
