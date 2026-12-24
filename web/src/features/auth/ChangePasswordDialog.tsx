import { useEffect, useId, useState, type RefObject, type KeyboardEvent } from "react";
import { changePassword, errorMessage, type TerminalAfterChange } from "../../api/auth";
import Dialog from "../../components/Dialog";
import { lockoutMessage } from "./LockoutText";
import { useLockout } from "./useLockout";

type ChangePasswordDialogProps = {
  csrf: string;
  returnFocusRef?: RefObject<HTMLElement | null>;
  onClose: () => void;
  onSuccess: (terminal?: TerminalAfterChange) => void;
};

const wrongCurrent = "Current password is incorrect.";
const unavailable = "Redgres did not answer, so your password may still be the old one.";
const minimumLength = 15;

export default function ChangePasswordDialog({
  csrf,
  returnFocusRef,
  onClose,
  onSuccess,
}: ChangePasswordDialogProps) {
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [fieldError, setFieldError] = useState("");
  /** Fields the reader has finished with: a password still being typed is not a mistake yet. */
  const [left, setLeft] = useState({ next: false, confirm: false });
  const lockout = useLockout(() => setError(""));
  const [submitting, setSubmitting] = useState(false);
  const errorId = useId();
  const nextId = useId();
  const confirmId = useId();

  // Clear secrets on unmount so they never linger in component state.
  useEffect(() => {
    return () => {
      setCurrent("");
      setNext("");
      setConfirm("");
    };
  }, []);

  function close() {
    setCurrent("");
    setNext("");
    setConfirm("");
    setError("");
    setFieldError("");
    onClose();
  }

  async function handleConfirm() {
    setError("");
    setFieldError("");
    lockout.clear();
    setSubmitting(true);
    try {
      const result = await changePassword(csrf, current, next);
      if (result.status === 200) {
        setCurrent("");
        setNext("");
        setConfirm("");
        onSuccess(result.body.terminal);
        return;
      }
      if (result.status === 403 && result.body.error?.code === "reauth_required") {
        setError(wrongCurrent);
      } else if (result.status === 422 && result.body.error?.fields?.new_password === "too_long") {
        setFieldError("This password is too long.");
      } else if (result.status === 422) {
        setFieldError("Use at least 15 characters, and not your username.");
      } else if (result.status === 429) {
        lockout.start(result.retryAfter);
        setError(errorMessage(result.body, "Too many attempts. Try again later."));
      } else {
        setError(errorMessage(result.body, unavailable));
      }
    } catch {
      setError(unavailable);
    } finally {
      setSubmitting(false);
    }
  }

  /** Enter says "done", so what is wrong may be said now. */
  function showProblemsOnEnter(event: KeyboardEvent) {
    if (event.key === "Enter") {
      setLeft({ next: true, confirm: confirm !== "" });
    }
  }

  // Characters as the server counts them, not UTF-16 units.
  const tooShort = Array.from(next).length < minimumLength;
  const nextProblem = left.next && next !== "" && tooShort ? `Use at least ${minimumLength} characters.` : fieldError;
  const differs = left.confirm ? confirm !== next : !next.startsWith(confirm);
  const confirmProblem = confirm !== "" && differs ? "The two passwords do not match." : "";

  return (
    <Dialog
      title="Change password"
      intro="You will sign in again with the new password. It also opens the terminal, if that is on. All API keys stop working."
      confirmLabel="Change password"
      incomplete={lockout.locked || current === "" || tooShort || confirm !== next}
      submitting={submitting}
      error={lockout.locked ? lockoutMessage(error) : error}
      errorWait={lockout.locked ? lockout.text : ""}
      errorId={errorId}
      returnFocusRef={returnFocusRef}
      onCancel={close}
      onConfirm={() => void handleConfirm()}
    >
      <div className="field-stack">
        <label htmlFor="change-current-password">Current password</label>
        <input
          id="change-current-password"
          name="current_password"
          type="password"
          autoComplete="current-password"
          value={current}
          onChange={(event) => setCurrent(event.target.value)}
          required
          readOnly={submitting}
          aria-invalid={error && !lockout.locked ? true : undefined}
          aria-describedby={error ? errorId : undefined}
        />
      </div>
      <div className="field-stack">
        <label htmlFor="change-new-password">New password</label>
        <input
          id="change-new-password"
          name="new_password"
          type="password"
          autoComplete="new-password"
          value={next}
          onChange={(event) => {
            setNext(event.target.value);
            setFieldError("");
          }}
          onBlur={() => setLeft((value) => ({ ...value, next: true }))}
          onKeyDown={showProblemsOnEnter}
          required
          readOnly={submitting}
          aria-invalid={nextProblem ? true : undefined}
          aria-describedby={nextId}
        />
        {nextProblem ? (
          <p id={nextId} className="field-problem" role="alert">
            {nextProblem}
          </p>
        ) : (
          <p id={nextId} className="field-hint">
            At least {minimumLength} characters.
          </p>
        )}
      </div>
      <div className="field-stack">
        <label htmlFor="change-confirm-password">Confirm new password</label>
        <input
          id="change-confirm-password"
          name="confirm_password"
          type="password"
          autoComplete="new-password"
          value={confirm}
          onChange={(event) => setConfirm(event.target.value)}
          onBlur={() => setLeft((value) => ({ ...value, confirm: true }))}
          onKeyDown={showProblemsOnEnter}
          required
          readOnly={submitting}
          aria-invalid={confirmProblem ? true : undefined}
          aria-describedby={confirmProblem ? confirmId : undefined}
        />
        {confirmProblem ? (
          <p id={confirmId} className="field-problem" role="alert">
            {confirmProblem}
          </p>
        ) : null}
      </div>
      {/* The wait stands in the message beside the buttons. This is its voice, and what it says at the end. */}
      <p className="visually-hidden" role="status">
        {lockout.announcement}
      </p>
      {!lockout.locked && !error && lockout.text ? (
        <p className="muted-copy" aria-hidden="true">
          {lockout.text}
        </p>
      ) : null}
    </Dialog>
  );
}
