import {
  createContext,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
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
  /** Its text is the name of the dialog. */
  title: ReactNode;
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
  /** What the two answers to that are called, when nothing is edited here. */
  unsavedAnswers?: { stay: string; leave: string };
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

/**
 * The bar with the actions lies over the end of what scrolls. An error makes it higher, and so does a
 * narrow window: whatever its height is, what has the focus stays above it. It also stays there when
 * something above it grows, unless the owner has scrolled it away to read.
 */
function useClearOfActions(
  dialogRef: RefObject<HTMLElement | null>,
  actionsRef: RefObject<HTMLElement | null>,
  /** Changes with every answer to what was sent. */
  attempt: string,
  /** Text above the form that can come and go. */
  hasIntro: boolean,
) {
  const showFocused = useCallback(() => {
    const dialog = dialogRef.current;
    const actions = actionsRef.current;
    const focused = document.activeElement;
    if (dialog?.contains(focused) && focused !== dialog && !actions?.contains(focused)) {
      // Above the keyboard of a phone on its side the bar scrolls with the rest, and what went wrong with it.
      if (actions && getComputedStyle(actions).position === "static") {
        actions.querySelector(".form-error")?.scrollIntoView?.({ block: "nearest" });
      }
      focused?.scrollIntoView?.({ block: "nearest" });
    }
  }, [dialogRef, actionsRef]);

  useLayoutEffect(() => {
    const dialog = dialogRef.current;
    const actions = actionsRef.current;
    if (!dialog || !actions) {
      return;
    }
    const measure = () => dialog.style.setProperty("--actions-height", `${actions.offsetHeight}px`);
    measure();
    if (typeof ResizeObserver === "undefined") {
      return;
    }
    let inView = true;
    /** Of all the content, when the observer last saw it. */
    let height = 0;
    /** Where in the content the field stood then. */
    let field = { top: 0, bottom: 0 };
    /** How far the dialog went by itself. It is told so in a moment, with an event like that of the owner. */
    let own = -1;
    const find = () => {
      const { top, bottom } = (document.activeElement ?? dialog).getBoundingClientRect();
      const start = dialog.getBoundingClientRect().top - dialog.scrollTop;
      field = { top: top - start, bottom: bottom - start };
    };
    const judge = () => {
      const { top, bottom } = dialog.getBoundingClientRect();
      const room = Math.min(actions.getBoundingClientRect().top, bottom) - top;
      inView = field.top >= dialog.scrollTop && field.bottom <= dialog.scrollTop + room;
    };
    const look = () => {
      find();
      judge();
    };
    const show = () => {
      const before = dialog.scrollTop;
      showFocused();
      if (dialog.scrollTop !== before) {
        own = dialog.scrollTop;
      }
      find();
      inView = true;
    };
    const observer = new ResizeObserver((entries) => {
      measure();
      if (inView || entries.some(({ target }) => target === actions || target === dialog)) {
        show();
      } else {
        look();
      }
      height = dialog.scrollHeight;
    });
    // Growing content takes the field away too, also in the moment in which the owner scrolls, and the page may be told
    // of the scrolling first. So it counts where the field was before that.
    const onScroll = () => {
      if (dialog.scrollTop !== own) {
        (dialog.scrollHeight === height ? look : judge)();
      }
      own = -1;
    };
    // Safari and Firefox leave what gets the focus where it is, half behind the bar. Under a pointer that is still
    // down nothing may move, or the press would end on something else.
    let pressing = false;
    let late = false;
    const onFocus = () => {
      late = pressing;
      if (pressing) {
        look();
      } else {
        show();
      }
    };
    const onPress = () => {
      pressing = true;
    };
    const onPressed = () => {
      pressing = false;
      if (late) {
        onFocus();
      }
    };
    observer.observe(actions);
    observer.observe(dialog);
    for (const part of dialog.children) {
      observer.observe(part);
    }
    dialog.addEventListener("scroll", onScroll, { passive: true });
    dialog.addEventListener("focusin", onFocus);
    dialog.addEventListener("pointerdown", onPress);
    dialog.addEventListener("click", onPressed);
    dialog.addEventListener("keydown", onPressed);
    return () => {
      observer.disconnect();
      dialog.removeEventListener("scroll", onScroll);
      dialog.removeEventListener("focusin", onFocus);
      dialog.removeEventListener("pointerdown", onPress);
      dialog.removeEventListener("click", onPressed);
      dialog.removeEventListener("keydown", onPressed);
    };
  }, [dialogRef, actionsRef, showFocused, hasIntro]);

  // The answer sends the focus to the field to fix, and the owner may have scrolled that away.
  useEffect(showFocused, [attempt, showFocused]);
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
  unsavedAnswers = { stay: "Keep editing", leave: "Discard" },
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
  // Before the focus is set, which goes by it.
  useClearOfActions(dialogRef, actionsRef, `${submitting} ${error}`, Boolean(intro));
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

  useLayoutEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      const root = dialogRef.current;
      if (event.key === "Escape" && !event.isComposing && root && ownsKeys(root)) {
        cancel();
      }
    }
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- cancel looks at nothing else
  }, [submitting, onCancel, unsaved]);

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
    <div ref={backdropRef} className={question ? "search-backdrop question-backdrop" : "search-backdrop"} onMouseDown={onBackdropMouseDown}>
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
            <div className="form-buttons">
              <button type="button" className="text-button" aria-disabled={submitting || undefined} onClick={cancel}>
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
          </div>
        </form>
      </div>
      {asking || exit.question ? (
        <Dialog
          question
          title={exit.question ? "Leave without keeping it?" : "Close without keeping it?"}
          intro={exit.question ?? unsaved}
          cancelLabel={unsavedAnswers.stay}
          confirmLabel={unsavedAnswers.leave}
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
