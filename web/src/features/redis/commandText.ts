import { displayText } from "../../text/displayText";

/** `client setname`, as one types it, for the `client|setname` of the rules. A rule itself stays as it is. */
export function commandText(value: string): string {
  return displayText(/^[a-z]/.test(value) ? value.replace("|", " ") : value);
}
