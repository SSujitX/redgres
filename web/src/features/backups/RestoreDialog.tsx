import { useId, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { restoreBackup, type Accepted, type Backup, type Backups, type BackupTest, type RestoreRequest, type RestoreWay } from "../../api/backups";
import Choice from "../../components/Choice";
import { displayText } from "../../text/displayText";
import BackupDialog from "./BackupDialog";
import { Name, WayButton, type Go } from "./BackupParts";
import {
  choiceOf,
  freeName,
  isForeign,
  isToCome,
  lastThrough,
  momentIn,
  restoreReason,
  roomText,
  sentence,
  testOfRedis,
  versionReason,
  whyMissing,
  type Reason,
} from "./backupText";
import { nextText, offText } from "./scheduleText";
import { runs } from "./useBackups";
import { usePresent } from "./usePresent";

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
/** So many earlier states of a database or of Redis can be there at once. */
const mostKept = 3;
const notHere = { here: "", deleted: " (deleted)", foreign: " (not on this server)" };
const ofDatabase = "database ";
const keyOf = (database: string) => ofDatabase + database;

function holds(backup: Backup, subject: string): boolean {
  return subject === redis ? backup.redis !== null : backup.databases.some(({ name }) => keyOf(name) === subject);
}

/** What the restore test said about it. */
function testIn(backup: Backup, subject: string): BackupTest {
  return subject === redis ? testOfRedis(backup) : (backup.databases.find(({ name }) => keyOf(name) === subject)?.test ?? "passed");
}

/** The newest that is good for it, or else the newest that has it. One from a file only when this server made none with it. */
function bestFor(backups: Backup[], subject: string): Backup | undefined {
  const all = backups.filter((backup) => holds(backup, subject));
  const own = all.filter(({ by }) => by !== "file");
  const having = own.length > 0 ? own : all;
  const good = having.find(
    (backup) =>
      testIn(backup, subject) === "passed" && (subject === redis || backup.databases.some(({ name, restore }) => keyOf(name) === subject && restore === "")),
  );
  return good ?? having[0];
}

/**
 * What a list offers for `subject`, held still while the list has the focus. Safari goes by the place of a choice: when an
 * entry came above it or went away, the next choice could stand in the field without the page knowing, and something else
 * came back.
 */
function useStill<T>(offer: T, subject = "") {
  const [held, setHeld] = useState<{ offer: T; subject: string } | null>(null);
  return [held?.subject === subject ? held.offer : offer, { onFocus: () => setHeld({ offer, subject }), onBlur: () => setHeld(null) }] as const;
}

/** Why there is no backup of a database, as far as the newest one tells. */
function whyNone(database: string, { backup, backups, schedule }: Backups): Reason {
  if (isForeign(database, backups)) {
    return restoreReason("not_allowed");
  }
  const lacks = lastThrough(backups)?.missing.find(({ name }) => name === database);
  if (lacks) {
    return { text: `There is no backup of this database. ${sentence(whyMissing(lacks.reason))}`, way: "logs" };
  }
  const next = schedule?.next_at ? `The next one runs ${nextText(schedule)}.` : `${offText(schedule)}, so make one first.`;
  return { text: `There is no backup of this database yet. ${runs(backup) ? "One is being made." : next}` };
}

export default function RestoreDialog({ now, start, csrf, go, onStarted, onStopBackup, ...rest }: RestoreDialogProps) {
  const id = useId();
  const present = usePresent();
  const { backups, deleted, kept, room, postgres } = now;
  const [subject, setSubject] = useState(() => (start.database ? keyOf(start.database) : ""));
  const [picked, setPicked] = useState(() =>
    start.backupId ? backups.find(({ id }) => id === start.backupId) : start.database ? bestFor(backups, keyOf(start.database)) : undefined,
  );
  const backupId = picked?.id ?? "";
  /** The backup that the owner chose. Another one stands in for it as long as it does not have what is chosen. */
  const wanted = useRef(start.backupId);
  const [chosenWay, setChosenWay] = useState<RestoreWay>("beside");

  const [keys, whatField] = useStill(
    useMemo(() => {
      const names = new Set(backups.flatMap(({ databases }) => databases.map(({ name }) => name)));
      if (start.database) {
        names.add(start.database);
      }
      // The last backup that has it can go meanwhile.
      if (subject.startsWith(ofDatabase)) {
        names.add(subject.slice(ofDatabase.length));
      }
      const all = [...names].sort((a, b) => a.localeCompare(b, "en")).map(keyOf);
      return subject === redis || backups.some((backup) => backup.redis) ? [...all, redis] : all;
    }, [backups, start.database, subject]),
  );
  const subjects = keys.map((key): Subject => {
    const name = key === redis ? "Redis" : key.slice(ofDatabase.length);
    const here = key === redis || present?.includes(name);
    return { key, name, state: here ? "here" : deleted.some((one) => one.name === name) ? "deleted" : present ? "foreign" : "here" };
  });

  const chosen = subjects.find(({ key }) => key === subject);
  const having = subject ? backups.filter((backup) => holds(backup, subject)) : backups;
  // The chosen one can go meanwhile, when a backup that ends makes room. It stays in the field, and the server says so.
  const gone = picked && !having.some(({ id }) => id === picked.id) ? [picked] : [];
  const [offered, fromField] = useStill([...having, ...gone], subject);
  const choices = offered.map((one) => backups.find(({ id }) => id === one.id) ?? one);
  const backup = choices.find((one) => one.id === backupId);
  const database = backup?.databases.find(({ name }) => keyOf(name) === subject);
  const way: RestoreWay = subject === redis ? "replace" : chosen && chosen.state !== "here" ? "back" : chosenWay;

  // The first backup of it has just ended.
  if (subject && !picked && having.length > 0) {
    setPicked(bestFor(having, subject));
  }

  function choose(key: string) {
    setSubject(key);
    setPicked(backups.find((one) => one.id === wanted.current && holds(one, key)) ?? bestFor(backups, key));
  }

  function chooseBackup(chosenId: string) {
    wanted.current = chosenId;
    setPicked(choices.find(({ id }) => id === chosenId));
  }

  const refused = refusal();
  function refusal(): Reason | null {
    if (!chosen) {
      return null;
    }
    if (choices.length === 0) {
      return whyNone(chosen.name, now);
    }
    if (subject === redis) {
      if (kept.filter(({ what }) => what === "redis").length >= mostKept) {
        return restoreReason("too_many_kept");
      }
      return backup && testOfRedis(backup) === "failed"
        ? { text: `The copy of Redis from ${momentIn(backup.made_at)} did not pass its test. Choose another one.` }
        : null;
    }
    if (!database) {
      return null;
    }
    if (postgres === null) {
      return { text: "PostgreSQL does not answer, so no database can be restored right now.", way: "logs" };
    }
    if (!postgres.ready) {
      return versionReason(postgres);
    }
    // The server cannot read a dump of 1.3.0 that failed its test, and calls it damaged.
    if (database.test === "failed") {
      return { text: `The backup of ${displayText(database.name)} from ${momentIn(backup?.made_at ?? "")} did not pass its test. Choose another one.` };
    }
    if (database.restore) {
      return restoreReason(database.restore, database.restore === "postgres_differs" ? { detail: backup?.postgres, here: postgres.version } : {});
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
      confirm={
        !chosen
          ? "Restore"
          : subject === redis
            ? "Replace Redis data"
            : chosen.state === "deleted"
              ? "Bring it back"
              : way === "back"
                ? "Restore database"
                : way === "replace"
                  ? "Replace database"
                  : "Make the copy"
      }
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
            <select id={`${id}-what`} value={subject} disabled={submitting} {...whatField} onChange={(event) => choose(event.target.value)}>
              {/* Hidden and not taken away, so that no other entry moves: see useStill. */}
              <option value="" hidden={subject !== ""} disabled={subject !== ""}>
                Choose what to restore
              </option>
              {subjects.map(({ key, name, state }) => (
                <option key={key} value={key}>
                  {key === redis ? "Redis, all keys" : `${displayText(name)}${notHere[state]}`}
                </option>
              ))}
            </select>
            {choices.length > 0 ? (
              <>
                <label htmlFor={`${id}-from`}>From</label>
                <select id={`${id}-from`} value={backupId} disabled={submitting} {...fromField} onChange={(event) => chooseBackup(event.target.value)}>
                  {choices.map((one) => (
                    <option key={one.id} value={one.id}>
                      {choiceOf(one, testIn(one, subject))}
                    </option>
                  ))}
                </select>
              </>
            ) : null}
          </div>
          {refused || !chosen || !backup ? null : (
            <>
              {backup.by === "file" ? <p>This backup comes from a file and not from this server. Restore it only when you know who made it.</p> : null}
              {subject === redis ? (
                <p>
                  All keys of all projects go back to {at}, and Redis is away for some seconds. Users and passwords stay as they are. The present data is kept
                  until you delete it.
                </p>
              ) : way === "back" ? (
                <p>
                  <Name value={chosen.name} /> {chosen.state === "deleted" ? "comes back under its name" : "is made on this server"} as it was {at}, with the
                  user and password from then.
                </p>
              ) : (
                <Ways
                  submitting={submitting}
                  way={way}
                  copy={<Name value={freeName(chosen.name, "from", backup.made_at, taken)} />}
                  before={<Name value={freeName(chosen.name, "before", new Date().toISOString(), taken)} />}
                  since={isToCome(backup.made_at) ? "the backup" : `${at},`}
                  onChoose={setChosenWay}
                />
              )}
              {testIn(backup, subject) !== "passed" ? (
                <p className="field-hint">Nobody has tested yet whether this backup can be restored. If it cannot, nothing changes.</p>
              ) : null}
              {way === "beside" ? null : (
                <p className="field-hint">
                  If somebody broke into {subject === redis ? "one of your applications" : "this application"}, take a backup from before that day.
                </p>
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
  /** When the backup was made. */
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
            Your application gets the state of the backup and is away for some seconds. What was written since {since} is then only in the present database,
            which is kept as {before}.
          </>
        }
        checked={way === "replace"}
        onChange={() => onChoose("replace")}
      />
    </fieldset>
  );
}
