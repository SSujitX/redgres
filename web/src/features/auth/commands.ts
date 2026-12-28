/** Makes the link that opens the page where the account is created. It works once, for 30 minutes. */
export const makeSetupLink = "sudo /opt/redgres/current/redgres setup-link";

/** Gives the account that is on the server another password, for an owner who does not have its own. */
export const newOwnerPassword = "sudo /opt/redgres/current/redgres create-owner --generate --replace --sqlite-path /var/lib/redgres/redgres.db";

/** Asks for the password of the file that the first page sent, and brings everything in it back. */
export const restoreEverything = "sudo /opt/redgres/current/redgres restore";

/** Loads a copy that Redgres sent to another place. It asks for the place and names the command that restores the file. */
export const fetchCopy = "sudo /opt/redgres/current/redgres backup fetch";

/** One word of a command, whatever the name of a database holds. */
function shellWord(name: string): string {
  if (/^[A-Za-z0-9_.][A-Za-z0-9_.-]*$/.test(name)) {
    return name;
  }
  if (/^[ -~]*$/.test(name)) {
    return `'${name.replaceAll("'", "'\\''")}'`;
  }
  const bytes = [...new TextEncoder().encode(name)];
  return `$'${bytes.map((byte) => (byte < 32 || byte > 126 || byte === 39 || byte === 92 ? `\\x${byte.toString(16).padStart(2, "0")}` : String.fromCharCode(byte))).join("")}'`;
}

/** Adds databases that could not come back. It works for a day, as long as the opened file is on the server. */
export function restoreOnly(names: readonly string[]): string {
  return [restoreEverything, ...names.map((name) => `--only=${shellWord(name)}`)].join(" ");
}
