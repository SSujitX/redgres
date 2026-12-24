import RotateDialog, { type RotateDialogState } from "../../components/RotateDialog";

type RotatePasswordDialogProps = RotateDialogState & {
  username: string;
  /** The vault can keep the new password. Null while nobody knows. */
  saved: boolean | null;
};

export default function RotatePasswordDialog({ username, saved, ...state }: RotatePasswordDialogProps) {
  return (
    <RotateDialog
      {...state}
      name={username}
      nameLabel="Confirm username"
      intro={`The old password stops working immediately. ${
        saved === null ? "" : `The new one is ${saved ? "saved in the encrypted vault" : "shown once"}. `
      }Update every application using this ACL user.`}
    />
  );
}
