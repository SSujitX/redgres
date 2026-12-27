import type { Finding } from "../../api/status";
import type { SectionId, SettingsPart, UpdatesPart } from "../../nav";
import { formatMinute } from "../../text/auditText";
import { duration } from "../server/words";
import { placeOf, sentenceOf, type Place } from "./findings";

type FindingsListProps = {
  findings: Finding[];
  onNavigate: (id: SectionId) => void;
  onOpenSettings: (part: SettingsPart) => void;
  onOpenUpdates: (part: UpdatesPart) => void;
};

/** Without a time of day, which would be one of the server and not of the reader. */
function sinceText({ level, since, params }: Finding, now: number): string {
  const ago = now - Date.parse(level === "note" ? (params.at ?? since) : since);
  if (ago < 60_000) {
    return "Just now.";
  }
  return level === "note" ? `${duration(ago)} ago.` : `For ${duration(ago)}.`;
}

/** What needs the owner, first on Overview, each with the page that helps. Without any there is nothing here. */
export default function FindingsList({ findings, onNavigate, onOpenSettings, onOpenUpdates }: FindingsListProps) {
  if (findings.length === 0) {
    return null;
  }

  function open({ to }: Place) {
    if (!("part" in to)) {
      onNavigate(to.page);
    } else if (to.page === "settings") {
      onOpenSettings(to.part);
    } else {
      onOpenUpdates(to.part);
    }
  }

  const now = Date.now();
  return (
    <section className="findings" aria-labelledby="overview-findings">
      <h2 id="overview-findings">{findings.some(({ level }) => level !== "note") ? "Needs a look" : "Good to know"}</h2>
      <ul>
        {findings.map((finding) => {
          const place = placeOf(finding.id);
          return (
            <li key={finding.id} className={`finding-${finding.level}`}>
              <span className="finding-mark" aria-hidden="true" />
              <p>
                {sentenceOf(finding, now)}{" "}
                <span className="finding-since" title={`${formatMinute(finding.since)} UTC`}>
                  {sinceText(finding, now)}
                </span>
              </p>
              {place ? (
                <button type="button" className="link-button" onClick={() => open(place)}>
                  {place.label}
                </button>
              ) : null}
            </li>
          );
        })}
      </ul>
    </section>
  );
}
