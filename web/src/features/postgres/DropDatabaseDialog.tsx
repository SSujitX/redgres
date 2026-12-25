import DestructiveDialog, { type DestructiveDialogState } from "../../components/DestructiveDialog";
import { momentIn } from "../backups/backupText";
import { displayText } from "../../text/displayText";
import { cannotBeUndone } from "../../text/cannotBeUndone";

type DropDatabaseDialogProps = DestructiveDialogState & {
  database: string;
  /** Of the newest backup, when it was downloaded today. Empty otherwise. */
  fileAt: string;
  haveFile: boolean;
  /** Why its backup forbids it. */
  refusal: string;
  onHaveFileChange: (have: boolean) => void;
  onOpenBackups: () => void;
};

export default function DropDatabaseDialog({
  database,
  fileAt,
  haveFile,
  refusal,
  onHaveFileChange,
  onOpenBackups,
  ...state
}: DropDatabaseDialogProps) {
  return (
    <DestructiveDialog
      {...state}
      title="Delete this database?"
      intro={
        <>
          This deletes <span className="identifier bidi-isolate">{displayText(database)}</span> and everything in it.
          Open connections are closed. Its user is removed too, unless it owns another database.
          This is DROP DATABASE in PostgreSQL. {cannotBeUndone}
        </>
      }
      nameLabel="Confirm database name"
      name={database}
      confirmLabel="Delete database"
    >
      {refusal ? (
        <p className="form-warning" role="alert">
          {refusal}{" "}
          <button type="button" className="link-button" onClick={onOpenBackups}>
            Backups
          </button>
        </p>
      ) : null}
      {fileAt ? (
        <label className="care-agree">
          <input
            type="checkbox"
            checked={haveFile}
            aria-disabled={state.submitting || undefined}
            onChange={(event) => state.submitting || onHaveFileChange(event.target.checked)}
          />
          I have the file from {momentIn(fileAt)}
        </label>
      ) : null}
    </DestructiveDialog>
  );
}
