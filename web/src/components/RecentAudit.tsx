import type { AuditEvent } from "../api/audit";
import { ActionText, OutcomeText, RecordedText, WhenStamp } from "./AuditText";

/** The short audit list. While it refreshes, the rows stay and step back. */
export default function RecentAudit({ events, busy = false }: { events: AuditEvent[]; busy?: boolean }) {
  return (
    <ol className="recent-audit" aria-busy={busy}>
      {events.map((event) => (
        <li key={event.id} className="recent-audit-item">
          <ActionText value={event.action ?? ""} />
          <span className="recent-audit-target">
            <RecordedText value={event.target ?? ""} identifier />
          </span>
          <OutcomeText value={event.outcome ?? ""} />
          <WhenStamp value={event.created_at ?? ""} />
        </li>
      ))}
    </ol>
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
