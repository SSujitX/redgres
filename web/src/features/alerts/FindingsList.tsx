import type { Finding } from "../../api/status";
import type { SectionId, SettingsPart, UpdatesPart } from "../../nav";
import { formatMinute } from "../../text/auditText";
import { duration } from "../server/words";
import { holderOf, placeOf, sentenceOf, type Place } from "./findings";

type FindingsListProps = {
  findings: Finding[];
  onNavigate: (id: SectionId) => void;
  onOpenSettings: (part: SettingsPart) => void;
  onOpenUpdates: (part: UpdatesPart) => void;
};

/** These do not last. They happened, and stay in sight for a day. */
const happenings = ["new_address", "password_known", "sign_ins_refused"];

/**
 * Since when, or how long ago, as in `when` of `internal/watch/tell.go`. Without a time of day, which would be one of the
 * server and not of the reader.
 */
function sinceText({ id, level, since, params }: Finding, now: number): { at: string; text: string } | null {
  const happened = happenings.includes(id);
  if ((level === "note" && !happened) || (id === "backup" && params.reason === "late")) {
    return null; // it says itself what is good to know, or since when there is no backup
  }
  // A late copy counts only days after the last one, and a certificate weeks before its end.
  const dated = Boolean(params.at) && (id === "certificate" || (id === "copy" && params.reason === "late"));
  const at = happened || dated ? (params.at ?? since) : since;
  const ago = now - Date.parse(at);
  if (id === "certificate" && dated && ago < 0) {
    return null; // it says itself in how many days
  }
  if (ago < 60_000) {
    return { at, text: "Just now." };
  }
  if (happened) {
    return { at, text: `${duration(ago)} ago.` };
  }
  if (dated) {
    return { at, text: `${id === "copy" ? "The last copy arrived" : "It ran out"} ${duration(ago)} ago.` };
  }
  return { at, text: id === "updates" ? `There have been updates to install for ${duration(ago)}.` : `For ${duration(ago)}.` };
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
          const place = placeOf(finding);
          const since = sinceText(finding, now);
          const holder = holderOf(finding);
          return (
            <li key={finding.id} className={`finding-${finding.level}`}>
              <span className="finding-mark" aria-hidden="true" />
              <p>
                {sentenceOf(finding, now)}
                {holder ? ` ${holder}` : null}
                {since ? (
                  <>
                    {" "}
                    <span className="finding-since" title={`${formatMinute(since.at)} UTC`}>
                      {since.text}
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
