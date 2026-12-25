import { useEffect, useId, useRef, type ReactNode, type RefObject } from "react";
import Dialog from "./Dialog";
import NameField from "./NameField";

export const wrongOwnerPassword = "Your Redgres password is incorrect.";

/** What the page holds for a destructive dialog, so it can clear both secrets at every boundary. */
export type DestructiveDialogState = {
  confirmation: string;
  password: string;
  error: string;
  submitting: boolean;
  returnFocusRef?: RefObject<HTMLElement | null>;
  onConfirmationChange: (value: string) => void;
  onPasswordChange: (value: string) => void;
  onCancel: () => void;
  onConfirm: () => void;
};

type DestructiveDialogProps = DestructiveDialogState & {
  title: string;
  intro: ReactNode;
  nameLabel: string;
  /** The name that has to be typed. */
  name: string;
  confirmLabel: string;
  /** Between the text and the fields. */
  children?: ReactNode;
};

/** Destroying something takes its typed name and the owner's own password. */
export default function DestructiveDialog({
  title,
  intro,
  nameLabel,
  name,
  confirmLabel,
  children,
  confirmation,
  password,
  error,
  submitting,
  returnFocusRef,
  onConfirmationChange,
  onPasswordChange,
  onCancel,
  onConfirm,
}: DestructiveDialogProps) {
  const id = useId();
  const passwordRef = useRef<HTMLInputElement | null>(null);

  // A refused password is cleared, which disables the action. Go to the field to fix.
  useEffect(() => {
    if (error && !submitting && password === "") {
      passwordRef.current?.focus();
    }
  }, [error, submitting, password]);

  return (
    <Dialog
      title={title}
      intro={intro}
      confirmLabel={confirmLabel}
      danger
      incomplete={confirmation !== name || password === ""}
      submitting={submitting}
      error={error}
      errorId={`${id}-error`}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={onConfirm}
    >
      {children}
      <div className="field-stack">
        <NameField label={nameLabel} name="confirmation" value={confirmation} readOnly={submitting} onChange={onConfirmationChange} />
        <label htmlFor={`${id}-password`}>Your Redgres password</label>
        <input
          ref={passwordRef}
          id={`${id}-password`}
          name="owner_password"
          type="password"
          autoComplete="current-password"
          value={password}
          onChange={(event) => onPasswordChange(event.target.value)}
          readOnly={submitting}
          aria-describedby={error ? `${id}-error` : undefined}
        />
      </div>
    </Dialog>
  );
}
