import { useId, useState } from "react";
import type { CareState, Release, ReleaseNotes } from "../../api/server";
import type { SectionId } from "../../nav";
import { formatDay } from "../../text/auditText";
import { displayText } from "../../text/displayText";
import type { CareQuestion } from "./CareDialog";
import { firstSentence, itemsOf, notesAhead, notesBehind, releasePage, unreadable } from "./releaseNotes";
import { Changes, MoreAbout, NoteList, NoteText, OutsideLink, UpgradeNotes } from "./ReleaseText";
import type { Ask } from "./UpdatesPage";
import UpgradeEffects from "./UpgradeEffects";

type RedgresReleaseProps = {
  release: CareState["release"];
  busy: boolean;
  /** An upgrade has just ended well, so what came with it is news. */
  upgraded?: boolean;
  onAsk: Ask;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

/** Redgres itself: what is installed, whether there is a newer one, and what that would mean. */
export default function RedgresRelease({ release, busy, upgraded = false, onAsk, onNavigate, onSelectArticle }: RedgresReleaseProps) {
  const installed = displayText(release.installed);
  const latest = displayText(release.latest ?? "");
  const newer = release.newer && latest !== "";
  const day = (version: string | undefined) => {
    const at = release.notes.find((one) => one.version === version)?.at;
    return at ? formatDay(displayText(at)) : "";
  };
  const released = (version: string | undefined) => (day(version) ? `, released ${day(version)}` : "");
  return (
    <section className="care-section" aria-labelledby="care-redgres">
      <div className="care-head">
        <h2 id="care-redgres">Redgres</h2>
        {newer ? (
          <button
            type="button"
            className="text-button"
            disabled={busy}
            onClick={(event) => onAsk(upgradeQuestion(release, latest), event.currentTarget)}
          >
            Upgrade to {latest}
          </button>
        ) : null}
      </div>
      <p className="care-state">
        {newer ? (
          <>
            {latest} is out{released(release.latest)}. {installed} is installed{released(release.installed)}.
          </>
        ) : latest ? (
          <>
            {installed} is installed, the newest version.{day(release.installed) ? ` It is from ${day(release.installed)}.` : ""}
          </>
        ) : (
          <>
            {installed ? `${installed} is installed. ` : ""}The newest version is unknown, because GitHub did not answer.
          </>
        )}
      </p>
      {newer ? (
        <Ahead release={release} latest={release.latest ?? ""} onNavigate={onNavigate} onSelectArticle={onSelectArticle} />
      ) : installed ? (
        <Behind release={release} upgraded={upgraded} />
      ) : null}
    </section>
  );
}

/** What the notes say before an upgrade: first what the owner has to know, then what is new. */
function Ahead({
  release,
  latest,
  onNavigate,
  onSelectArticle,
}: { release: Release; latest: string } & Pick<RedgresReleaseProps, "onNavigate" | "onSelectArticle">) {
  const ahead = notesAhead(release);
  const readable = ahead.filter(({ sections }) => sections.length > 0);
  const missing = unreadable(release, ahead);
  const several = ahead.length > 1;
  const newest = readable.find(({ version }) => version === latest);
  const changes = readable.filter((one) => one.sections.some(({ kind }) => kind !== "upgrade") || one.summary.length > 0);
  const hasNotes = readable.some((one) => itemsOf(one, "upgrade").length > 0);
  return (
    <div className="release">
      <div className="release-before">
        {newest && newest.summary.length > 0 ? (
          <p className="release-summary">
            <NoteText spans={newest.summary} />
          </p>
        ) : null}
        <h3>Before you upgrade</h3>
        {hasNotes ? <UpgradeNotes releases={readable} several={several} /> : null}
        {!hasNotes && missing.length === 0 ? <p>The notes name nothing that you have to do.</p> : null}
        {missing.length > 0 ? <Missing versions={missing} /> : null}
        {release.notes_cut ? <p>There are more releases between these two. The changelog has the notes of all of them.</p> : null}
      </div>
      <UpgradeEffects onNavigate={onNavigate} onSelectArticle={onSelectArticle} />
      <div className="release-new">
        {changes.length > 0 ? (
          <>
            <h3>What is new</h3>
            <Changes releases={changes} />
          </>
        ) : null}
        <MoreAbout version={latest} cut={ahead.some(({ cut }) => cut)} linked={missing.includes(latest)} />
      </div>
    </div>
  );
}

/** Silence would read like "nothing to do". */
function Missing({ versions }: { versions: string[] }) {
  return (
    <p>
      The notes of{" "}
      {versions.map((version, index) => (
        <span key={version}>
          {index === 0 ? "" : index === versions.length - 1 ? " and " : ", "}
          <OutsideLink href={releasePage(version)}>{displayText(version)}</OutsideLink>
        </span>
      ))}{" "}
      cannot be shown here. Read them on GitHub before you upgrade.
    </p>
  );
}

/** What came with the version that runs. It is open by itself only right after the upgrade. */
function Behind({ release, upgraded }: { release: Release; upgraded: boolean }) {
  const [open, setOpen] = useState(upgraded);
  const id = useId();
  const behind = notesBehind(release).filter(({ sections }) => sections.length > 0);
  const version = release.installed;
  if (behind.length === 0) {
    return /^\d+\.\d+\.\d+$/.test(version) ? (
      <p className="care-more">
        <OutsideLink href={releasePage(version)}>What came with it</OutsideLink>
      </p>
    ) : null;
  }
  return (
    <>
      <p className="care-more">
        <button type="button" className="link-button" aria-expanded={open} aria-controls={id} onClick={() => setOpen(!open)}>
          {open ? "Hide what came with it" : "What came with it"}
        </button>
      </p>
      <div id={id} hidden={!open}>
        {open ? <CameWith releases={behind} version={version} /> : null}
      </div>
    </>
  );
}

function CameWith({ releases, version }: { releases: ReleaseNotes[]; version: string }) {
  const hasNotes = releases.some((one) => itemsOf(one, "upgrade").length > 0);
  const summary = releases[0].summary;
  return (
    <div className="release-came">
      {summary.length > 0 ? (
        <p className="release-summary">
          <NoteText spans={summary} />
        </p>
      ) : null}
      {hasNotes ? (
        <>
          <h3>What you have to know</h3>
          <UpgradeNotes releases={releases} several={releases.length > 1} />
        </>
      ) : null}
      <h3>What is new</h3>
      <Changes releases={releases} />
      <MoreAbout version={version} cut={releases.some(({ cut }) => cut)} />
    </div>
  );
}

function upgradeQuestion(release: Release, latest: string): CareQuestion {
  const ahead = notesAhead(release);
  const noted = ahead.filter((one) => itemsOf(one, "upgrade").length > 0);
  const missing = unreadable(release, ahead);
  return {
    title: `Upgrade Redgres to ${latest}?`,
    intro:
      "This console is away for about a minute. PostgreSQL, PgBouncer and Redis go on. If the new version does not start, the one from before comes back by itself.",
    confirm: "Upgrade Redgres",
    request: { action: "upgrade", version: release.latest ?? "" },
    agree: noted.length > 0 || missing.length > 0 ? "I have read the notes" : undefined,
    children:
      noted.length > 0 || missing.length > 0 ? (
        <>
          {noted.length > 0 ? (
            <div className="release-short" role="group" aria-label="Before you upgrade, in short" tabIndex={0}>
              <h3>Before you upgrade, in short</h3>
              {noted.map((one) => (
                <div key={one.version}>
                  {ahead.length > 1 ? <h4 className="release-version">{displayText(one.version)}</h4> : null}
                  <NoteList items={itemsOf(one, "upgrade").map(firstSentence)} />
                </div>
              ))}
            </div>
          ) : null}
          {missing.length > 0 ? <Missing versions={missing} /> : null}
        </>
      ) : undefined,
  };
}
