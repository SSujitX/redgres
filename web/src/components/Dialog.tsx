import { useEffect, useId, useRef, type FormEvent, type ReactNode, type RefObject } from "react";
import { ownsKey, useFocusTrap } from "../hooks/useFocusTrap";

type DialogProps = {
  title: string;
  intro?: ReactNode;
  children?: ReactNode;
  /** Without one the dialog only shows something. */
  confirmLabel?: string;
  cancelLabel?: string;
  /** For content that needs the width, such as a row or a list of changes. */
  wide?: boolean;
  danger?: boolean;
  /** What is entered so far cannot be sent. */
  incomplete?: boolean;
  /** A request is running: the dialog neither closes nor sends again, and focus stays where it is. */
  submitting: boolean;
  loading?: boolean;
  returnFocusRef?: RefObject<HTMLElement | null>;
  onCancel: () => void;
  onConfirm?: () => void;
};

/** A CSS time in milliseconds. The build writes `120ms` as `.12s`. */
function milliseconds(value: string): number {
  const time = parseFloat(value);
  return /[^m]s\s*$/.test(value) ? time * 1000 : time;
}

/** Fades the dialog out before it is taken away. Without animations it goes at once. */
function fadeOut(element: HTMLElement | null, done: () => void) {
  const duration = element ? milliseconds(getComputedStyle(element).getPropertyValue("--motion-fast")) : 0;
  if (!element || typeof element.animate !== "function" || !(duration > 0)) {
    done();
    return;
  }
  const fade = element.animate({ opacity: [1, 0] }, { duration, easing: "ease", fill: "forwards" });
  fade.finished.then(done, done);
}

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
  cancelLabel = "Cancel",
  wide = false,
  danger = false,
  incomplete = false,
  submitting,
  loading = false,
  returnFocusRef,
  onCancel,
  onConfirm,
}: DialogProps) {
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const backdropRef = useRef<HTMLDivElement | null>(null);
  const leaving = useRef(false);
  const titleId = useId();
  useFocusTrap(dialogRef, true, returnFocusRef);

  function cancel() {
    if (!submitting && !leaving.current) {
      leaving.current = true;
      fadeOut(backdropRef.current, onCancel);
    }
  }

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      const root = dialogRef.current;
      if (event.key === "Escape" && !event.isComposing && root && ownsKey(root, event)) {
        cancel();
      }
    }
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [submitting, onCancel]);

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (!submitting && !incomplete && !leaving.current) {
      onConfirm?.();
    }
  }

  return (
    <div ref={backdropRef} className="search-backdrop">
      <div
        ref={dialogRef}
        className={wide ? "search-dialog dialog-wide" : "search-dialog"}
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
              onClick={cancel}
            >
              {cancelLabel}
            </button>
            {confirmLabel ? (
              <button
                type="submit"
                className={danger ? "danger-button" : "primary-button"}
                disabled={incomplete}
                aria-disabled={submitting || undefined}
              >
                {confirmLabel}
              </button>
            ) : null}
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
