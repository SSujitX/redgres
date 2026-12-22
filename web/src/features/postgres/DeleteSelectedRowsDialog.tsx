import DestructiveDialog, { type DestructiveDialogState } from "../../components/DestructiveDialog";
import { displayText } from "../../text/displayText";

type DeleteSelectedRowsDialogProps = DestructiveDialogState & {
  schema: string;
  table: string;
  selectedCount: number;
};

export default function DeleteSelectedRowsDialog({
  schema,
  table,
  selectedCount,
  ...state
}: DeleteSelectedRowsDialogProps) {
  return (
    <DestructiveDialog
      {...state}
      title="Delete selected rows"
      intro={
        <>
          This deletes {selectedCount} selected {selectedCount === 1 ? "row" : "rows"} from{" "}
          <span className="identifier bidi-isolate">{displayText(`${schema}.${table}`)}</span>. This cannot be undone.
        </>
      }
      nameLabel="Confirm table name"
      name={table}
      confirmLabel="Delete"
    />
  );
}
