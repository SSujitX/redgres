const none = "There is no backup that could bring this database back. Make one first.";

const refusals: Partial<Record<string, string>> = {
  "Backup is older than 24 hours.": "The last backup is older than 24 hours. Make a new one first.",
  "Off-host copy is incomplete.": "The last backup has not left this server yet. Download it first.",
  "Restore evidence is missing or stale.": "The last backup did not pass its restore test. Make a new one first.",
  "Backup has no matching PostgreSQL artifact.": "The last backup is without this database. Make a new one first.",
  "Backup manifest is invalid.": none,
  "Backup cluster identity does not match.": none,
  "Redgres found no usable backup. The database was not deleted.": none,
};

/** Why a database is not deleted because of its backup, in words that say what to do. Empty for every other reason. */
export function dropRefusal(message: string, canConfirmFile: boolean): string {
  if (canConfirmFile && message === "Off-host copy is incomplete.") {
    return "The last backup has not left this server yet. Say below that you have its file.";
  }
  return refusals[message] ?? (/\bbackup\b/i.test(message) ? message : "");
}
