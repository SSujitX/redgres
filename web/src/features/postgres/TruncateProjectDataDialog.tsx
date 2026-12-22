import DestructiveDialog, { type DestructiveDialogState } from "../../components/DestructiveDialog";
import { displayText } from "../../text/displayText";
import { cannotBeUndone } from "../../text/cannotBeUndone";

export default function TruncateProjectDataDialog({
  database,
  ...state
}: DestructiveDialogState & { database: string }) {
  return (
    <DestructiveDialog
      {...state}
      title="Truncate project data"
      intro={
        <>
          This removes all rows from all tables in{" "}
          <span className="identifier bidi-isolate">{displayText(database)}</span>. The tables stay, and the sequences
          they own restart. {cannotBeUndone}
        </>
      }
      nameLabel="Confirm database name"
      name={database}
      confirmLabel="Truncate tables"
    />
  );
}
