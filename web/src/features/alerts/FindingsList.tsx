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
function sinceText({ id, level, since, params }: Finding, now: number): string {
  const happened = id === "new_address" || id === "password_known";
  if (level === "note" && !happened) {
    return ""; // it says itself what is good to know, and since when is none of it
  }
  const ago = now - Date.parse(happened ? (params.at ?? since) : since);
  if (ago < 60_000) {
    return "Just now.";
  }
  return happened ? `${duration(ago)} ago.` : `For ${duration(ago)}.`;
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
          const since = sinceText(finding, now);
          return (
            <li key={finding.id} className={`finding-${finding.level}`}>
              <span className="finding-mark" aria-hidden="true" />
              <p>
                {sentenceOf(finding, now)}
                {since ? (
                  <>
                    {" "}
                    <span className="finding-since" title={`${formatMinute(finding.since)} UTC`}>
                      {since}
                    </span>
                  </>
                ) : null}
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
