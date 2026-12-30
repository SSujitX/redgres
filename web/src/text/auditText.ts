const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/**
 * "2026-12-22T15:29:07.391Z" becomes "22 Dec 2026, 15:29:07". The time stays UTC,
 * as stored, so it can be compared with the server logs. Anything else is
 * returned unchanged.
 */
export function formatUtc(value: string): string {
  const match = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}:\d{2}:\d{2})(?:\.\d+)?Z$/.exec(value);
  const month = match ? months[Number(match[2]) - 1] : undefined;
  return match && month ? `${Number(match[3])} ${month} ${match[1]}, ${match[4]}` : value;
}

/** Without the seconds: "22 Dec 2026, 15:29". */
export function formatMinute(value: string): string {
  return formatUtc(value).replace(/(, \d{2}:\d{2}):\d{2}$/, "$1");
}

/** Only the day: "22 Dec 2026". */
export function formatDay(value: string): string {
  return formatUtc(value).split(",")[0];
}

/**
 * The name of the API key that did it, or null when it was a person. No key can sign in,
 * so there "key NAME" is only what somebody typed as a user name.
 */
export function keyOfActor(actor: string, action: string): string | null {
  return actor.startsWith("key ") && !action.startsWith("owner.") ? actor.slice(4) : null;
}

const actions: Record<string, string> = {
  "owner.create": "Create the account in the browser",
  "owner.login": "Sign in",
  "owner.login.code": "Sign in with a code",
  "owner.logout": "Sign out",
  "owner.password_change": "Change password",
  "owner.replace": "Replace owner",
  "owner.confirm": "Type the password again",
  "owner.two_step.on": "Turn on the second step",
  "owner.two_step.off": "Turn off the second step",
  "owner.recovery_codes.new": "Make new recovery codes",
  "postgres.database.create": "Create database",
  "postgres.database.duplicate": "Duplicate database",
  "postgres.database.truncate": "Empty a database",
  "postgres.database.drop": "Delete database",
  "postgres.rows.insert": "Add a row",
  "postgres.rows.update": "Change rows",
  "postgres.rows.delete": "Delete rows",
  "postgres.table.truncate": "Empty a table",
  "postgres.credential.reveal": "Reveal password",
  "postgres.credential.rotate": "Rotate password",
  "postgres.role.limit": "Change the connection limit",
  "postgres.access": "Change who may connect",
  "postgres.activity.cancel": "Cancel a query",
  "postgres.activity.end": "End a connection",
  "postgres.extension.install": "Install an extension",
  "postgres.extension.on": "Turn on an extension",
  "postgres.extension.off": "Turn off an extension",
  "postgres.extension.load": "Load an extension at the start of PostgreSQL",
  "postgres.extension.update": "Update an extension in its databases",
  "redis.user.create": "Create Redis user",
  "redis.user.update": "Edit permissions",
  "redis.user.enable": "Enable Redis user",
  "redis.user.disable": "Disable Redis user",
  "redis.user.reveal": "Reveal Redis password",
  "redis.user.rotate": "Rotate Redis password",
  "redis.user.delete": "Delete Redis user",
  "redis.keys.update": "Change a Redis value",
  "redis.keys.expire": "Change a Redis expiry",
  "redis.keys.delete": "Delete Redis keys",
  "redis.keys.clear": "Delete all keys of a Redis user",
  "settings.change": "Change what the console may do",
  "settings.storage": "Change how much is kept",
  "alerts.way.add": "Add a way for messages",
  "alerts.way.change": "Change a way for messages",
  "alerts.way.remove": "Remove a way for messages",
  "alerts.settings": "Change what messages are about",
  "alerts.life": "Change the watch service",
  "alerts.test": "Test a message",
  "backup.schedule": "Change automatic backups",
  "backup.run": "Back up now",
  "backup.stop": "Stop a backup or a restore",
  "backup.restore": "Restore from a backup",
  "backup.exchange": "Exchange with what a restore kept",
  "backup.kept.delete": "Delete what a restore kept",
  "backup.delete": "Delete a backup",
  "backup.download": "Download a backup",
  "backup.file.send": "Send a backup file to the console",
  "backup.file.forget": "Remove a sent backup file",
  "backup.file.open": "Open a backup file",
  "backup.copies": "Change the copies away from this server",
  "backup.copies.key": "Make the key for the server of the copies",
  "backup.copies.test": "Test a place for copies",
  "backup.copies.send": "Send a copy of a backup",
  "backup.copies.password": "Give the copies the new password",
  "backup.restore.everything": "Restore everything on a new server",
  "server.update": "Install system updates",
  "server.clean": "Clean up the server",
  "server.restart": "Restart a service",
  "server.reboot": "Restart the server",
  "server.upgrade": "Upgrade Redgres",
  "domain.token.set": "Store Cloudflare token",
  "domain.apply": "Apply domain",
  "domain.access.allow": "Allow access",
  "domain.confirm_reachable": "Close setup address",
  "domain.disconnect": "Disconnect domain",
  "domain.tls.issue": "Issue certificates",
  "domain.manual.apply": "Save DNS plan",
  "domain.manual.verify": "Check the DNS records",
  "domain.manual.access": "Confirm manual access",
  "domain.oauth.client": "Store OAuth client",
  "domain.oauth.connect": "Connect Cloudflare",
  "apikey.create": "Make an API key",
  "apikey.delete": "Delete an API key",
  "apikey.use": "Use an API key",
  "apikey.many_addresses": "Use an API key from many addresses",
  "apikey.refused": "Refuse an API key",
  "tools.launch": "Open tool",
  "terminal.open": "Open the terminal",
  "terminal.end": "End the shell",
  "terminal.password": "Give the terminal the new password",
  "tools.pgadmin.reveal": "Reveal pgAdmin login",
};

/** The outcome in sentence case and without the underscore: "No answer", "Rate limited". */
export function auditOutcomeName(outcome: string): string {
  return `${outcome.charAt(0).toUpperCase()}${outcome.slice(1).replaceAll("_", " ")}`;
}

/** Plain words for a known audit action, or null for one this version does not know. */
export function auditActionName(action: string): string | null {
  return Object.hasOwn(actions, action) ? actions[action] : null;
}
