import { useId, type RefObject } from "react";

type NameFieldProps = {
  label: string;
  name: string;
  value: string;
  onChange: (value: string) => void;
  /** The rule for the name. A problem takes its place, so nothing below moves. */
  hint?: string;
  /** Why this name cannot be used, shown while it is typed. */
  problem?: string;
  /** A failed request about this field. */
  invalid?: boolean;
  describedBy?: string;
  required?: boolean;
  readOnly?: boolean;
  inputRef?: RefObject<HTMLInputElement | null>;
};

/** A database, role or ACL user name: typed exactly, checked as it is typed. Goes inside `.field-stack`. */
export default function NameField({
  label,
  name,
  value,
  onChange,
  hint = "",
  problem = "",
  invalid = false,
  describedBy,
  required,
  readOnly,
  inputRef,
}: NameFieldProps) {
  const id = useId();
  const described = [describedBy, problem ? `${id}-problem` : hint ? `${id}-hint` : undefined].filter(Boolean).join(" ");
  return (
    <>
      <label htmlFor={id}>{label}</label>
      <input
        ref={inputRef}
        id={id}
        className="identifier-input"
        name={name}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        autoCorrect="off"
        value={value}
        onChange={(event) => onChange(event.target.value)}
        required={required}
        readOnly={readOnly}
        aria-invalid={problem !== "" || invalid ? true : undefined}
        aria-describedby={described === "" ? undefined : described}
      />
      {problem ? (
        <p id={`${id}-problem`} className="field-problem" role="alert">
          {problem}
        </p>
      ) : hint ? (
        <p id={`${id}-hint`} className="field-hint">
          {hint}
        </p>
      ) : null}
    </>
  );
}
