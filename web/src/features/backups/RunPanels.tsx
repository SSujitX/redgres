import { useState, type ReactNode } from "react";
import type { Backup, BackupRun, Backups, RestoreRun } from "../../api/backups";
import { displayText } from "../../text/displayText";
import { countOf, formatCount } from "../../text/formatCount";
import { headingPlace } from "../docs/places";
import RunningPanel from "../server/RunningPanel";
import { duration, plainSize } from "../server/words";
import { Ended, Name, WayButton, type Go } from "./BackupParts";
import { backupEnd, backupStep, contentsOf, momentIn, restoreReason, restoreStep, subjectOf } from "./backupText";
import { runs } from "./useBackups";
import type { Taking } from "./useTaking";

type Common = {
  silentSince: number;
  /** The stop is on its way. */
  stopping: boolean;
  onStop: (id: string) => void;
  go: Go;
};

/** A backup that runs, or how it ended. */
export function BackupRunPanel({
  run,
  backups,
  usualSeconds,
  silentSince,
  stopping,
  onStop,
  onDownload,
  go,
}: Common & {
  run: BackupRun;
  backups: Backup[];
  usualSeconds: number;
  onDownload: (backup: Backup, opener: HTMLElement) => void;
}) {
  const made = backups.find(({ id }) => id === run.backup_id);
  if (runs(run)) {
    return (
      <RunningPanel title="Backing up" step={backupStep(run, made)} startedAt={run.started_at} silentSince={silentSince}>
        <p className="care-run-step">
          Your applications go on. You can close this page.
          {usualSeconds > 0 ? ` The last one took ${duration(usualSeconds * 1000)}.` : ""}
        </p>
        <StopButton words="Stop the backup" stopping={stopping || silentSince > 0} onStop={() => onStop(run.id)} />
      </RunningPanel>
    );
  }
  const { kind, title, reason } = backupEnd(run, backups);
  return (
    <Ended kind={kind} title={title} startedAt={run.started_at} endedAt={run.ended_at}>
      {reason ? (
        <p className="care-run-step">
          {reason.text}
          <WayButton way={reason.way} go={go} />
        </p>
      ) : null}
      {made && kind !== "failed" && made.file_bytes !== null ? (
        <p className="care-run-step">
          <button type="button" className="link-button" onClick={(event) => onDownload(made, event.currentTarget)}>
            Download it
          </button>
        </p>
      ) : null}
    </Ended>
  );
}

function StopButton({ words, stopping, onStop }: { words: string; stopping: boolean; onStop: () => void }) {
  return (
    <p className="care-run-step">
      <button type="button" className="link-button" aria-disabled={stopping || undefined} onClick={() => stopping || onStop()}>
        {words}
      </button>
    </p>
  );
}

/** A restore, an exchange or a deletion that runs, or how it ended. */
export function RestoreRunPanel({
  run,
  now,
  silentSince,
  stopping,
  onStop,
  go,
}: Common & {
  run: RestoreRun;
  /** What the server says about the backup that a restore may wait for, and about what is kept. */
  now: Pick<Backups, "backup" | "kept">;
}) {
  const redis = run.what === "redis";
  const subject = redis ? subjectOf(run) : <Name value={run.database || run.name} />;
  if (runs(run)) {
    const title =
      run.action === "delete" ? (redis ? "Deleting the kept data" : "Deleting the kept database") : <>{run.action === "exchange" ? "Exchanging" : "Restoring"} {subject}</>;
    return (
      <RunningPanel title={title} step={restoreStep(run, now.backup)} startedAt={run.started_at} silentSince={silentSince}>
        <p className="care-run-step">You can close this page.</p>
        {run.can_stop ? <StopButton words="Stop it" stopping={stopping || silentSince > 0} onStop={() => onStop(run.id)} /> : null}
      </RunningPanel>
    );
  }
  const ended = { startedAt: run.started_at, endedAt: run.ended_at };
  if (run.failed) {
    return <FailedRestore run={run} subject={subject} go={go} />;
  }
  if (run.action === "delete") {
    return <Ended kind="done" title={redis ? "The kept data is deleted." : "The kept database is deleted."} {...ended} />;
  }
  const at = run.backup_at ? momentIn(run.backup_at) : "";
  if (run.action === "exchange") {
    const kept = now.kept.find(({ name, what }) => what === run.what && (redis || name === run.kept_name));
    return (
      <Ended kind="done" title={kept?.state === "copy" ? <>{subject} is again what it was before the restore.</> : <>{subject} is now the state from the backup.</>} {...ended}>
        <p className="care-run-step">Look at your application now. What was in use until then is kept below.</p>
      </Ended>
    );
  }
  if (redis) {
    return (
      <Ended kind="done" title={`Redis is back as it was ${at}: ${countOf(run.keys, "key")}.`} {...ended}>
        <p className="care-run-step">
          Keys whose time had run out are gone. The data from before is kept below, with the way to undo this.
        </p>
      </Ended>
    );
  }
  if (run.way === "beside") {
    return (
      <Ended
        kind="done"
        title={
          <>
            The copy is ready: <Name value={run.name} />
          </>
        }
        {...ended}
      >
        <LeftOut run={run} />
        <p className="care-run-step">
          Only some rows are missing?{" "}
          <button type="button" className="link-button" onClick={() => go.onSelectArticle("restore", headingPlace("Restore one database"))}>
            How to take them back
          </button>
        </p>
      </Ended>
    );
  }
  return (
    <Ended
      kind="done"
      title={
        <>
          {subject} is back as it was {at}.
        </>
      }
      {...ended}
    >
      <LeftOut run={run} />
      <p className="care-run-step">
        {run.new_password ? (
          <>
            It has a new password, which your application needs.{" "}
            <button type="button" className="link-button" onClick={() => go.onSelectDatabase(run.name)}>
              Open the database
            </button>
          </>
        ) : run.way === "back" ? (
          "Its user and password are the same as before."
        ) : (
          "Look at your application now. The database from before is kept below, with the way to undo this."
        )}
      </p>
    </Ended>
  );
}

function FailedRestore({ run, subject, go }: { run: RestoreRun; subject: ReactNode; go: Go }) {
  const ended = { startedAt: run.failed === "not_started" ? null : run.started_at, endedAt: run.ended_at };
  if (run.failed === "stopped") {
    return <Ended kind="stopped" title="It was stopped. Nothing was changed." {...ended} />;
  }
  if (run.failed === "in_use" || run.failed === "prepared") {
    const why = run.failed === "prepared" ? "An open transaction that waits for its second half" : "Something";
    return (
      <Ended
        kind="partly"
        title={
          <>
            {why} kept {subject} in use, so nothing was exchanged.
          </>
        }
        {...ended}
      >
        <p className="care-run-step">
          {run.action === "restore" ? "The copy is there below, and you can put it in place later." : "Try it again when your application is quiet."}
        </p>
      </Ended>
    );
  }
  if (run.failed === "interrupted") {
    return (
      <Ended kind="failed" title={<>{run.action === "restore" ? <>The restore of {subject}</> : "It"} was cut off.</>} {...ended}>
        <p className="care-run-step">
          This happens when the server restarts, for example. What you had before is still there: in use, or kept below.
        </p>
      </Ended>
    );
  }
  const { text, way } = restoreReason(run.failed, run);
  const title =
    run.action === "delete"
      ? "It was not deleted."
      : run.action === "exchange"
        ? "Nothing was exchanged. Your application still uses the same data."
        : run.way === "replace"
          ? "The restore did not work. Nothing was changed, and your application still uses the same data."
          : "The restore did not work. Nothing was changed.";
  return (
    <Ended kind="failed" title={title} {...ended}>
      <p className="care-run-step">
        {text}
        <WayButton way={way} go={go} />
      </p>
    </Ended>
  );
}

const shortList = 3;

/** What needs more rights than a project has, and is therefore not in the restored database. */
function LeftOut({ run: { left_out: things, left_count: count } }: { run: RestoreRun }) {
  const [all, setAll] = useState(false);
  if (count === 0) {
    return null;
  }
  const shown = all ? things : things.slice(0, shortList);
  return (
    <p className="care-run-step">
      {countOf(count, "thing")} {count === 1 ? "needs" : "need"} full rights and {count === 1 ? "was" : "were"} not restored:{" "}
      {shown.map(({ kind, name }, index) => (
        <span key={`${kind} ${name}`}>
          {index > 0 ? ", " : ""}
          {displayText(kind.toLowerCase())} <Name value={name} />
        </span>
      ))}
      {all && count > things.length ? ` and ${formatCount(count - things.length)} more` : ""}
      {!all && count > shown.length ? (
        <>
          {" and "}
          <button type="button" className="link-button" onClick={() => setAll(true)}>
            {formatCount(count - shown.length)} more
          </button>
        </>
      ) : (
        "."
      )}
    </p>
  );
}

/** A file that the browser takes away. Only the server knows how that ends. */
export function TakingPanel({ taking, onAgain, onOpenFile }: { taking: Taking; onAgain: (opener: HTMLElement) => void; onOpenFile: (opener: HTMLElement) => void }) {
  if (taking.state === "cut") {
    return (
      <Ended kind="failed" title="The download was cut off. The backup is fine.">
        <p className="care-run-step">
          <button type="button" className="link-button" onClick={(event) => onAgain(event.currentTarget)}>
            Start it again
          </button>
        </p>
      </Ended>
    );
  }
  if (taking.state === "complete") {
    return (
      <Ended kind="done" title="The file was sent completely.">
        <p className="care-run-step">
          Open it once here to be sure of its password.{" "}
          <button type="button" className="link-button" onClick={(event) => onOpenFile(event.currentTarget)}>
            Open a file
          </button>
        </p>
      </Ended>
    );
  }
  return (
    <section className="care-run" aria-label="What the server does now">
      <p className="care-run-title" role="status">
        <span>
          Your browser saves <span className="identifier">{displayText(taking.name)}</span>
        </span>
        <span className="care-run-time">{plainSize(taking.size)}</span>
      </p>
      <p className="care-run-step">This page says when the server has sent all of it.</p>
    </section>
  );
}

/** A file was opened and is a backup of this server now. */
export function OpenedPanel({ backup }: { backup: Backup }) {
  return (
    <Ended kind="done" title={`The file is good: ${contentsOf(backup)}${backup.server ? ` from ${displayText(backup.server)}` : ""}, ${momentIn(backup.made_at)}.`}>
      <p className="care-run-step">It stands in the list{backup.until ? " and is removed after a week" : ""}.</p>
    </Ended>
  );
}
