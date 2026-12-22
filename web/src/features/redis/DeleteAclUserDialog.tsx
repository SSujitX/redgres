import { FormEvent, useEffect, useId, useRef, type RefObject } from "react";
import { useFocusTrap } from "../../hooks/useFocusTrap";
import { displayText } from "../../text/displayText";

type DeleteAclUserDialogProps = {
  username: string;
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

export default function DeleteAclUserDialog({
  username,
  confirmation,
  password,
  error,
  submitting,
  returnFocusRef,
  onConfirmationChange,
  onPasswordChange,
  onCancel,
  onConfirm,
}: DeleteAclUserDialogProps) {
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const passwordRef = useRef<HTMLInputElement | null>(null);
  const titleId = useId();
  const errorId = useId();
  const confirmId = useId();
  const passwordId = useId();
  useFocusTrap(dialogRef, true, returnFocusRef);

  const complete = confirmation === username && password.length > 0;

  // A refused password is cleared, which disables Delete. Go to the field to fix.
  useEffect(() => {
    if (error && !submitting && password === "") {
      passwordRef.current?.focus();
    }
  }, [error, submitting, password]);

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (!complete || submitting) {
      return;
    }
    onConfirm();
  }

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
        <h2 id={titleId}>Delete Redis user</h2>
        <p>
          This removes the ACL user <span className="bidi-isolate identifier">{displayText(username)}</span>. Existing
          Redis connections for that user are terminated. Keys are not deleted. This cannot be undone.
        </p>
        <form onSubmit={handleSubmit} autoComplete="off">
          <p>Type the exact username and owner password to confirm.</p>
          <div className="field-stack">
            <label htmlFor={confirmId}>Confirm username</label>
            <input
              id={confirmId}
              className="identifier-input"
              name="username_confirmation"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              value={confirmation}
              onChange={(event) => onConfirmationChange(event.target.value)}
              readOnly={submitting}
            />
            <label htmlFor={passwordId}>Owner password</label>
            <input
              ref={passwordRef}
              id={passwordId}
              name="owner_password"
              type="password"
              autoComplete="current-password"
              value={password}
              onChange={(event) => onPasswordChange(event.target.value)}
              readOnly={submitting}
              aria-describedby={error ? errorId : undefined}
            />
          </div>
          {error ? (
            <p id={errorId} className="form-error" role="alert">
              {error}
            </p>
          ) : null}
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
              type="submit"
              className="danger-button"
              disabled={!complete}
              aria-disabled={submitting || undefined}
            >
              Delete
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
