import type { ReactNode } from "react";
import type { Backup, Backups } from "../../api/backups";
import { countOf } from "../../text/formatCount";
import { plainSize, sinceThen } from "../server/words";
import { Names } from "./BackupParts";
import { amountIs, bestToTake, contentsOf, isStale, lastOwn, leftOutOf, moment, momentIn, sinceMs, testOf } from "./backupText";

/** After this a copy on another computer is worth making again. */
const freshCopy = 7 * 86_400_000;

type BackupFactsProps = {
  backups: Backup[];
  downloaded: Backups["downloaded"];
  /** When the command of the owner last took one to another server. */
  copiedAt: string | null;
  /** A download is under way, and another one would end it. */
  waits: boolean;
  onDownload: (backup: Backup, opener: HTMLElement) => void;
};

type Fact = { mark: "good" | "bad" | "old" | "unknown"; text: string; detail: ReactNode };

const names = ["Last backup", "Restore test", "Copy outside this server"];

/** Is there a backup, does it work, and is there one elsewhere? */
export default function BackupFacts({ backups, downloaded, copiedAt, waits, onDownload }: BackupFactsProps) {
  const last = lastOwn(backups);
  const facts = [lastFact(last), testFact(last), copyFact()];

  function copyFact(): Fact {
    const copied = Date.parse(copiedAt ?? "") || 0;
    const taken = Date.parse(downloaded?.at ?? "") || 0;
    if (copied > taken) {
      return { mark: sinceMs(copiedAt ?? "") < freshCopy ? "good" : "old", text: `Copied ${sinceThen(copiedAt ?? "")}`, detail: "By your own command" };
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
    if (sinceMs(downloaded.at) >= freshCopy) {
      return { mark: "old", text, detail: again };
    }
    return { mark: "good", text, detail: from ? `The backup from ${momentIn(from.made_at)}` : "A backup that is not here any more" };
  }

  return (
    <dl className="backup-facts">
      {facts.map(({ mark, text, detail }, index) => (
        <div key={names[index]} className={`backup-${mark}`}>
          <dt>{names[index]}</dt>
          <dd>
            {text}
            <span className="backup-detail">{detail}</span>
          </dd>
        </div>
      ))}
    </dl>
  );
}

function lastFact(last: Backup | undefined): Fact {
  if (!last) {
    return { mark: "unknown", text: "None yet", detail: "" };
  }
  const without = leftOutOf(last).map(({ name }) => name);
  return {
    mark: isStale(last) || without.length > 0 ? "old" : "good",
    text: moment(last.made_at),
    detail: (
      <>
        {contentsOf(last)}
        {without.length > 0 ? (
          <>
            , without <Names values={without} />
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

function testFact(last: Backup | undefined): Fact {
  if (!last) {
    return { mark: "unknown", text: "Not run yet", detail: "Every backup is restored once as a test." };
  }
  const { text, mark } = testOf(last);
  return { mark, text, detail: testDetails[last.test] ?? "" };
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
            <span className="backup-detail">
              <span className="loading-line" />
            </span>
          </dd>
        </div>
      ))}
    </dl>
  );
}

/** How much the backups take, and how long they stay. */
export function KeepingText({ backups, room, keepDays }: { backups: Backup[]; room: Backups["room"]; keepDays: number }) {
  return (
    <>
      {room ? (
        <>
          {countOf(backups.length, "backup")} {backups.length === 1 ? "takes" : "take"} {plainSize(room.backups_bytes)}, and {amountIs(room.free_bytes)} free.{" "}
        </>
      ) : null}
      {keepDays > 1 ? `The newest of each of the last ${keepDays} days with a backup stays, and always the two newest of all.` : "The two newest stay."}{" "}
      The last one of a deleted database stays for 30 days.
      {backups.some(({ newest_good }) => newest_good) ? " The newest that passed its test cannot be deleted." : ""}
    </>
  );
}
