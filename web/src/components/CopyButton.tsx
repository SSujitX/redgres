import type { ComponentProps } from "react";
import Icon from "./icons";

type CopyButtonProps = Omit<ComponentProps<"button">, "children" | "className" | "type" | "aria-label"> & {
  /** What it copies, such as "Copy password". */
  label: string;
  /** What stands on it. */
  action?: string;
  copied: boolean;
};

const done = "Copied";

/** Says "Copied" in the same place and size once the value is in the clipboard. What is read out has the words on it. */
export default function CopyButton({ label, action = "Copy", copied, ...button }: CopyButtonProps) {
  return (
    <button
      {...button}
      type="button"
      className={copied ? "text-button copy-button is-copied" : "text-button copy-button"}
      aria-label={copied ? `${label}: ${done}` : label}
    >
      <Icon key={copied ? "check" : "copy"} name={copied ? "check" : "copy"} size={16} />
      {copied && action.length > done.length ? (
        // Keeps the button as wide as the longer words were.
        <span className="copy-done" data-was={action}>
          {done}
        </span>
      ) : copied ? (
        done
      ) : (
        action
      )}
    </button>
  );
}
