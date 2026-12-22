import RotateDialog, { type RotateDialogState } from "../../components/RotateDialog";

type RotatePasswordDialogProps = RotateDialogState & { username: string };

export default function RotatePasswordDialog({ username, ...state }: RotatePasswordDialogProps) {
  return (
    <RotateDialog
      {...state}
      name={username}
      nameLabel="Confirm username"
      intro="The old password stops working immediately and cannot be recovered. The new one is shown once. Update every application using this ACL user."
    />
  );
}
