import { useId, type InputHTMLAttributes, type ReactNode } from "react";

type FieldProps = Omit<InputHTMLAttributes<HTMLInputElement>, "onChange" | "value" | "id"> & {
  name: string;
  label: string;
  value: string;
  hint?: ReactNode;
  /** What is wrong with it. It stands in the place of the hint. */
  problem?: string;
  onChange: (value: string) => void;
};

/** One field with what to enter below it, or what is wrong with what was entered. */
export default function Field({ label, hint, problem = "", onChange, ...input }: FieldProps) {
  const id = useId();
  const below = problem || hint;
  return (
    <div className="field-stack">
      <label htmlFor={id}>{label}</label>
      <input
        autoComplete="off"
        spellCheck={false}
        autoCorrect="off"
        autoCapitalize="none"
        {...input}
        id={id}
        aria-invalid={problem !== "" || undefined}
        aria-describedby={below ? `${id}-below` : undefined}
        onChange={(event) => onChange(event.target.value)}
      />
      {below ? (
        <p id={`${id}-below`} className={problem ? "field-problem" : "field-hint"} role={problem ? "alert" : undefined}>
          {below}
        </p>
      ) : null}
    </div>
  );
}
