import type { AuditEvent } from "../api/audit";
import { keyOfActor } from "../text/auditText";
import { ActionText, ActorText, OutcomeText, RecordedText, WhenStamp } from "./AuditText";

/** The short audit list. While it refreshes, the rows stay and step back. */
export default function RecentAudit({ events, busy = false }: { events: AuditEvent[]; busy?: boolean }) {
  return (
    <ol className="recent-audit" aria-busy={busy}>
      {events.map((event) => (
        <li key={event.id} className="recent-audit-item">
          <ActionText value={event.action ?? ""} />
          <span className="recent-audit-target">
            <RecordedText value={event.target ?? ""} identifier />
            <ByKey event={event} />
          </span>
          <OutcomeText value={event.outcome ?? ""} />
          <WhenStamp value={event.created_at ?? ""} />
        </li>
      ))}
    </ol>
  );
}

/** The owner did the rest, so only a key is named. An event about the key itself has its name already. */
function ByKey({ event }: { event: AuditEvent }) {
  const key = keyOfActor(event.actor ?? "", event.action ?? "");
  return key === null || key === event.target ? null : (
    <>
      {" by "}
      <ActorText value={event.actor ?? ""} action={event.action ?? ""} />
    </>
  );
}

export function RecentAuditSkeleton({ rows, label }: { rows: number; label: string }) {
  return (
    <>
      <p className="visually-hidden" role="status">
        {label}
      </p>
      <div className="recent-audit recent-audit-loading" aria-hidden="true">
        {Array.from({ length: rows }, (_, index) => (
          <div key={index} className="recent-audit-item">
            <span className="loading-line" />
            <span className="loading-line" />
          </div>
        ))}
      </div>
    </>
  );
}
