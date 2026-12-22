import { useEffect, useId, useRef, type FormEvent, type ReactNode, type RefObject } from "react";
import { ownsKey, useFocusTrap } from "../hooks/useFocusTrap";

type DialogProps = {
  title: string;
  intro?: ReactNode;
  children?: ReactNode;
  confirmLabel: string;
  danger?: boolean;
  /** What is entered so far cannot be sent. */
  incomplete?: boolean;
  /** A request is running: the dialog neither closes nor sends again, and focus stays where it is. */
  submitting: boolean;
  loading?: boolean;
  returnFocusRef?: RefObject<HTMLElement | null>;
  onCancel: () => void;
  onConfirm: () => void;
};

/**
 * Every dialog of a feature: focus stays inside and goes back to the control
 * that opened it, Escape cancels, and the actions stay in view. Cancel comes
 * before the confirming action, in the markup as on screen.
 */
export default function Dialog({
  title,
  intro,
  children,
  confirmLabel,
  danger = false,
  incomplete = false,
  submitting,
  loading = false,
  returnFocusRef,
  onCancel,
  onConfirm,
}: DialogProps) {
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const titleId = useId();
  useFocusTrap(dialogRef, true, returnFocusRef);

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      const root = dialogRef.current;
      if (event.key === "Escape" && !event.isComposing && !submitting && root && ownsKey(root, event)) {
        onCancel();
      }
    }
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [submitting, onCancel]);

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (!submitting && !incomplete) {
      onConfirm();
    }
  }

  return (
    <div className="search-backdrop">
      <div
        ref={dialogRef}
        className="search-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-busy={submitting || loading}
      >
        <h2 id={titleId}>{title}</h2>
        {intro ? <p>{intro}</p> : null}
        <form onSubmit={handleSubmit}>
          {children}
          <div className="form-actions">
            <button
              type="button"
              className="text-button"
              aria-disabled={submitting || undefined}
              onClick={() => {
                if (!submitting) {
                  onCancel();
                }
              }}
            >
              Cancel
            </button>
            <button
              type="submit"
              className={danger ? "danger-button" : "primary-button"}
              disabled={incomplete}
              aria-disabled={submitting || undefined}
            >
              {confirmLabel}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}

/** What went wrong with the last attempt. */
export function DialogError({ id, children }: { id?: string; children: string }) {
  return children === "" ? null : (
    <p id={id} className="form-error" role="alert">
      {children}
    </p>
  );
}
