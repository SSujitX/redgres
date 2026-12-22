import { useEffect, useId, useState, type RefObject } from "react";
import { changePassword, errorMessage } from "../../api/auth";
import Dialog, { DialogError } from "../../components/Dialog";
import LockoutText from "./LockoutText";
import { useLockout } from "./useLockout";

type ChangePasswordDialogProps = {
  csrf: string;
  returnFocusRef?: RefObject<HTMLElement | null>;
  onClose: () => void;
  onSuccess: () => void;
};

const wrongCurrent = "Current password is incorrect.";
const unavailable = "Password change is unavailable. Try again.";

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
  const lockout = useLockout(() => setError(""));
  const [submitting, setSubmitting] = useState(false);
  const errorId = useId();
  const fieldErrorId = useId();
  const lockoutId = useId();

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
    if (next !== confirm) {
      setFieldError("New passwords do not match.");
      return;
    }
    setSubmitting(true);
    try {
      const result = await changePassword(csrf, current, next);
      if (result.status === 200) {
        setCurrent("");
        setNext("");
        setConfirm("");
        onSuccess();
        return;
      }
      if (result.status === 403 && result.body.error?.code === "reauth_required") {
        setError(wrongCurrent);
      } else if (result.status === 422 && result.body.error?.fields?.new_password === "too_long") {
        setFieldError("New password is too long.");
      } else if (result.status === 422) {
        setFieldError("New password is too weak (use at least 15 characters, not equal to the username).");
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

  return (
    <Dialog
      title="Change password"
      intro="At least 15 characters. You will sign in again with the new password."
      confirmLabel="Change password"
      incomplete={lockout.locked || current === "" || next === "" || confirm === ""}
      submitting={submitting}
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
          aria-invalid={error ? true : undefined}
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
          onChange={(event) => setNext(event.target.value)}
          required
          minLength={15}
          readOnly={submitting}
          aria-invalid={fieldError ? true : undefined}
          aria-describedby={fieldError ? fieldErrorId : undefined}
        />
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
          required
          readOnly={submitting}
          aria-invalid={fieldError ? true : undefined}
          aria-describedby={fieldError ? fieldErrorId : undefined}
        />
      </div>
      {fieldError ? (
        <p id={fieldErrorId} className="form-warning" role="alert">
          {fieldError}
        </p>
      ) : null}
      <DialogError id={errorId}>{error}</DialogError>
      <LockoutText id={lockoutId} lockout={lockout} />
    </Dialog>
  );
}
