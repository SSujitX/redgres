import { useRef, useState, type ReactNode } from "react";
import type { Backup, BackupRun, Backups, Left, RestoreRun } from "../../api/backups";
import Icon from "../../components/icons";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import { headingPlace } from "../docs/places";
import RunningPanel from "../server/RunningPanel";
import { duration, plainSize } from "../server/words";
import { Ended, MissingParts, Name, Names, Said, WayButton, type Go } from "./BackupParts";
import { backupEnd, backupStep, contentsOf, everythingStep, momentIn, restoreReason, restoreStep, thingOf, whyLeft } from "./backupText";
import type { Taking } from "./fileTaker";
import { runs } from "./useBackups";

type Common = {
  silentSince: number;
  /** The stop is on its way. */
  stopping: boolean;
  onStop: (id: string) => void;
  go: Go;
};

const stops = "Stopping.";

/** A backup that runs, or how it ended. */
export function BackupRunPanel({
  run,
  backups,
  usualSeconds,
  silentSince,
  stopping,
  waits,
  onStop,
  onDownload,
  go,
}: Common & {
  run: BackupRun;
  backups: Backup[];
  usualSeconds: number;
  /** A download is under way, and another one would end it. */
  waits: boolean;
  onDownload: (backup: Backup, opener: HTMLElement) => void;
}) {
  const made = backups.find(({ id }) => id === run.backup_id);
  if (runs(run)) {
    return (
      <RunningPanel title="Backing up" step={stopping ? stops : backupStep(run)} startedAt={run.started_at} silentSince={silentSince}>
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
    <Ended kind={kind} title={<Said text={title} />} startedAt={run.started_at} endedAt={run.ended_at}>
      {reason ? (
        <p className="care-run-step">
          {reason.text}
          <WayButton way={reason.way} go={go} />
        </p>
      ) : null}
      {made && kind !== "failed" && made.file_bytes !== null ? (
        <p className="care-run-step">
          <button type="button" className="link-button" aria-disabled={waits || undefined} onClick={(event) => waits || onDownload(made, event.currentTarget)}>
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
  /** What the server says about the backup that a restore may wait for, and about its PostgreSQL. */
  now: Pick<Backups, "backup" | "postgres">;
}) {
  if (run.what === "everything") {
    return <EverythingPanel run={run} silentSince={silentSince} go={go} />;
  }
  const redis = run.what === "redis";
  const subject = subjectOf(run);
  if (runs(run)) {
    const doing = { restore: "Restoring", exchange: "Exchanging", delete: "Deleting" }[run.action];
    const title = (
      <>
        {doing} {subject}
      </>
    );
    return (
      <RunningPanel title={title} step={stopping && run.can_stop ? stops : restoreStep(run, now.backup)} startedAt={run.started_at} silentSince={silentSince}>
        <p className="care-run-step">You can close this page.</p>
        {run.can_stop ? <StopButton words="Stop it" stopping={stopping || silentSince > 0} onStop={() => onStop(run.id)} /> : null}
      </RunningPanel>
    );
  }
  const ended = { startedAt: run.started_at, endedAt: run.ended_at };
  if (run.failed) {
    return <FailedRestore run={run} here={now.postgres?.version} go={go} />;
  }
  if (run.action === "delete") {
    return <Ended kind="done" title={<>{subjectOf(run, true)} is deleted.</>} {...ended} />;
  }
  const at = run.backup_at ? momentIn(run.backup_at) : "";
  if (run.action === "exchange") {
    return (
      <Ended
        kind="done"
        title={
          <>
            {subject}{" "}
            {
              { before: "is again what it was before the restore", copy: "is now the state from the backup", "": "was exchanged with what was kept" }[
                run.kept_state
              ]
            }
            .
          </>
        }
        {...ended}
      >
        <LeftOut run={run} onSelectArticle={go.onSelectArticle} />
        <p className="care-run-step">Look at your application now.{run.kept_name ? " What was in use until then is kept below." : ""}</p>
      </Ended>
    );
  }
  if (redis) {
    return (
      <Ended kind="done" title={`Redis is back as it was ${at}: ${countOf(run.keys, "key")}.`} {...ended}>
        <p className="care-run-step">Keys whose time had run out are gone. The data from before is kept below, with the way to undo this.</p>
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
        <LeftOut run={run} onSelectArticle={go.onSelectArticle} />
        <p className="care-run-step">
          Only some rows are missing?{" "}
          <button type="button" className="link-button" onClick={() => go.onSelectArticle("restore", headingPlace("Take back only some rows"))}>
            How to take them back
          </button>
        </p>
      </Ended>
    );
  }
  // One that was not here: deleted before, or from the backup of another server.
  const isNew = run.way === "back";
  return (
    <Ended
      kind="done"
      title={
        <>
          {subject} is {isNew ? "here" : "back"} as it was {at}.
        </>
      }
      {...ended}
    >
      <LeftOut run={run} onSelectArticle={go.onSelectArticle} />
      <p className="care-run-step">
        {run.new_password ? (
          <>
            It has a new password, which your application needs.{" "}
            <button type="button" className="link-button" onClick={() => go.onSelectDatabase(run.name)}>
              Open the database
            </button>
          </>
        ) : isNew ? (
          "Its user and password are those of the backup."
        ) : (
          "Look at your application now. The database from before is kept below, with the way to undo this."
        )}
      </p>
    </Ended>
  );
}

/** What a run is about. One that this console did not ask for knows only its number until it is over. */
function subjectOf({ what, action, database, name, kept_name: kept }: RestoreRun, first = false): ReactNode {
  if (action !== "delete" || (what !== "redis" && kept)) {
    return what === "redis" ? "Redis" : <Name value={action === "delete" ? kept : database || name} />;
  }
  const the = first ? "The" : "the";
  return `${the} kept ${what === "redis" ? "data of Redis" : "database"}`;
}

/** Root restores a file from a terminal, so its window has the reasons and the way on. */
function EverythingPanel({ run, silentSince, go }: { run: RestoreRun; silentSince: number; go: Go }) {
  if (runs(run)) {
    return (
      <RunningPanel title="Restoring from a backup file" step={everythingStep(run)} startedAt={run.started_at} silentSince={silentSince}>
        <p className="care-run-step">It was started on the server and goes on there. You can close this page.</p>
      </RunningPanel>
    );
  }
  const ended = { startedAt: run.started_at, endedAt: run.ended_at };
  if (run.failed) {
    return (
      <Ended
        kind={run.failed === "stopped" ? "stopped" : "failed"}
        title={run.failed === "stopped" ? "The restore was stopped on the server." : "The restore from the backup file did not work."}
        {...ended}
      >
        <p className="care-run-step">The window on the server says what became of it.</p>
      </Ended>
    );
  }
  const away = run.databases.filter(({ failed }) => failed !== "").map(({ name }) => name);
  return (
    <Ended
      kind={away.length > 0 || run.parts.length > 0 ? "partly" : "done"}
      title={`${countOf(run.databases.length - away.length, "database")} came back from the backup file.`}
      {...ended}
    >
      {away.length > 0 ? (
        <p className="care-run-step">
          <Names values={away} /> did not. Overview says why.
        </p>
      ) : null}
      <MissingParts parts={run.parts} go={go} />
      <LeftOut run={run} onSelectArticle={go.onSelectArticle} />
    </Ended>
  );
}

function FailedRestore({ run, here, go }: { run: RestoreRun; here: string | undefined; go: Go }) {
  const ended = { startedAt: run.failed === "not_started" ? null : run.started_at, endedAt: run.ended_at };
  const subject = subjectOf(run);
  const about = (
    <>
      The {{ restore: "restore", exchange: "exchange", delete: "deletion" }[run.action]} of {subject}
    </>
  );
  if (run.failed === "stopped") {
    return <Ended kind="stopped" title={<>{about} was stopped. Nothing was changed.</>} {...ended} />;
  }
  if (run.failed === "in_use" || run.failed === "prepared") {
    if (run.action === "delete") {
      return <NotDeleted run={run} go={go} />;
    }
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
      <Ended kind="failed" title={<>{about} was cut off.</>} {...ended}>
        <p className="care-run-step">This happens when the server restarts, for example. What you had before is still there: in use, or kept below.</p>
      </Ended>
    );
  }
  const { text, way } = restoreReason(run.failed, { ...run, here });
  const inUse = (run.action === "exchange" || run.way === "replace") && run.failed !== "database_missing";
  return (
    <Ended
      kind="failed"
      title={
        run.action === "delete" ? (
          <>{subjectOf(run, true)} was not deleted.</>
        ) : (
          <>
            {about} did not work. Nothing was changed{inUse ? ", and your application still uses the same data" : ""}.
          </>
        )
      }
      {...ended}
    >
      <p className="care-run-step">
        {text}
        <WayButton way={way} go={go} />
      </p>
    </Ended>
  );
}

/** The server ends all connections to a kept database itself. What is left in the way needs the owner. */
function NotDeleted({ run, go }: { run: RestoreRun; go: Go }) {
  const { failed, started_at, ended_at } = run;
  const [, subscription = ""] = /^SUBSCRIPTION (.+)$/.exec(run.detail) ?? [];
  return (
    <Ended kind="failed" title={<>{subjectOf(run, true)} was not deleted.</>} startedAt={started_at} endedAt={ended_at}>
      <p className="care-run-step">
        {subscription ? (
          <>
            It gets data from another server through the subscription <Name value={subscription} />, which has to go first.
          </>
        ) : failed === "prepared" ? (
          "A transaction that waits for its second half is still open in it."
        ) : (
          "A program still uses it, for example one that copies its changes. Stop that program first."
        )}{" "}
        <button type="button" className="link-button" onClick={() => go.onSelectArticle("restore", headingPlace("If a kept database cannot be deleted"))}>
          What to do
        </button>
      </p>
    </Ended>
  );
}

type LeftOutProps = {
  run: Pick<RestoreRun, "left_out" | "left_count">;
  onSelectArticle: (id: string, place?: string) => void;
};

/** What is not in the restored database, one sentence for each reason, and the way to add it. */
export function LeftOut({ run: { left_out: things, left_count: count }, onSelectArticle }: LeftOutProps) {
  if (count === 0) {
    return null;
  }
  const reasons = [...new Set(things.map(whyLeft))];
  const unnamed = count - things.length;
  return (
    <>
      {reasons.map((why) => (
        <LeftFor key={why} why={why} things={things.filter((left) => whyLeft(left) === why)} />
      ))}
      <p className="care-run-step">
        {unnamed > 0 ? `${countOf(unnamed, things.length > 0 ? "more thing" : "thing")} did not come back. ` : ""}
        Does your application need {count === 1 ? "it" : "them"}?{" "}
        <button type="button" className="link-button" onClick={() => onSelectArticle("restore", headingPlace("What does not come back"))}>
          How to add {count === 1 ? "it" : "them"}
        </button>
      </p>
    </>
  );
}

const shortList = 3;

function LeftFor({ why, things }: { why: string; things: Left[] }) {
  const [all, setAll] = useState(false);
  const wordsRef = useRef<HTMLDivElement>(null);
  const shown = all || things.length === shortList + 1 ? things : things.slice(0, shortList);
  const more = things.length - shown.length;
  return (
    <div className="care-run-step" ref={wordsRef} tabIndex={-1}>
      {shown.map((left, index) => {
        const { words, name } = thingOf(left);
        return (
          <span key={`${left.kind} ${left.name} ${left.database ?? ""}`}>
            {index === 0 ? words.charAt(0).toUpperCase() + words.slice(1) : `${index === shown.length - 1 && more === 0 ? " and" : ","} ${words}`}
            {name ? (
              <>
                {" "}
                <Name value={name} />
              </>
            ) : null}
            {left.database ? (
              <>
                {" in "}
                <Name value={left.database} />
              </>
            ) : null}
          </span>
        );
      })}
      {more > 0 ? (
        <>
          {" and "}
          <button
            type="button"
            className="link-button"
            onClick={() => {
              setAll(true);
              // The button is gone afterwards.
              wordsRef.current?.focus({ preventScroll: true });
            }}
          >
            {more} more
          </button>
        </>
      ) : null}{" "}
      did not come back. {why}
    </div>
  );
}

type TakingPanelProps = {
  taking: Taking;
  onAgain: (opener: HTMLElement) => void;
  onHide: () => void;
  onOpenFile: (opener: HTMLElement) => void;
};

/** A file that the browser takes away. Only the server knows how that ends. */
export function TakingPanel({ taking: { state, name, size }, onAgain, onHide, onOpenFile }: TakingPanelProps) {
  const again = (
    <button type="button" className="link-button" onClick={(event) => onAgain(event.currentTarget)}>
      Start it again
    </button>
  );
  const hide = (
    <button type="button" className="link-button" onClick={onHide}>
      Hide this
    </button>
  );
  const file = <span className="identifier">{displayText(name)}</span>;
  switch (state) {
    case "cut":
      return (
        <Ended kind="failed" title="The download was cut off. The backup is fine.">
          <p className="care-run-step">{again}</p>
        </Ended>
      );
    case "complete":
      return (
        <Ended kind="done" title="The file was sent completely.">
          <p className="care-run-step">
            Upload it here once to be sure of its password.{" "}
            <button type="button" className="link-button" onClick={(event) => onOpenFile(event.currentTarget)}>
              Upload a backup
            </button>
          </p>
        </Ended>
      );
    case "unseen":
      return (
        <Ended kind="partly" title="The server has not seen the download begin.">
          <p className="care-run-step">Look in your browser. If it does not save {file}, start it again.</p>
          <p className="care-run-step backup-ways">
            {again}
            {hide}
          </p>
        </Ended>
      );
    default:
      return (
        <section className="care-run" aria-label="What the server does now">
          <p className="care-run-title">
            <Icon name="arrow-down" size={18} />
            <span role="status">Your browser saves {file}</span>
            <span className="care-run-time">{plainSize(size)}</span>
          </p>
          <p className="care-run-step">This page says when the server has sent all of it.</p>
          <p className="care-run-step backup-ways">
            {again}
            {hide}
          </p>
        </section>
      );
  }
}

/** A file was opened. Without a backup this server had the same one already. */
export function OpenedPanel({ backup }: { backup: Backup | undefined }) {
  return backup ? (
    <Ended
      kind="done"
      title={
        <>
          The file is good: {contentsOf(backup)}
          {backup.server ? (
            <>
              {" from "}
              <Name value={backup.server} />
            </>
          ) : null}
          , {momentIn(backup.made_at)}.
        </>
      }
    >
      <p className="care-run-step">It stands in the list{backup.until ? " and is removed after a week" : ""}.</p>
    </Ended>
  ) : (
    <Ended kind="done" title="The file is good.">
      <p className="care-run-step">This server has the same backup already, so the list stays as it was.</p>
    </Ended>
  );
}
