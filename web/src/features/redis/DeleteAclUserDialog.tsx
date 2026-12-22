import DestructiveDialog, { type DestructiveDialogState } from "../../components/DestructiveDialog";
import { displayText } from "../../text/displayText";

export default function DeleteAclUserDialog({ username, ...state }: DestructiveDialogState & { username: string }) {
  return (
    <DestructiveDialog
      {...state}
      title="Delete Redis user"
      intro={
        <>
          This removes the ACL user <span className="bidi-isolate identifier">{displayText(username)}</span>. Existing
          Redis connections for that user are terminated. Keys are not deleted. This cannot be undone.
        </>
      }
      nameLabel="Confirm username"
      name={username}
      confirmLabel="Delete"
    />
  );
}
