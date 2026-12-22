import { useId, useRef, type RefObject } from "react";
import { useFocusTrap } from "../../hooks/useFocusTrap";

type RotatePasswordDialogProps = {
  error: string;
  submitting: boolean;
  returnFocusRef?: RefObject<HTMLElement | null>;
  onCancel: () => void;
  onConfirm: () => void;
};

export default function RotatePasswordDialog({
  error,
  submitting,
  returnFocusRef,
  onCancel,
  onConfirm,
}: RotatePasswordDialogProps) {
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const titleId = useId();
  const errorId = useId();
  useFocusTrap(dialogRef, true, returnFocusRef);

  return (
    <div className="search-backdrop">
      <div
        ref={dialogRef}
        className="search-dialog acl-dialog acl-confirm"
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-busy={submitting}
        onKeyDown={(event) => {
          if (event.key === "Escape" && !submitting) {
            onCancel();
          }
        }}
      >
        <h2 id={titleId}>Rotate password?</h2>
        <p>
          This issues a new password. The previous credential stops working immediately and cannot be recovered.
        </p>
        {error ? (
          <p id={errorId} className="form-error" role="alert">
            {error}
          </p>
        ) : null}
        {/* Cancel comes first, so a repeated Enter on Rotate does not confirm. */}
        <div className="form-actions">
          <button
            type="button"
            className="text-button"
            onClick={() => {
              if (!submitting) {
                onCancel();
              }
            }}
            aria-disabled={submitting || undefined}
          >
            Cancel
          </button>
          <button
            type="button"
            className="primary-button"
            onClick={() => {
              if (!submitting) {
                onConfirm();
              }
            }}
            aria-disabled={submitting || undefined}
          >
            Rotate now
          </button>
        </div>
      </div>
    </div>
  );
}
