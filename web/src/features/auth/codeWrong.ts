import { errorMessage, type ApiErrorBody } from "../../api/client";
import { dayOf } from "../backups/backupText";

/** A code belongs to 30 seconds, and the one before and after still count. */
const clocksAgree = 45_000;

/**
 * Why a code did not fit. When the clocks of the server and of this computer differ, that is the likely reason, and
 * nobody would find it alone.
 */
export function codeWrong(body: ApiErrorBody, now = Date.now()): string {
  const text = errorMessage(body, "This code does not fit.");
  const server = body.error?.fields?.server_time ?? "";
  const apart = Math.abs(Date.parse(server) - now);
  if (Number.isNaN(apart) || apart < clocksAgree) {
    return text;
  }
  const here = new Date(now).toISOString();
  const sameDay = server.slice(0, 10) === here.slice(0, 10);
  // With the seconds: less than a minute apart is enough for a code that does not fit.
  const clock = (at: string) => `${sameDay ? "" : `${dayOf(at)}, `}${at.slice(11, 19)}\u00a0UTC`;
  return `${text} The clock of the server says ${clock(server)}, and the one of this computer ${clock(here)}. A code fits only when the server and your phone have the same time.`;
}
