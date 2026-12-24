import { useEffect, useState } from "react";
import Icon from "../../components/icons";
import LoadProblem from "../../components/LoadProblem";
import ServiceLead from "../../components/ServiceRow";
import { indexById, presentation, SERVICES, StateText } from "../../components/serviceStatus";
import type { HealthView } from "../../components/shell/HealthReader";
import type { SettingsPart } from "../../nav";
import BackupPanel from "./BackupPanel";
import StoragePanel from "./StoragePanel";

export default function SystemPage({
  health,
  onRead,
  onOpenSettings,
  onSelectArticle,
}: {
  /** Read by the shell, whose mark says the same. */
  health: HealthView;
  onRead: () => void;
  /** Where the owner says how much of the disk the records may take. */
  onOpenSettings?: (part: SettingsPart) => void;
  onSelectArticle?: (id: string, place?: string) => void;
}) {
  const [refreshNonce, setRefreshNonce] = useState(0);
  // Who opens this page wants to know how it is now, not how it was.
  const [before] = useState(health.answers);
  const known = health.answers > before;
  const components = known ? health.components : null;
  const error = known ? health.error : "";

  useEffect(onRead, [onRead]);

  function refresh() {
    setRefreshNonce((value) => value + 1);
    onRead();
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
      {error ? <LoadProblem text={error} onRetry={refresh} /> : null}
      {components === null && !error ? (
        <p className="visually-hidden" role="status">
          Loading component status.
        </p>
      ) : null}
      {error ? null : (
        <ul className="service-list" aria-busy={health.loading && components !== null}>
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
      <BackupPanel refreshNonce={refreshNonce} toldAbove={error !== ""} />
      <StoragePanel
        refreshNonce={refreshNonce}
        toldAbove={error !== ""}
        onOpenSettings={onOpenSettings}
        onSelectArticle={onSelectArticle}
      />
    </article>
  );
}
