import { useState, type RefObject } from "react";
import { deleteBackup, deleteKept, exchangeKept, type Accepted, type Backup, type Kept } from "../../api/backups";
import NameField from "../../components/NameField";
import { cannotBeUndone } from "../../text/cannotBeUndone";
import { plainSize } from "../server/words";
import BackupDialog from "./BackupDialog";
import { Name, Names } from "./BackupParts";
import { momentIn } from "./backupText";

type SmallDialogProps = {
  csrf: string;
  returnFocusRef: RefObject<HTMLElement | null>;
  onOutdated: () => void;
  onCancel: () => void;
};

/** Undo a restore, or put a copy in place. Both change the names, so nothing is lost by it. */
export function ExchangeDialog({ kept, csrf, onStarted, ...rest }: SmallDialogProps & { kept: Kept; onStarted: (id: string) => void }) {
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
            {redis ? "Redis" : of} becomes again what it was before the restore. What was written since {momentIn(kept.made_at)} is
            then only in {redis ? "the data" : "a copy"}, which is kept. {away}
          </>
        ) : redis ? (
          <>
            All keys of all projects become again what they were {momentIn(kept.state_at)}. The present data is kept. {away}
          </>
        ) : (
          <>
            {of} gets the data of <Name value={kept.name} />, and the present database is kept beside it. {away}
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
      intro={`It is from ${momentIn(backup.made_at)} and ${plainSize(backup.size_bytes)} large. ${cannotBeUndone}`}
      confirm="Delete backup"
      danger
      incomplete={lastOf.length > 0 && !agreed}
      refusal={backup.newest_good ? <p className="backup-refusal">This is the newest backup that passed its test, so it stays.</p> : undefined}
      passwordFirst={lastOf.length === 0}
      send={(password) => deleteBackup(backup.id, lastOf, password, csrf)}
      onDone={onDeleted}
    >
      {(submitting) =>
        lastOf.length > 0 && !backup.newest_good ? (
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
