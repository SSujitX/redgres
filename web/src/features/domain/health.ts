import type { DomainHealth, DomainProblem } from "../../api/domain";
import { displayText } from "../../text/displayText";

const months = [
  "January", "February", "March", "April", "May", "June",
  "July", "August", "September", "October", "November", "December",
] as const;

/** "3 April 2027". Certificates end at a moment in UTC, as every time in this console. */
export function day(at: string | undefined): string {
  const time = Date.parse(at ?? "");
  if (Number.isNaN(time)) {
    return "";
  }
  const date = new Date(time);
  return `${date.getUTCDate()} ${months[date.getUTCMonth()]} ${date.getUTCFullYear()}`;
}

/** "3 April 2027, 14:05 UTC", for a moment that is worth waiting for. Null when it is none. */
export function moment(at: string | undefined): string | null {
  const time = Date.parse(at ?? "");
  return Number.isNaN(time) ? null : `${day(at)}, ${new Date(time).toISOString().slice(11, 16)}\u00a0UTC`;
}

const seeLog = "The log Certificates on the page Logs says why.";

/** Why a certificate was not made or did not get where it belongs, and what to do. */
const reasons: Record<string, string> = {
  rate_limited: "Let’s Encrypt gives out no more certificates for these names for now.",
  busy: "The server was busy with another certificate. Ask for it again in some minutes.",
  dns: "Let’s Encrypt did not find the DNS record that proves the domain is yours. Try again in some minutes. If that does not help, look whether the domain still uses the name servers of Cloudflare.",
  credentials: "Cloudflare refused the token. Replace the token, then ask for the certificate again.",
  dependency: `The server got no certificate from Let’s Encrypt. Look whether it reaches the internet. ${seeLog}`,
  files: "It could not be put where the databases read it. Look whether the disk of the server is full. Redgres tries it again every hour.",
  pgbouncer: `PgBouncer did not take it. Look whether PgBouncer runs. Redgres tries it again every hour. ${seeLog}`,
  postgres: `PostgreSQL did not take it. Look whether PostgreSQL runs. Redgres tries it again every hour. ${seeLog}`,
};

/** Null for a code that this console does not know: what a server sends is never shown as it is. */
export function reasonOf(code: string | undefined, retryAfter?: string): string | null {
  const reason = Object.hasOwn(reasons, code ?? "") ? reasons[code ?? ""] : undefined;
  if (code !== "rate_limited" || reason === undefined) {
    return reason ?? null;
  }
  const until = moment(retryAfter);
  return `${reason} ${until === null ? "Try again tomorrow." : `Try again after ${until}.`}`;
}

export type Trouble = {
  id: "door" | "token" | "certificate";
  /** Something does not work or is not protected now. Otherwise it will come to that. */
  now: boolean;
  what: string;
  todo: string;
};

const rightDNS = "Zone, DNS, Edit";

/** The rights by the names that Cloudflare shows where a token is made. */
const rights: Record<string, string> = {
  [rightDNS]: "Zone · DNS · Edit",
  "Account, Cloudflare Tunnel, Edit": "Account · Cloudflare Tunnel · Edit",
  "Account, Access: Apps and Policies, Edit": "Account · Access: Apps and Policies · Edit",
};

const services: Record<string, string> = { postgres: "PostgreSQL", pgbouncer: "PgBouncer" };

/** Beside the kind of access that Redgres has at Cloudflare. */
export const tokenWords: Record<NonNullable<DomainHealth["token"]>["state"], { text: string; bad?: boolean }> = {
  works: { text: "accepted" },
  refused: { text: "not accepted", bad: true },
  wrong_zone: { text: "for another domain", bad: true },
  lacks_right: { text: "lacks a right", bad: true },
  none: { text: "missing", bad: true },
  unknown: { text: "not checked" },
};

export type CertificateLine = { text: string; mark?: "warn" | "bad" };

/** What the DNS servers say about a record that the owner makes himself. */
export function recordText(result: string, originIP: string): string {
  switch (result) {
    case "ok":
      return "points to this server.";
    case "missing":
      return "has no record yet. Add it at your DNS provider, and check again in some minutes.";
    case "mismatch":
      return `points somewhere else. Correct the record at your DNS provider${
        originIP === "" ? "" : ` so that it points to ${displayText(originIP)}`
      }, and check again in some minutes.`;
    default:
      return "could not be checked. Try again in some minutes.";
  }
}

/**
 * Redis has no TLS yet: its address is in the certificate that the databases show. So that one ran out for it, too, when
 * there is no newer one on the server.
 */
export function preparedCertificateLine(health: DomainHealth | null): CertificateLine | null {
  const look = health?.certificate;
  return look?.state === "expired" && !look.renewed_until ? certificateLine(health) : null;
}

/** What stands beside the address of the databases. Null while nobody knows it. */
export function certificateLine(health: DomainHealth | null): CertificateLine | null {
  const look = health?.certificate;
  const until = day(look?.not_after);
  switch (look?.state) {
    case "valid":
      return { text: `Certificate valid until ${until}` };
    case "ending":
      return { text: `Certificate runs out on ${until}`, mark: "warn" };
    case "old":
      return { text: `Old certificate in use, until ${until}`, mark: "warn" };
    case "expired":
      return { text: `Certificate ran out on ${until}`, mark: "bad" };
    case "other":
      return { text: "Certificate of another name in use", mark: "bad" };
    case "no_tls":
      return { text: "Certificate not in use", mark: "bad" };
    case "no_answer":
      return { text: "Certificate not checked, PostgreSQL did not answer", mark: "warn" };
    default:
      return null;
  }
}

function problemText({ what, code, at, retry_after: retryAfter }: DomainProblem): string {
  const reason = reasonOf(code, retryAfter) ?? reasons.dependency;
  if (what === "copy") {
    return reason;
  }
  const on = day(at);
  const last = what === "trial" ? "The trial with the new token" : "The last try to renew it";
  return `${last}${on === "" ? "" : `, on ${on},`} did not work. ${reason}`;
}

function certificateTrouble(health: DomainHealth, name: string): Trouble | null {
  const look = health.certificate;
  if (!look) {
    return null;
  }
  const until = day(look.not_after);
  const renewed = day(look.renewed_until);
  const who = services[look.service ?? ""] ?? "PostgreSQL";
  const db = displayText(name);
  const why = look.problem ? problemText(look.problem) : "";
  const trouble = (now: boolean, what: string, todo: string): Trouble => ({ id: "certificate", now, what, todo });
  switch (look.state) {
    case "expired":
      return trouble(
        true,
        `The certificate for ${db} ran out on ${until}.`,
        `Programs that check it cannot connect any more. ${renewed ? `A new one is on the server, but ${who} does not use it. ` : ""}${why}`,
      );
    case "ending":
      return trouble(false, `The certificate for ${db} runs out on ${until}.`, why || "It should have been renewed by now.");
    case "old":
      return trouble(
        false,
        `${who} still uses the old certificate, which runs out on ${until}.`,
        why || `The new one, valid until ${renewed}, is on the server. Redgres tries every hour to put it in place.`,
      );
    case "other":
      return trouble(true, `${who} shows a certificate that is not made for ${db}.`, `Programs that check it cannot connect. ${why}`);
    case "no_tls":
      return trouble(true, `${who} does not encrypt connections.`, `Programs that ask for encryption cannot connect. ${why}`);
    default:
      return look.problem
        ? trouble(
            false,
            look.problem.what === "trial" ? "The next renewal may not work." : "The certificate could not be renewed.",
            `${why}${until ? ` The one in use is valid until ${until}.` : ""}`,
          )
        : null;
  }
}

function tokenTrouble(health: DomainHealth, zone: string, leaving: boolean): Trouble | null {
  const look = health.token;
  const need = leaving
    ? "Without one that works Redgres cannot remove what it made there."
    : "Without one that works the certificate of your databases is not renewed.";
  const effect = `${need} Make a new token and store it here.`;
  const trouble = (what: string, todo = effect): Trouble => ({ id: "token", now: false, what, todo });
  switch (look?.state) {
    case "refused":
      return trouble("Cloudflare does not take the token any more. It has run out, or somebody deleted it.");
    case "wrong_zone":
      return trouble(`The token does not reach ${displayText(zone) || "your domain"} at Cloudflare any more.`);
    case "lacks_right": {
      const right = rights[look.right ?? ""];
      return trouble(
        `The token lacks a right at Cloudflare${right ? `: ${right}.` : "."}`,
        `${leaving || look.right === rightDNS ? need : "Without it Redgres cannot change or remove what it made there."} Add the right to the token there, or store a new token here.`,
      );
    }
    case "none":
      return trouble("The token for Cloudflare is missing on this server.");
    default:
      return null;
  }
}

/** What the owner has to know, the worst first. */
export function troublesOf(
  health: DomainHealth | null,
  names: { console: string; db: string; zone: string; manual: boolean; leaving: boolean },
): Trouble[] {
  if (health === null) {
    return [];
  }
  const found: (Trouble | null)[] = [];
  if (health.door?.state === "open") {
    found.push({
      id: "door",
      now: true,
      what: "Everybody can reach the sign-in page.",
      todo: names.manual
        ? `Nothing asks who comes to ${displayText(names.console)}, so only the sign-in of Redgres protects the console. Put a sign-in in front of it at your provider.`
        : `Cloudflare asks nobody at ${displayText(names.console)}, so only the sign-in of Redgres protects the console. Look at Cloudflare whether its application still has a rule with your e-mail address. If the application is gone, disconnect the domain here and connect it again.`,
    });
  }
  found.push(certificateTrouble(health, names.db), tokenTrouble(health, names.zone, names.leaving));
  return found.filter((trouble) => trouble !== null).sort((a, b) => Number(b.now) - Number(a.now));
}
