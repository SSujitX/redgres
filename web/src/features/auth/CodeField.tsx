import { useId, useState, type ComponentProps, type Ref } from "react";

type CodeFieldProps = {
  value: string;
  onChange: (value: string) => void;
  /** A recovery code can stand in for the one of the app. */
  recovery?: boolean;
  /** The other kind is asked for now, so what was said about the last one is over. */
  onSwitch?: () => void;
  submitting?: boolean;
  first?: boolean;
  ref?: Ref<HTMLInputElement>;
} & Pick<ComponentProps<"input">, "aria-invalid" | "aria-describedby">;

/** A code of the app on the phone. The other kind has letters, so it gets another keyboard, and it is asked for by name. */
export default function CodeField({ value, onChange, recovery = true, onSwitch, submitting = false, first = false, ref, ...about }: CodeFieldProps) {
  const id = useId();
  const [byRecovery, setByRecovery] = useState(false);
  return (
    <div className="field-stack code-field">
      <label htmlFor={id}>{byRecovery ? "Recovery code" : "Code from your app"}</label>
      <input
        // Another field, so that the keyboard of the phone changes too.
        key={byRecovery ? "recovery" : "app"}
        {...about}
        ref={ref}
        id={id}
        name={byRecovery ? "recovery_code" : "one_time_code"}
        className="identifier"
        type="text"
        inputMode={byRecovery ? "text" : "numeric"}
        autoComplete={byRecovery ? "off" : "one-time-code"}
        autoCapitalize="none"
        autoCorrect="off"
        spellCheck={false}
        data-autofocus={first || undefined}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        readOnly={submitting}
        required
      />
      {recovery ? (
        <button
          type="button"
          className="doc-link code-other"
          onClick={() => {
            onChange("");
            setByRecovery(!byRecovery);
            onSwitch?.();
          }}
        >
          {byRecovery ? "Use the app" : "Phone gone? Use a recovery code"}
        </button>
      ) : null}
    </div>
  );
}

/** Whether what stands in the field can be a code at all. */
export function isWholeCode(value: string): boolean {
  const plain = value.replace(/[\s-]/g, "");
  return /^\d{6}$/.test(plain) || plain.length === 16;
}
