import { displayText } from "../../text/displayText";

/** Line breaks and tabs are part of a value; other control characters are shown as what they are. */
export function valueText(value: string): string {
  return value
    .split(/(\r\n|\n|\t)/)
    .map((part) => (/^(\r\n|\n|\t)$/.test(part) ? part : displayText(part)))
    .join("");
}

/** A value from the data, told apart from "no value" and "empty text". */
export default function ValueText({ value, limit = 600 }: { value: string | null; limit?: number }) {
  if (value === null) {
    return <span className="value-none">NULL</span>;
  }
  if (value === "") {
    return <span className="value-none">Empty text</span>;
  }
  const rest = value.length - limit;
  return (
    <span className="value-text">
      {valueText(rest > 0 ? value.slice(0, limit) : value)}
      {rest > 0 ? <span className="value-none"> and {rest.toLocaleString("en-US")} more characters</span> : null}
    </span>
  );
}
