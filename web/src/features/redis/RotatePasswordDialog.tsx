import { useState } from "react";
import RotateDialog, { type RotateDialogState } from "../../components/RotateDialog";

type RotatePasswordDialogProps = Omit<RotateDialogState, "onConfirm"> & {
  username: string;
  /** The vault can keep the new password. Null while nobody knows. */
  saved: boolean | null;
  onConfirm: (endConnections: boolean) => void;
};

export default function RotatePasswordDialog({ username, saved, onConfirm, ...state }: RotatePasswordDialogProps) {
  const [endConnections, setEndConnections] = useState(false);
  return (
    <RotateDialog
      {...state}
      name={username}
      nameLabel="Confirm username"
      intro={`The old password stops working immediately. ${
        saved === null ? "" : `The new one is ${saved ? "saved in the encrypted vault" : "shown once"}. `
      }Update every application using this ACL user.`}
      onConfirm={() => onConfirm(endConnections)}
    >
      <div className="rotate-connections">
        <label className="care-agree">
          <input
            type="checkbox"
            checked={endConnections}
            aria-disabled={state.submitting || undefined}
            aria-describedby="rotate-connections-hint"
            onChange={(event) => state.submitting || setEndConnections(event.target.checked)}
          />
          Also end its open connections
        </label>
        <p id="rotate-connections-hint" className="field-hint">
          Without this, a program that is connected now goes on until it closes its connection. Tick it when somebody else
          may know the old password.
        </p>
      </div>
    </RotateDialog>
  );
}
