import { useEffect, useId, useRef } from "react";
import { DialogError } from "./Dialog";

type PasswordFieldProps = {
  value: string;
  /** What went wrong with the last attempt. */
  error: string;
  submitting: boolean;
  onChange: (value: string) => void;
};

/** The owner's own password, which a change of data asks for. Goes last in a dialog. */
export default function PasswordField({ value, error, submitting, onChange }: PasswordFieldProps) {
  const id = useId();
  const ref = useRef<HTMLInputElement | null>(null);

  // A refused password is cleared, which disables the action. Go to the field to fix.
  useEffect(() => {
    if (error && !submitting && value === "") {
      ref.current?.focus();
    }
  }, [error, submitting, value]);

  return (
    <>
      <div className="field-stack password-field">
        <label htmlFor={id}>Your Redgres password</label>
        <input
          ref={ref}
          id={id}
          name="owner_password"
          type="password"
          autoComplete="current-password"
          value={value}
          onChange={(event) => onChange(event.target.value)}
          readOnly={submitting}
          aria-describedby={error ? `${id}-error` : undefined}
        />
      </div>
      <DialogError id={`${id}-error`}>{error}</DialogError>
    </>
  );
}
