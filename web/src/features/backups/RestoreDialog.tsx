import { useEffect, useId, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { restoreBackup, type Accepted, type Backup, type Backups, type RestoreRequest, type RestoreWay } from "../../api/backups";
import { fetchPostgresDatabases } from "../../api/postgres";
import Choice from "../../components/Choice";
import { displayText } from "../../text/displayText";
import { duration, sinceThen } from "../server/words";
import BackupDialog from "./BackupDialog";
import { Name, WayButton, type Go } from "./BackupParts";
import { freeName, isForeign, lastOwn, moment, momentIn, restoreReason, roomText, sentence, sinceMs, versionReason, whyMissing, type Reason } from "./backupText";
import { runs } from "./useBackups";

/** What was pressed: a backup, a database, or nothing in particular. */
export type RestoreStart = { backupId?: string; database?: string };

type RestoreDialogProps = {
  now: Backups;
  start: RestoreStart;
  csrf: string;
  go: Go;
  returnFocusRef: RefObject<HTMLElement | null>;
  onStarted: (id: string, request: RestoreRequest, backup: Backup) => void;
  onStopBackup?: () => void;
  onOutdated: () => void;
  onCancel: () => void;
};

/** What can come back. `state` is of a database that is not here: somebody deleted it, or it comes from another server. */
type Subject = { key: string; name: string; state: "here" | "deleted" | "foreign" };

const redis = "redis";
const notHere = { here: "", deleted: " (deleted)", foreign: " (not on this server)" };
const keyOf = (database: string) => `database ${database}`;

function holds(backup: Backup, subject: string): boolean {
  return subject === redis ? backup.redis !== null : backup.databases.some(({ name }) => keyOf(name) === subject);
}

/** The newest that is good for it, or else the newest that has it. */
function bestFor(backups: Backup[], subject: string): Backup | undefined {
  const having = backups.filter((backup) => holds(backup, subject));
  const good = having.find((backup) => backup.databases.some(({ name, test, restore }) => keyOf(name) === subject && test === "passed" && restore === ""));
  return good ?? having[0];
}

/** Why there is no backup of a database, as far as the newest one tells. */
function whyNone(database: string, { backup, backups }: Backups): Reason {
  if (isForeign(database, backups)) {
    return restoreReason("not_allowed");
  }
  const lacks = lastOwn(backups)?.missing.find(({ name }) => name === database);
  return lacks
    ? { text: `There is no backup of this database. ${sentence(whyMissing(lacks.reason))}`, way: "logs" }
    : { text: `There is no backup of this database yet. ${runs(backup) ? "One is being made." : "The next one runs tonight."}` };
}

/** The databases of this server, or null as long as nobody knows. A backup from another server can have others. */
function usePresent(): string[] | null {
  const [names, setNames] = useState<string[] | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    fetchPostgresDatabases({ signal: controller.signal })
      .then(({ status, body }) => {
        if (!controller.signal.aborted && status === 200 && Array.isArray(body.databases) && body.truncated !== true) {
          setNames(body.databases.map(({ name }) => name ?? ""));
        }
      })
      .catch(() => {});
    return () => controller.abort();
  }, []);
  return names;
}

export default function RestoreDialog({ now, start, csrf, go, onStarted, onStopBackup, ...rest }: RestoreDialogProps) {
  const id = useId();
  const present = usePresent();
  const { backups, deleted, kept, room, postgres } = now;
  const [subject, setSubject] = useState(() => (start.database ? keyOf(start.database) : ""));
  const [backupId, setBackupId] = useState(() => start.backupId ?? (start.database ? bestFor(backups, keyOf(start.database))?.id : "") ?? "");
  /** The backup that the owner chose. Another one stands in for it as long as it does not have what is chosen. */
  const wanted = useRef(start.backupId);
  const [chosenWay, setChosenWay] = useState<RestoreWay>("beside");

  const subjects = useMemo<Subject[]>(() => {
    const names = new Set(backups.flatMap(({ databases }) => databases.map(({ name }) => name)));
    if (start.database) {
      names.add(start.database);
    }
    const stateOf = (name: string) =>
      present?.includes(name) ? "here" : deleted.some((one) => one.name === name) ? "deleted" : present ? "foreign" : "here";
    return [
      ...[...names].sort((a, b) => a.localeCompare(b, "en")).map((name): Subject => ({ key: keyOf(name), name, state: stateOf(name) })),
      ...(backups.some((backup) => backup.redis) ? [{ key: redis, name: "Redis", state: "here" as const }] : []),
    ];
  }, [backups, deleted, present, start.database]);

  const chosen = subjects.find(({ key }) => key === subject);
  const choices = subject ? backups.filter((backup) => holds(backup, subject)) : backups;
  const backup = choices.find((one) => one.id === backupId);
  const database = backup?.databases.find(({ name }) => keyOf(name) === subject);
  const way: RestoreWay = subject === redis ? "replace" : chosen && chosen.state !== "here" ? "back" : chosenWay;

  function choose(key: string) {
    setSubject(key);
    const having = backups.find((one) => one.id === wanted.current && holds(one, key)) ?? bestFor(backups, key);
    setBackupId(having?.id ?? "");
  }

  function chooseBackup(chosenId: string) {
    wanted.current = chosenId;
    setBackupId(chosenId);
  }

  const refused = refusal();
  function refusal(): Reason | null {
    if (!chosen) {
      return null;
    }
    if (choices.length === 0) {
      return whyNone(chosen.name, now);
    }
    if (subject === redis || !database) {
      return null;
    }
    if (postgres === null) {
      return { text: "PostgreSQL does not answer, so no database can be restored right now.", way: "logs" };
    }
    if (!postgres.ready) {
      return versionReason(postgres);
    }
    if (database.restore) {
      return restoreReason(database.restore);
    }
    if (database.test === "failed") {
      return { text: `The backup of ${displayText(database.name)} from ${momentIn(backup?.made_at ?? "")} did not pass its test. Choose another one.` };
    }
    if (room && database.size_bytes !== null && database.size_bytes > room.free_bytes) {
      return { text: `There is not enough room${way === "back" ? "" : " for a second copy"}: ${roomText(database.size_bytes, room.free_bytes)}`, way: "room" };
    }
    return null;
  }

  const taken = [...(present ?? []), ...kept.map(({ name }) => name)];
  const at = backup ? momentIn(backup.made_at) : "";

  return (
    <BackupDialog<Accepted>
      {...rest}
      title="Restore from a backup"
      confirm={!chosen ? "Restore" : subject === redis ? "Replace Redis data" : chosen.state === "deleted" ? "Bring it back" : way === "back" ? "Restore database" : way === "replace" ? "Replace database" : "Make the copy"}
      incomplete={!chosen || !backup}
      passwordFirst={Boolean(start.database && way === "back")}
      refusal={
        refused ? (
          <p className="backup-refusal" role="status">
            {refused.text}
            <WayButton way={refused.way} go={go} />
          </p>
        ) : undefined
      }
      send={(password) => restoreBackup(request(), password, csrf)}
      onDone={({ id: run = "" }) => backup && onStarted(run, request(), backup)}
    >
      {(submitting) => (
        <>
          <div className="field-stack">
            <label htmlFor={`${id}-what`}>What</label>
            <select id={`${id}-what`} value={subject} disabled={submitting} onChange={(event) => choose(event.target.value)}>
              {subject ? null : <option value="">Choose what to restore</option>}
              {subjects.map(({ key, name, state }) => (
                <option key={key} value={key}>
                  {key === redis ? "Redis, all keys" : `${displayText(name)}${notHere[state]}`}
                </option>
              ))}
            </select>
            {choices.length > 0 ? (
              <>
                <label htmlFor={`${id}-from`}>From</label>
                <select id={`${id}-from`} value={backupId} disabled={submitting} onChange={(event) => chooseBackup(event.target.value)}>
                  {choices.map((one) => (
                    <option key={one.id} value={one.id}>
                      {fromText(one, subject)}
                    </option>
                  ))}
                </select>
              </>
            ) : null}
          </div>
          {refused || !chosen || !backup ? null : (
            <>
              {subject === redis ? (
                <p>
                  All keys of all projects go back to {at}, and Redis is away for some seconds. Users and passwords stay as they are.
                  The present data is kept until you delete it.
                </p>
              ) : way === "back" ? (
                <p>
                  <Name value={chosen.name} /> {chosen.state === "deleted" ? "comes back under its name" : "is made on this server"} as it was {at},
                  with the user and password from then.
                </p>
              ) : (
                <Ways
                  submitting={submitting}
                  way={way}
                  copy={<Name value={freeName(chosen.name, "from", backup.made_at, taken)} />}
                  before={<Name value={freeName(chosen.name, "before", new Date().toISOString(), taken)} />}
                  since={duration(sinceMs(backup.made_at))}
                  onChoose={setChosenWay}
                />
              )}
              {database && database.test !== "passed" ? (
                <p className="field-hint">
                  Nobody has tested yet whether this backup can be restored. If it cannot, nothing changes.
                </p>
              ) : null}
              {way === "beside" ? null : (
                <p className="field-hint">If somebody broke into this application, the backup can hold what they left there.</p>
              )}
              {runs(now.backup) ? (
                <p className="field-hint">
                  This waits for the backup that is running.{" "}
                  {onStopBackup ? (
                    <button type="button" className="link-button" onClick={onStopBackup}>
                      Stop the backup
                    </button>
                  ) : null}
                </p>
              ) : null}
            </>
          )}
        </>
      )}
    </BackupDialog>
  );

  function request(): RestoreRequest {
    return subject === redis
      ? { backup_id: backupId, what: "redis", way: "replace" }
      : { backup_id: backupId, what: "database", database: chosen?.name ?? "", way };
  }
}

type WaysProps = {
  way: RestoreWay;
  submitting: boolean;
  copy: ReactNode;
  before: ReactNode;
  /** How long ago the backup was made. */
  since: string;
  onChoose: (way: RestoreWay) => void;
};

/** Two ways, and the one that changes nothing comes first. */
function Ways({ way, submitting, copy, before, since, onChoose }: WaysProps) {
  const name = useId();
  return (
    <fieldset className="choice-list" disabled={submitting}>
      <legend className="visually-hidden">Where it goes</legend>
      <Choice
        name={name}
        value="beside"
        title="Beside the present database"
        about={<>Makes a copy named {copy}. Your application goes on. Look at the copy and take back what you need.</>}
        checked={way === "beside"}
        onChange={() => onChoose("beside")}
      />
      <Choice
        name={name}
        value="replace"
        title="In place of the present database"
        about={
          <>
            Your application gets the state of the backup and is away for some seconds. What was written in the last {since} is then only
            in the present database, which is kept as {before}.
          </>
        }
        checked={way === "replace"}
        onChange={() => onChoose("replace")}
      />
    </fieldset>
  );
}

/** "Today, 02:41 UTC, 11 hours ago", and what is wrong with it. */
function fromText(backup: Backup, subject: string): string {
  const database = backup.databases.find(({ name }) => keyOf(name) === subject);
  const test = database?.test ?? "passed";
  const note = test === "failed" ? "test failed" : test === "passed" ? "" : "not tested";
  return [moment(backup.made_at), sinceThen(backup.made_at), backup.server ? `from ${displayText(backup.server)}` : "", note].filter(Boolean).join(", ");
}
