import type { Backup } from "../../api/backups";
import type { CopyPlace, SentCopy } from "../../api/copies";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import { plainSize, sizeOf } from "../server/words";
import { momentIn, type Phrase } from "./backupText";

/** Where the article Backups says how a copy comes back. */
export const copiesHeading = "Bring a copy back";

/** Root writes addresses into it that Redgres would not go to by itself. */
export const allowedFile = "/etc/redgres/copies/allowed-addresses";

/** Why something at the other place did not work, and what helps. The codes are those of docs/API.md. */
export function placeTrouble(code: string, detail = "", place?: Pick<CopyPlace, "kind" | "sign_in"> | null): string {
  const sftp = place?.kind === "sftp";
  const who = sftp ? "This user" : "The key works, but it";
  switch (code) {
    case "address_unknown":
      return "Nobody knows this address. Look for a typing mistake.";
    case "address_refused":
      return `This address is inside your server or its network, and Redgres does not go there by itself. Root can allow it with a line in ${allowedFile}.`;
    case "no_connection":
      return "The other side does not answer, or the connection broke.";
    case "hung_up":
      return "The other server hangs up at once. After several wrong tries it does that for some minutes, so wait a little.";
    case "certificate":
      return "The certificate there is not one for this address, so nobody knows who answers.";
    case "certificate_date":
      return "The certificate there is not valid today. The clock of your server can be the reason, too.";
    case "clock":
      return "The clock of your server is wrong, and the storage takes nothing from it. Set the clock first.";
    case "key_refused":
      if (sftp) {
        return place?.sign_in === "key"
          ? "The other server does not let this user in with the key of Redgres. Add the key there first."
          : "The other server does not accept this user with this password.";
      }
      return "The storage does not accept this key. Look at both halves of it.";
    case "region":
      return detail ? `This bucket is in the region ${displayText(detail)}. Enter that one.` : "This bucket is in another region.";
    case "bucket_missing":
      return "There is no bucket with this name.";
    case "folder_missing":
      return "This folder is not there, and it cannot be made.";
    case "no_storage":
      return sftp ? "Something answers at this address, but it is no server with SFTP." : "Something answers at this address, but it is no storage with S3.";
    case "write_refused":
      return `${who} may not write there.`;
    case "read_refused":
      return `${who} may not read there.`;
    case "list_refused":
      return `${who} may not see what is there, so old copies cannot be deleted. Allow it, or choose that nothing is deleted.`;
    case "delete_refused":
      return `${who} may not delete there. Allow it, or choose that nothing is deleted.`;
    case "no_room":
      return "There is no room left at the other place.";
    case "host_key_new":
      return "Nobody has said yet that it is the right server.";
    case "host_key_changed":
      return "The other server shows another key than the one that you accepted. It was installed again, or somebody stands in between.";
    case "not_there":
      return "What was sent is not there any more.";
    case "storage_failed":
      return "The other side reported a fault of its own.";
    case "backup_unreadable":
      return "The backup on this server cannot be read.";
    case "interrupted":
      return "It was cut off, because your server or Redgres was started again.";
    case "backup_date":
      return "The date of the backup lies in the future. Set the clock of your server right, make a new backup, and then choose Copy now.";
    case "allowed_list":
      return `The file ${allowedFile} has a line that is no address.`;
    default:
      return "The reason is in the logs of the server, under Backups.";
  }
}

const invalidFields: Record<string, string> = {
  address: "This is no address. Enter only the name of the server, such as s3.example.com.",
  bucket: "No bucket can have this name.",
  region: "No region has such a name.",
  folder: "Use only English letters, digits and the signs . _ - / in a folder.",
  key_id: "This cannot be a key ID.",
  secret: "This cannot be right. Copy it once more.",
  user: "No user can have this name.",
};

/** What the server said against a field, next to that field. */
export function fieldProblems(fields: Record<string, string> = {}): Record<string, string> {
  return Object.fromEntries(Object.keys(fields).flatMap((name) => (fields[name] === "invalid" && invalidFields[name] ? [[name, invalidFields[name]]] : [])));
}

/** "shop-backups at s3.example.com, folder db1" */
export function placePhrase({ kind, bucket, address, folder }: Pick<CopyPlace, "kind" | "bucket" | "address" | "folder">): Phrase {
  const at: Phrase = kind === "s3" ? [[bucket], " at ", [address]] : [[address]];
  return folder ? [...at, ", folder ", [folder]] : at;
}

/** "The newest of each of the last 30 days with a copy" */
export function keptThere(days: number): string {
  return days === 0 ? "All, nothing is deleted" : `The newest of each of the last ${countOf(days, "day")} with a copy`;
}

/** How often the server looks whether something was cut off. */
const lookEvery = 30 * 60_000;

/** When a copy that did not work is tried again. After a stop nobody keeps the minute: the next look of the server finds it. */
export function nextTry({ failed, again, ended_at }: Pick<SentCopy, "failed" | "again" | "ended_at">): string {
  // One with an end and no next try is not needed any more: its backup was deleted.
  if (failed === "interrupted" && (again ? Date.parse(again) - Date.now() <= lookEvery : !ended_at)) {
    return " It goes on by itself within half an hour.";
  }
  return again ? ` The next try is ${momentIn(again)}.` : "";
}

/** Shows on a server of one's own what the page asks to compare. `line` is the key that it showed. */
export function hostKeyCommand(line: string): string {
  const kind = line.startsWith("ssh-ed25519 ") ? "ed25519" : line.startsWith("ecdsa-") ? "ecdsa" : "rsa";
  return `ssh-keygen -lf /etc/ssh/ssh_host_${kind}_key.pub`;
}

/** What is known of the last copy, as one sentence, or why it did not work. */
export function copyState(last: SentCopy | null, good: SentCopy | null, backups: Pick<Backup, "id">[]): string {
  if (last?.running) {
    const which = last.backup_at ? `The backup from ${momentIn(last.backup_at)}` : "A backup";
    return `${which}, is on its way: ${sizeOf(Math.min(last.sent, last.bytes), last.bytes)}.`;
  }
  if (good?.ended_at) {
    return `${last?.failed ? "Last complete copy" : "Last copy"}: ${momentIn(good.ended_at)}, ${plainSize(good.bytes)}.`;
  }
  return backups.length > 0 ? "There is no copy yet." : "There is no copy yet. The first backup sends one.";
}
