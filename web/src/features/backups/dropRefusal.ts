import type { ApiErrorBody } from "../../api/client";

export type DropRefusal = {
  text: string;
  /** The page of the backups has what helps. */
  leads: boolean;
  /** The backup whose file the owner only has to confirm, or empty. */
  fileOf: string;
};

const none = "There is no backup that could bring this database back. Make one first.";

const refusals: Partial<Record<string, string>> = {
  "Backup is older than 24 hours.": "The last backup is older than 24 hours. Make a new one first.",
  "Off-host copy is incomplete.": "The last tested backup has not left this server yet. Download it, or send it away with Copy now.",
  "Restore evidence is missing or stale.": "The last backup did not pass its restore test. Make a new one first.",
  "Backup has no matching PostgreSQL artifact.": "The last backup is without this database. Make a new one first.",
  "Backup manifest is invalid.": none,
  "Backup cluster identity does not match.": none,
  "Redgres found no usable backup. The database was not deleted.": none,
};

/** Why nobody knows whether the backup could bring it back. */
const untested: Partial<Record<string, string>> = {
  no_room: "The last backup has this database, but there was not enough room to test whether it can be restored. Make room, and then make a new backup.",
  once_a_day: "The last backup has this database, but was not tested. Make one with Back up now, which is always tested.",
  turned_off: "The restore test of backups is turned off on this server. Without it Redgres deletes no database.",
};

/**
 * Why a database is not deleted because of its backup, in words that say what to do. Null for every other reason.
 * One that is `foreign` was not managed by Redgres when the last backup was made, and its file does not have it.
 */
export function dropRefusal(error: ApiErrorBody["error"], foreign: boolean): DropRefusal | null {
  const { message = "", fields } = error ?? {};
  if (fields?.reason === "confirm_file") {
    return { text: "The last backup was downloaded. Say below that you have its file.", leads: false, fileOf: fields.backup_id ?? "" };
  }
  if (foreign && fields?.reason) {
    return { text: "The last backup is from before Redgres managed this database, so no download has it. Make a new one first.", leads: true, fileOf: "" };
  }
  if (fields?.reason === "not_downloaded") {
    return { text: "The last tested backup has not left this server yet. Download it, or send it away with Copy now.", leads: true, fileOf: "" };
  }
  if (fields?.reason === "not_tested") {
    return { text: untested[fields.why ?? ""] ?? untested.once_a_day!, leads: true, fileOf: "" };
  }
  if (fields?.reason === "no_download") {
    return { text: "The last backup cannot be downloaded. Make a new one first.", leads: true, fileOf: "" };
  }
  const text = refusals[message] ?? (/\bbackup\b/i.test(message) ? message : "");
  return text ? { text, leads: true, fileOf: "" } : null;
}
