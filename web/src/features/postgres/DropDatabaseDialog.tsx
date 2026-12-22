import DestructiveDialog, { type DestructiveDialogState } from "../../components/DestructiveDialog";
import { displayText } from "../../text/displayText";
import { cannotBeUndone } from "../../text/cannotBeUndone";

export default function DropDatabaseDialog({ database, ...state }: DestructiveDialogState & { database: string }) {
  return (
    <DestructiveDialog
      {...state}
      title="Drop database"
      intro={
        <>
          This deletes <span className="identifier bidi-isolate">{displayText(database)}</span> and everything in it.
          Open connections are closed. Its user is removed too, unless it owns another database. {cannotBeUndone}
        </>
      }
      nameLabel="Confirm database name"
      name={database}
      confirmLabel="Drop database"
    />
  );
}
