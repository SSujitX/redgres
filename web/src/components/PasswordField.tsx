import { useContext, useEffect, useId, useRef } from "react";
import { DialogError } from "./Dialog";

type PasswordFieldProps = {
  value: string;
  submitting: boolean;
  /** Focus starts here, below what there is to read first. */
  first?: boolean;
  onChange: (value: string) => void;
};

/** The owner's own password, which a change of data asks for. Goes last in a dialog. */
export default function PasswordField({ value, submitting, first = false, onChange }: PasswordFieldProps) {
  const id = useId();
  const ref = useRef<HTMLInputElement | null>(null);
  const error = useContext(DialogError);

  // A refused password is cleared, which disables the action. Go to the field to fix.
  useEffect(() => {
    if (error.text && !submitting && value === "") {
      ref.current?.focus();
    }
  }, [error.text, submitting, value]);

  return (
    <div className="field-stack password-field">
      <label htmlFor={id}>Your Redgres password</label>
      <input
        ref={ref}
        id={id}
        name="owner_password"
        type="password"
        autoComplete="current-password"
        data-autofocus={first || undefined}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        readOnly={submitting}
        aria-describedby={error.text ? error.id : undefined}
      />
    </div>
  );
}
