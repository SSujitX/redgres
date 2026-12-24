import { useId, useRef, useState, type ReactNode, type RefObject } from "react";
import Dialog from "../../components/Dialog";
import NameField from "../../components/NameField";
import { identifierProblem, identifierRule, isValidIdentifier, suggestedOwner } from "./identifier";

export type NewDatabaseState = {
  error: string;
  submitting: boolean;
  returnFocusRef?: RefObject<HTMLElement | null>;
  onCancel: () => void;
  onSubmit: (database: string, owner: string) => void;
};

type NewDatabaseDialogProps = NewDatabaseState & {
  title: string;
  confirmLabel: string;
  databaseLabel: string;
  /** The database being copied, whose name the copy cannot have. */
  source?: string;
  hint: string;
  warning?: ReactNode;
};

/** Names a database and its project user. Create and Duplicate both ask for exactly this. */
export default function NewDatabaseDialog({
  title,
  confirmLabel,
  databaseLabel,
  source,
  hint,
  warning,
  error,
  submitting,
  returnFocusRef,
  onCancel,
  onSubmit,
}: NewDatabaseDialogProps) {
  const [database, setDatabase] = useState("");
  const [owner, setOwner] = useState("");
  const ownerEdited = useRef(false);
  const id = useId();
  const describedBy = [warning ? `${id}-warning` : "", `${id}-hint`, error ? `${id}-error` : ""]
    .filter(Boolean)
    .join(" ");

  return (
    <Dialog
      title={title}
      confirmLabel={confirmLabel}
      incomplete={!isValidIdentifier(database) || !isValidIdentifier(owner) || database === source}
      submitting={submitting}
      error={error}
      errorId={`${id}-error`}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => onSubmit(database, owner)}
    >
      <div className="field-stack">
        <NameField
          label={databaseLabel}
          name="database"
          hint={identifierRule}
          value={database}
          onChange={(value) => {
            setDatabase(value);
            if (!ownerEdited.current) {
              setOwner(suggestedOwner(value));
            }
          }}
          problem={
            database !== "" && database === source
              ? "The copy needs a name of its own."
              : identifierProblem(database)
          }
          describedBy={describedBy}
          readOnly={submitting}
        />
        <NameField
          label="Project user"
          name="owner"
          hint="Follows the database name until you change it."
          value={owner}
          onChange={(value) => {
            ownerEdited.current = true;
            setOwner(value);
          }}
          problem={identifierProblem(owner)}
          describedBy={describedBy}
          readOnly={submitting}
        />
      </div>
      {warning ? (
        <p id={`${id}-warning`} className="form-warning">
          {warning}
        </p>
      ) : null}
      <p id={`${id}-hint`} className="muted-copy">
        {hint}
      </p>
    </Dialog>
  );
}
