import { type ComponentProps } from "react";
import Icon from "../../components/icons";

type PasswordInputProps = Omit<ComponentProps<"input">, "type"> & {
  shown: boolean;
  onShownChange: (shown: boolean) => void;
};

/** A password field with the button that shows what is in it. Shown, it is a field like any other, and a phone would correct it. */
export default function PasswordInput({ shown, onShownChange, ...input }: PasswordInputProps) {
  const label = shown ? "Hide password" : "Show password";
  return (
    <div className="password-row">
      <input autoCapitalize="none" spellCheck={false} autoCorrect="off" {...input} type={shown ? "text" : "password"} />
      <button
        type="button"
        className="icon-button"
        aria-label={label}
        aria-pressed={shown}
        title={label}
        onClick={() => onShownChange(!shown)}
      >
        <Icon name={shown ? "eye-off" : "eye"} />
      </button>
    </div>
  );
}
