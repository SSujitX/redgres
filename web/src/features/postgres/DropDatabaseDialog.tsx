import DestructiveDialog, { type DestructiveDialogState } from "../../components/DestructiveDialog";
import { momentIn } from "../backups/backupText";
import type { DropRefusal } from "../backups/dropRefusal";
import { displayText } from "../../text/displayText";

type DropDatabaseDialogProps = DestructiveDialogState & {
  database: string;
  /** The newest backup was downloaded, and the owner has to say that he has the file. */
  asksForFile: boolean;
  /** When that backup was made, or empty when this page does not know it. */
  fileAt: string;
  haveFile: boolean;
  /** Why its backup forbids it. */
  refusal: DropRefusal | null;
  onHaveFileChange: (have: boolean) => void;
  onOpenBackups: () => void;
};

export default function DropDatabaseDialog({
  database,
  asksForFile,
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
          This is DROP DATABASE in PostgreSQL. For 30&nbsp;days you can bring it back on the page Backups, without what
          was written since the last backup.
        </>
      }
      nameLabel="Confirm database name"
      name={database}
      confirmLabel="Delete database"
    >
      {refusal ? (
        <p className="form-warning" role="alert">
          {refusal.text}
          {refusal.leads ? (
            <>
              {" "}
              <button type="button" className="link-button" onClick={onOpenBackups}>
                Backups
              </button>
            </>
          ) : null}
        </p>
      ) : null}
      {asksForFile ? (
        <label className="care-agree">
          <input
            type="checkbox"
            checked={haveFile}
            aria-disabled={state.submitting || undefined}
            onChange={(event) => state.submitting || onHaveFileChange(event.target.checked)}
          />
          I have the file {fileAt ? `from ${momentIn(fileAt)}` : "of the last backup"}
        </label>
      ) : null}
    </DestructiveDialog>
  );
}
