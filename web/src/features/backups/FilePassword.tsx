import { useId, useState } from "react";
import PasswordInput from "../auth/PasswordInput";

export const shortest = 15;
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
  /** In place of the usual words, for a password that locks more than one file. */
  label?: string;
  hint?: string;
  /** Why it cannot be used, for what only the one who asks can know. */
  wrong?: string;
  onChange: (value: string) => void;
};

export default function FilePassword({
  value,
  submitting,
  first = false,
  fresh = false,
  label = fresh ? "Password for the file" : "Password of the file",
  hint = fresh ? `At least ${shortest} characters. You need it to open the file. Redgres does not keep it.` : "",
  wrong = "",
  onChange,
}: FilePasswordProps) {
  const id = useId();
  const [shown, setShown] = useState(false);
  const problem = wrong || (fresh ? filePasswordProblem(value) : "");
  return (
    <div className="field-stack">
      <label htmlFor={id}>{label}</label>
      <PasswordInput
        id={id}
        name="file_password"
        // No manager may put it in place of the password for this console.
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        autoCorrect="off"
        data-autofocus={first || undefined}
        shown={shown}
        onShownChange={setShown}
        value={value}
        readOnly={submitting}
        aria-invalid={problem !== "" || undefined}
        aria-describedby={problem || hint ? `${id}-hint` : undefined}
        onChange={(event) => onChange(event.target.value)}
      />
      {problem || hint ? (
        <p id={`${id}-hint`} className={problem ? "field-problem" : "field-hint"} role={problem ? "alert" : undefined}>
          {problem || hint}
        </p>
      ) : null}
    </div>
  );
}
