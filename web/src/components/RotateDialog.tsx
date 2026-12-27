import { useId, useState, type ReactNode, type RefObject } from "react";
import Dialog from "./Dialog";
import NameField from "./NameField";

export type RotateDialogState = {
  error: string;
  submitting: boolean;
  returnFocusRef?: RefObject<HTMLElement | null>;
  onCancel: () => void;
  /** Receives the name as it was typed. */
  onConfirm: (confirmation: string) => void;
};

type RotateDialogProps = RotateDialogState & {
  intro: ReactNode;
  nameLabel: string;
  /** The name that has to be typed. */
  name: string;
  /** Below the name. */
  children?: ReactNode;
};

/** Rotating cuts off every application that still has the old password, so it takes the typed name. */
export default function RotateDialog({
  intro,
  nameLabel,
  name,
  children,
  error,
  submitting,
  returnFocusRef,
  onCancel,
  onConfirm,
}: RotateDialogProps) {
  const [confirmation, setConfirmation] = useState("");
  const errorId = useId();
  return (
    <Dialog
      title="Rotate password?"
      intro={intro}
      confirmLabel="Rotate now"
      incomplete={confirmation !== name}
      submitting={submitting}
      error={error}
      errorId={errorId}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => onConfirm(confirmation)}
    >
      <div className="field-stack">
        <NameField
          label={nameLabel}
          name="confirmation"
          value={confirmation}
          onChange={setConfirmation}
          invalid={error !== ""}
          describedBy={error ? errorId : undefined}
          readOnly={submitting}
        />
      </div>
      {children}
    </Dialog>
  );
}
