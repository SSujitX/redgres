import { useId, type ReactNode } from "react";
import type { Backup, Backups } from "../../api/backups";
import { displayText } from "../../text/displayText";
import CopyCommand from "../../components/CopyCommand";
import { countOf } from "../../text/formatCount";
import { plainSize, sinceThen } from "../server/words";
import { Said } from "./BackupParts";
import { amountIs, bestToTake, contentsOf, lacksOf, lastOwn, lastTested, moment, momentIn, sinceMs, testOf, whyUntested } from "./backupText";
import { nextText, scheduleText } from "./scheduleText";

/** After this a copy on another computer is worth making again, and a backup too where none comes by itself. */
const freshFor = 7 * 86_400_000;

/** The page cannot turn on what root turned off. */
const startTimer = "sudo systemctl enable --now redgres-backup.timer";

type BackupFactsProps = Pick<Backups, "backups" | "downloaded" | "overdue" | "schedule" | "copies"> & {
  /** When the command of the owner last took one to another server. */
  copiedAt: string | null;
  /** Nothing on this server can make a backup. */
  helpless: boolean;
  /** A download is under way, and another one would end it. */
  waits: boolean;
  onDownload: (backup: Backup, opener: HTMLElement) => void;
  onSchedule: (opener: HTMLElement) => void;
};

type Fact = { mark: "good" | "bad" | "old" | "unknown"; text: string; detail: ReactNode };

const names = ["Last backup", "Restore test", "Copy outside this server", "Automatic backups"];

/** Is there a backup, does it work, is there one elsewhere, and when does the next one come? */
export default function BackupFacts({ backups, downloaded, overdue, schedule, copiedAt, copies, helpless, waits, onDownload, onSchedule }: BackupFactsProps) {
  const id = useId();
  const last = lastOwn(backups);
  const facts = [lastFact(last, overdue, !schedule?.next_at), testFact(last, lastTested(backups)), copyFact(), scheduleFact()];

  function copyFact(): Fact {
    const copied = Date.parse(copiedAt ?? "") || 0;
    const taken = Date.parse(downloaded?.at ?? "") || 0;
    const sentAt = copies?.good?.ended_at ?? "";
    const sent = Date.parse(sentAt) || 0;
    if (copies?.place && sent > 0 && sent >= copied && sent > taken) {
      // What went wrong and when it is tried again stands with the copies.
      const failing = Boolean(copies.last?.failed);
      return {
        mark: failing || sinceMs(sentAt) >= freshFor ? "old" : "good",
        text: `Copied ${sinceThen(sentAt)}`,
        detail: failing ? "The one after it did not work." : `By Redgres, to ${displayText(copies.place.address)}`,
      };
    }
    if (copied > taken) {
      return { mark: sinceMs(copiedAt ?? "") < freshFor ? "good" : "old", text: `Copied ${sinceThen(copiedAt ?? "")}`, detail: "By your own command" };
    }
    const best = bestToTake(backups);
    const again = best ? (
      <button
        type="button"
        className="link-button"
        aria-disabled={waits || undefined}
        onClick={(event) => waits || onDownload(best, event.currentTarget)}
      >
        {best === backups.find(({ file_bytes }) => file_bytes !== null) ? "Download the newest" : "Download the last good one"}
      </button>
    ) : null;
    if (downloaded === null) {
      return { mark: best ? "old" : "unknown", text: "None yet", detail: <>If this server is lost, its backups are lost too. {again}</> };
    }
    const from = backups.find(({ id }) => id === downloaded.backup_id);
    const text = `Downloaded ${sinceThen(downloaded.at)}`;
    if (from?.test === "failed") {
      return { mark: "old", text, detail: <>That backup did not pass its restore test. {again}</> };
    }
    if (sinceMs(downloaded.at) >= freshFor) {
      return { mark: "old", text, detail: again };
    }
    return { mark: "good", text, detail: from ? `The backup from ${momentIn(from.made_at)}` : "A backup that is not here any more" };
  }

  function scheduleFact(): Fact {
    if (helpless) {
      return { mark: "old", text: "Not running", detail: "The helper for backups is missing." };
    }
    if (!schedule) {
      return { mark: "old", text: "Not running", detail: "Their timer is missing on the server." };
    }
    if (schedule.stopped) {
      return {
        mark: "old",
        text: "Stopped on the server",
        detail: (
          <>
            Somebody turned the timer off there. This turns it on again:
            <CopyCommand text={startTimer} label="Copy the command that turns automatic backups on" />
          </>
        ),
      };
    }
    const { enabled } = schedule;
    return {
      mark: enabled ? "good" : "old",
      text: enabled ? scheduleText(schedule) : "Off",
      // One button for both, so that it keeps the focus when its words change.
      detail: (
        <>
          {enabled ? `Next: ${nextText(schedule)}.` : "Only when you choose Back up now."}{" "}
          <button
            type="button"
            className="link-button"
            aria-label={enabled ? "Change automatic backups" : "Turn on automatic backups"}
            aria-describedby={`${id}-schedule`}
            onClick={(event) => onSchedule(event.currentTarget)}
          >
            {enabled ? "Change" : "Turn on"}
          </button>
        </>
      ),
    };
  }

  return (
    <dl className="backup-facts">
      {facts.map(({ mark, text, detail }, index) => (
        <div key={names[index]} className={`backup-${mark}`}>
          <dt>{names[index]}</dt>
          <dd>
            <span id={index === 3 ? `${id}-schedule` : undefined}>{text}</span>
            <div className="backup-detail">{detail}</div>
          </dd>
        </div>
      ))}
    </dl>
  );
}

function lastFact(last: Backup | undefined, overdue: boolean, noneComes: boolean): Fact {
  if (!last) {
    return { mark: "unknown", text: "None yet", detail: "" };
  }
  const without = lacksOf(last);
  return {
    mark: overdue || without.length > 0 || (noneComes && sinceMs(last.made_at) >= freshFor) ? "old" : "good",
    text: moment(last.made_at),
    detail: (
      <>
        {contentsOf(last)}
        {without.length > 0 ? (
          <>
            , without <Said text={without} />
          </>
        ) : null}
        , {plainSize(last.size_bytes)}
      </>
    ),
  };
}

const testDetails = {
  passed: "Restored into a closed copy and counted",
  failed: "Do not rely on this backup",
  running: "Restoring it into a closed copy",
  not_tested: "Nobody knows yet whether it can be restored",
};

/** With several backups a day only one of them is tested, and this is about that one. */
function testFact(last: Backup | undefined, tested: Backup | undefined): Fact {
  if (!last || !tested) {
    return { mark: "unknown", text: "Not run yet", detail: "One backup of each day is restored as a test." };
  }
  const { text, mark } = testOf(tested);
  const why = whyUntested(tested);
  const detail = why ? `${why}.` : (testDetails[mark === "bad" ? "failed" : tested.test] ?? "");
  return { mark: why ? "old" : mark, text, detail: tested === last ? detail : `${detail}${detail.endsWith(".") ? "" : "."} The backup from ${momentIn(tested.made_at)}. One a day is tested.` };
}

/** Holds the place of the facts until they are there. */
export function FactsSkeleton() {
  return (
    <dl className="backup-facts" aria-hidden="true">
      {names.map((name) => (
        <div key={name}>
          <dt>{name}</dt>
          <dd>
            <span className="loading-line" />
            <div className="backup-detail">
              <span className="loading-line" />
            </div>
          </dd>
        </div>
      ))}
    </dl>
  );
}

/** How much the backups take, and how long they stay. */
export function KeepingText({ backups, room, keepDays, several }: { backups: Backup[]; room: Backups["room"]; keepDays: number; several: boolean }) {
  return (
    <>
      {room ? (
        <>
          {countOf(backups.length, "backup")} {backups.length === 1 ? "takes" : "take"} {plainSize(room.backups_bytes)}, and {amountIs(room.free_bytes)} free.{" "}
        </>
      ) : null}
      Those of the last 2 days all stay{keepDays > 2 ? `, and then one for each of the last ${keepDays} days with a backup` : ", and always the two newest"}. When there is no room for a new one,
      the oldest of these 2 days go first, but never the last good one. The last one of a deleted database stays for 30 days.
      {several ? " One of each day is tested." : ""}
      {backups.some(({ newest_good }) => newest_good) ? " The newest that passed its test cannot be deleted." : ""}
    </>
  );
}
