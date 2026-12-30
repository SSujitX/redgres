import type { SessionEnd } from "../../api/client";
import { isThisServer } from "../../connection";
import { momentIn } from "../backups/backupText";
import { displayText } from "../../text/displayText";

const expired = "Your session has expired. Sign in again to continue.";

/** Why the console shows the sign-in again. The server says so only to the browser that had the session. */
export function sessionNotice(end: SessionEnd | null): string {
  if (end?.reason === "signed_in_elsewhere") {
    // No comma right after the address: a long one fills its line, and the comma would begin the next.
    const from = end.address === "" ? "" : isThisServer(end.address) ? " from the server itself, as through SSH," : ` from ${displayText(end.address)}`;
    return `Somebody signed in${from} and that ended your session, ${momentIn(end.at)}. If that was not you, sign in and change your password.`;
  }
  if (end?.reason === "password_changed") {
    return `Somebody set a new owner password on the server, ${momentIn(end.at)}. Sign in with the new one.`;
  }
  return expired;
}
