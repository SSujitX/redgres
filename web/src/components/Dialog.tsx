import {
  createContext,
  useEffect,
  useId,
  useRef,
  useState,
  type FormEvent,
  type KeyboardEvent as ReactKeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type ReactNode,
  type RefObject,
} from "react";
import { ownsKeys, useFocusTrap } from "../hooks/useFocusTrap";
import { useUnsavedGuard } from "./leaveGuard";

type DialogProps = {
  title: string;
  intro?: ReactNode;
  children?: ReactNode;
  /** Without one the dialog only shows something. */
  confirmLabel?: string;
  cancelLabel?: string;
  /**
   * For content that needs the width, such as a row or a list of changes. What has
   * the class `dialog-scroll` then scrolls alone, and everything else stays in view.
   */
  wide?: boolean;
  /** Has a field in which Enter starts a new line. The button then shows the keys that send. */
  multiline?: boolean;
  danger?: boolean;
  /** What is entered so far cannot be sent. */
  incomplete?: boolean;
  /** A request is running: the dialog neither closes nor sends again, and focus stays where it is. */
  submitting: boolean;
  loading?: boolean;
  /** What went wrong with the last attempt. It stands beside the actions. */
  error?: string;
  /** Counts down after the error, for the eyes only. */
  errorWait?: string;
  errorId?: string;
  /** What closing would lose, as a sentence. Closing and leaving the page then ask first. */
  unsaved?: string;
  /** Asks about leaving, so it lies above every other dialog. */
  question?: boolean;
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

const sendKeys = /Mac|iPhone|iPad/.test(navigator.platform) ? "⌘ Enter" : "Ctrl Enter";

/** What went wrong, for the field that is to blame. */
export const DialogError = createContext({ id: "", text: "" });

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
  multiline = false,
  danger = false,
  incomplete = false,
  submitting,
  loading = false,
  error = "",
  errorWait = "",
  errorId,
  unsaved = "",
  question = false,
  returnFocusRef,
  onCancel,
  onConfirm,
}: DialogProps) {
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const backdropRef = useRef<HTMLDivElement | null>(null);
  const actionsRef = useRef<HTMLDivElement | null>(null);
  const leaving = useRef(false);
  const [asking, setAsking] = useState(false);
  const titleId = useId();
  const messageId = errorId ?? `${titleId}-error`;
  useFocusTrap(dialogRef, true, returnFocusRef);
  const exit = useUnsavedGuard(unsaved, onCancel);

  function close() {
    if (!leaving.current) {
      leaving.current = true;
      fadeOut(backdropRef.current, onCancel);
    }
  }

  function cancel() {
    if (submitting) {
      return;
    }
    if (unsaved) {
      setAsking(true);
    } else {
      close();
    }
  }

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      const root = dialogRef.current;
      if (event.key === "Escape" && !event.isComposing && root && ownsKeys(root)) {
        cancel();
      }
    }
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [submitting, onCancel, unsaved]);

  /** The message can make the actions taller. The field to type in again stays clear of them. */
  useEffect(() => {
    const dialog = dialogRef.current;
    const actions = actionsRef.current;
    const field = document.activeElement;
    if (error && dialog && actions && field && dialog.contains(field) && !actions.contains(field)) {
      const covered = field.getBoundingClientRect().bottom + 8 - actions.getBoundingClientRect().top;
      dialog.scrollTop += Math.max(0, covered);
    }
  }, [error]);

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (!submitting && !incomplete && !leaving.current) {
      onConfirm?.();
    }
  }

  /** A press beside the dialog would move focus to the page behind it. */
  function onBackdropMouseDown(event: ReactMouseEvent) {
    if (event.target === event.currentTarget) {
      event.preventDefault();
    }
  }

  /** In a field with several lines Enter starts a new one, so there it takes Ctrl or Cmd to send. */
  function onFormKeyDown(event: ReactKeyboardEvent<HTMLFormElement>) {
    if (event.key === "Enter" && (event.ctrlKey || event.metaKey) && event.target instanceof HTMLTextAreaElement) {
      event.preventDefault();
      event.currentTarget.requestSubmit();
    }
  }

  return (
    <div
      ref={backdropRef}
      className={question ? "search-backdrop question-backdrop" : "search-backdrop"}
      onMouseDown={onBackdropMouseDown}
    >
      <div
        ref={dialogRef}
        className={wide ? "search-dialog dialog-wide" : "search-dialog"}
        role="dialog"
        tabIndex={-1}
        aria-modal="true"
        aria-labelledby={titleId}
        aria-busy={submitting || loading}
      >
        <h2 id={titleId}>{title}</h2>
        {intro ? <p>{intro}</p> : null}
        <form onSubmit={handleSubmit} onKeyDown={onFormKeyDown}>
          <DialogError value={{ id: messageId, text: error }}>{children}</DialogError>
          <div ref={actionsRef} className="form-actions">
            {error === "" ? null : (
              <p id={messageId} className="form-error" role="alert">
                {error}
                {errorWait ? (
                  <span className="metric" aria-hidden="true">
                    {" "}
                    {errorWait}
                  </span>
                ) : null}
              </p>
            )}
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
                aria-keyshortcuts={multiline ? "Control+Enter Meta+Enter" : undefined}
              >
                {confirmLabel}
                {multiline ? (
                  <span className="send-keys" aria-hidden="true">
                    {sendKeys}
                  </span>
                ) : null}
              </button>
            ) : null}
          </div>
        </form>
      </div>
      {asking || exit.question ? (
        <Dialog
          question
          title={exit.question ? "Leave without keeping it?" : "Close without keeping it?"}
          intro={exit.question ?? unsaved}
          cancelLabel="Keep editing"
          confirmLabel="Discard"
          danger
          submitting={false}
          onCancel={() => {
            setAsking(false);
            exit.stay();
          }}
          onConfirm={exit.question ? exit.leave : close}
        />
      ) : null}
    </div>
  );
}
