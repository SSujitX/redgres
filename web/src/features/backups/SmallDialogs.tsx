import { useState, type RefObject } from "react";
import { deleteBackup, deleteKept, exchangeKept, runBackupInstead, type Accepted, type Backup, type Backups, type Kept } from "../../api/backups";
import NameField from "../../components/NameField";
import { cannotBeUndone } from "../../text/cannotBeUndone";
import { plainSize } from "../server/words";
import BackupDialog from "./BackupDialog";
import { Name, Names } from "./BackupParts";
import { amountIs, freeName, moment, momentIn } from "./backupText";
import { usePresent } from "./usePresent";

type SmallDialogProps = {
  csrf: string;
  returnFocusRef: RefObject<HTMLElement | null>;
  onOutdated: () => void;
  onCancel: () => void;
};

type ExchangeDialogProps = SmallDialogProps & {
  kept: Kept;
  /** All that is kept, whose names are in use. */
  all: Kept[];
  onStarted: (id: string) => void;
};

/** Undo a restore, or put a copy in place. Both change the names, so nothing is lost by it. */
export function ExchangeDialog({ kept, all, csrf, onStarted, ...rest }: ExchangeDialogProps) {
  const present = usePresent();
  const undo = kept.state === "before";
  const redis = kept.what === "redis";
  const of = <Name value={kept.of} />;
  const away = redis ? "Redis is away for some seconds." : "Your application is away for some seconds.";
  return (
    <BackupDialog<Accepted>
      {...rest}
      title={undo ? "Undo this restore?" : redis ? "Use this data again?" : "Put the copy in place?"}
      intro={
        undo ? (
          <>
            {redis ? "Redis" : of} becomes again what it was before the restore. What was written since {momentIn(kept.made_at)}, is kept, but not in use.{" "}
            {away}
          </>
        ) : redis ? (
          <>
            All keys of all projects become again what they were {momentIn(kept.state_at)}. What was written since then is only in the present data, which is
            kept. {away}
          </>
        ) : (
          <>
            {of} gets the data of <Name value={kept.name} />. What was written since {momentIn(kept.state_at)}, is then only in the present database, which is
            kept as <Name value={freeName(kept.of, "before", new Date().toISOString(), [...(present ?? []), ...all.map(({ name }) => name)])} />. {away}
          </>
        )
      }
      confirm={undo ? "Undo restore" : redis ? "Replace Redis data" : "Replace database"}
      passwordFirst
      send={(password) => exchangeKept(kept.id, password, csrf)}
      onDone={({ id = "" }) => onStarted(id)}
    />
  );
}

/** The name of kept Redis data, which has none of its own. */
const redisName = "redis";

export function DeleteKeptDialog({ kept, csrf, onStarted, ...rest }: SmallDialogProps & { kept: Kept; onStarted: (id: string) => void }) {
  const [name, setName] = useState("");
  const redis = kept.what === "redis";
  const wanted = redis ? redisName : kept.name;
  const what = redis ? "The kept Redis data" : <Name value={kept.name} />;
  return (
    <BackupDialog<Accepted>
      {...rest}
      title={redis ? "Delete the kept data?" : kept.state === "copy" ? "Delete this copy?" : "Delete the kept database?"}
      intro={
        kept.state === "before" ? (
          <>
            {what} holds everything that was written up to {momentIn(kept.state_at)}. After this the restore cannot be undone.
          </>
        ) : (
          <>
            {what} is not in use. {cannotBeUndone}
          </>
        )
      }
      confirm={redis ? "Delete kept data" : kept.state === "copy" ? "Delete copy" : "Delete kept database"}
      danger
      incomplete={name !== wanted}
      send={(password) => deleteKept(kept.id, name, password, csrf)}
      onDone={({ id = "" }) => onStarted(id)}
    >
      {(submitting) => (
        <div className="field-stack">
          <NameField
            label={redis ? `Type ${redisName} to confirm` : "Confirm database name"}
            name="confirmation"
            value={name}
            readOnly={submitting}
            onChange={setName}
          />
        </div>
      )}
    </BackupDialog>
  );
}

export function DeleteBackupDialog({ backup, csrf, onDeleted, ...rest }: SmallDialogProps & { backup: Backup; onDeleted: () => void }) {
  const [agreed, setAgreed] = useState(false);
  const { last_of: lastOf } = backup;
  return (
    <BackupDialog
      {...rest}
      title="Delete this backup?"
      intro={`It is from ${momentIn(backup.made_at)}, and ${plainSize(backup.size_bytes)} large. ${cannotBeUndone}`}
      confirm="Delete backup"
      danger
      incomplete={lastOf.length > 0 && !agreed}
      passwordFirst={lastOf.length === 0}
      send={(password) => deleteBackup(backup.id, lastOf, password, csrf)}
      onDone={onDeleted}
    >
      {(submitting) =>
        lastOf.length > 0 ? (
          <>
            <p>
              It is the last good backup of {lastOf.length === 1 ? "a database that was" : `${lastOf.length} databases that were`} deleted:{" "}
              <Names values={lastOf} />
            </p>
            <label className="care-agree">
              <input
                type="checkbox"
                data-autofocus
                checked={agreed}
                aria-disabled={submitting || undefined}
                onChange={(event) => submitting || setAgreed(event.target.checked)}
              />
              {lastOf.length === 1 ? "It can never come back after this" : "They can never come back after this"}
            </label>
          </>
        ) : null
      }
    </BackupDialog>
  );
}

type MakeRoomDialogProps = SmallDialogProps & {
  room: NonNullable<Backups["room"]>;
  /** What the server would delete for the new one. */
  goes: Backup[];
  onStarted: (id: string) => void;
  onKeepAll: () => void;
};

/** There is no room for another backup beside all others. The owner reads which ones go, before any of them does. */
export function MakeRoomDialog({ room, goes, csrf, onStarted, onKeepAll, ...rest }: MakeRoomDialogProps) {
  const { free_bytes: free, least_bytes: least, want_bytes: want } = room;
  const one = goes.length === 1;
  const after = free + goes.reduce((sum, { size_bytes }) => sum + size_bytes, 0);
  return (
    <BackupDialog<Accepted>
      {...rest}
      title={one ? "Delete a backup to make room?" : "Delete backups to make room?"}
      intro={
        <>
          The new backup needs about {plainSize(after < want ? least : want)}, and {amountIs(free)} free. So {one ? "this one is" : "these are"} deleted first:
        </>
      }
      confirm="Delete and back up"
      danger
      send={(password) =>
        runBackupInstead(
          goes.map(({ id }) => id),
          password,
          csrf,
        )
      }
      onDone={({ id = "" }) => onStarted(id)}
    >
      {(submitting) => (
        <>
          <ul className="backup-goes">
            {goes.map(({ id, made_at, size_bytes }) => (
              <li key={id}>
                {moment(made_at)}, {plainSize(size_bytes)}
              </li>
            ))}
          </ul>
          <p>
            The newest one that passed its test stays, and the last good one of each database.
            {after < want ? " There is still no room for the restore test then, so the new one is only saved." : ""}
          </p>
          {free >= least ? (
            <p>
              Without the restore test there is room now.{" "}
              <button type="button" className="link-button" disabled={submitting} onClick={onKeepAll}>
                Delete nothing and skip the test
              </button>
            </p>
          ) : null}
        </>
      )}
    </BackupDialog>
  );
}
