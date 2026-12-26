import DestructiveDialog, { type DestructiveDialogState } from "../../components/DestructiveDialog";
import { momentIn } from "../backups/backupText";
import type { DropRefusal } from "../backups/dropRefusal";
import { displayText } from "../../text/displayText";

type DropDatabaseDialogProps = DestructiveDialogState & {
  database: string;
  /** Why no restore can bring it back, empty when one can, or null when nobody knows. */
  gone: string | null;
  /** The newest backup was downloaded, and the owner has to say that they have the file. */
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
  gone,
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
          This deletes <span className="identifier bidi-isolate">{displayText(database)}</span> and everything in it.{" "}
          {gone === "" ? "For 30\u00a0days you can bring it back on the page Backup and restore, without what was written since the last backup." : gone}
        </>
      }
      nameLabel="Confirm database name"
      name={database}
      confirmLabel="Delete database"
    >
      <p>Open connections are closed. Its user is removed too, unless it owns another database.</p>
      {refusal ? (
        <p className="form-warning" role="alert">
          {refusal.text}
          {refusal.leads ? (
            <>
              {" "}
              <button type="button" className="link-button" onClick={onOpenBackups}>
                Backup and restore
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
