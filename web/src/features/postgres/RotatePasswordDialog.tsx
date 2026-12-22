import RotateDialog, { type RotateDialogState } from "../../components/RotateDialog";

type RotatePasswordDialogProps = RotateDialogState & { database: string };

export default function RotatePasswordDialog({ database, ...state }: RotatePasswordDialogProps) {
  return (
    <RotateDialog
      {...state}
      name={database}
      nameLabel="Confirm database name"
      intro="The previous credentials stop working immediately. The new password is saved in the encrypted vault. Update every application using this project user."
    />
  );
}
