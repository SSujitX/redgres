import { useId, useState } from "react";
import PasswordInput from "../auth/PasswordInput";

const shortest = 15;
const longest = 128;

/** Why a password cannot be used for a file, or empty. It is typed again on another computer, so only signs that every keyboard has. */
export function filePasswordProblem(password: string): string {
  if (/[^ -~]/.test(password)) {
    return "Use only English letters, digits and signs, so that it can be typed on every computer.";
  }
  if (password !== password.trim()) {
    return "It cannot start or end with a space.";
  }
  return password.length > longest ? `At most ${longest} characters.` : "";
}

export function isFilePassword(password: string): boolean {
  return password.length >= shortest && filePasswordProblem(password) === "";
}

type FilePasswordProps = {
  value: string;
  submitting: boolean;
  first?: boolean;
  /** Chosen here for a new file, and not typed for one that has it already. */
  fresh?: boolean;
  onChange: (value: string) => void;
};

export default function FilePassword({ value, submitting, first = false, fresh = false, onChange }: FilePasswordProps) {
  const id = useId();
  const [shown, setShown] = useState(false);
  const problem = fresh ? filePasswordProblem(value) : "";
  return (
    <div className="field-stack">
      <label htmlFor={id}>{fresh ? "Password for the file" : "Password of the file"}</label>
      <PasswordInput
        id={id}
        name="file_password"
        // No manager may put it in place of the password for this console.
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        data-autofocus={first || undefined}
        shown={shown}
        onShownChange={setShown}
        value={value}
        readOnly={submitting}
        aria-invalid={problem !== "" || undefined}
        aria-describedby={fresh ? `${id}-hint` : undefined}
        onChange={(event) => onChange(event.target.value)}
      />
      {fresh ? (
        <p id={`${id}-hint`} className={problem ? "field-problem" : "field-hint"} role={problem ? "alert" : undefined}>
          {problem || `At least ${shortest} characters. You need it to open the file. Redgres does not keep it.`}
        </p>
      ) : null}
    </div>
  );
}
