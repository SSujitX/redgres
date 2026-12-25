import { useId, type ReactNode } from "react";

/** One of a few ways, each with what it means. For a `fieldset` with the class `choice-list`. */
export default function Choice({
  name,
  value,
  title,
  about,
  checked,
  onChange,
}: {
  name: string;
  value: string;
  title: string;
  about: ReactNode;
  checked: boolean;
  onChange: () => void;
}) {
  const aboutId = useId();
  return (
    <label className="choice">
      <input type="radio" name={name} value={value} checked={checked} onChange={onChange} aria-describedby={aboutId} />
      <span>
        <span className="choice-title">{title}</span>
        <span id={aboutId} className="choice-about" aria-hidden="true">
          {about}
        </span>
      </span>
    </label>
  );
}
