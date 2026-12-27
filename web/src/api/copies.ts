import { apiRequest, type ApiErrorBody } from "./client";

/** A storage that speaks S3, or a server with SFTP. */
export type PlaceKind = "s3" | "sftp";

/** Where the copies go. What opens it stays on the server and never comes back. */
export type CopyPlace = {
  kind: PlaceKind;
  address: string;
  folder: string;
  region: string;
  bucket: string;
  user: string;
  sign_in: "key" | "password" | "";
  /** The key that the other server showed, and the owner accepted. */
  host_key: string;
  fingerprint: string;
};

/** What the owner types. An empty secret of the same place means the one from before. */
export type NewPlace = Omit<CopyPlace, "fingerprint"> & { key_id: string; secret: string };

export type SentCopy = {
  backup_id: string;
  backup_at: string | null;
  /** The name of the file at the other place. */
  name: string;
  running: boolean;
  started_at: string;
  ended_at: string | null;
  bytes: number;
  sent: number;
  /** A code, or empty. `detail` belongs to it, such as the right region. */
  failed: string;
  detail: string;
  /** When the server tries it once more by itself. */
  again: string | null;
};

export type Copies = {
  /** False when the helper for them is missing on the server. */
  available: boolean;
  on: boolean;
  place: CopyPlace | null;
  /** How many days with a copy stay there. 0: nothing is deleted. */
  keep_days: number;
  after_own: boolean;
  last: SentCopy | null;
  /** The last complete one. */
  good: SentCopy | null;
  /** Why old copies could not be deleted there, or empty. */
  not_deleted: string;
};

export type CopyChoice = { place: NewPlace; file_password: string; keep_days: number; after_own: boolean };

export type CopiesAnswer = { copies?: Copies } & ApiErrorBody;

function call<T>(method: "POST" | "PUT", path: string, body: object, csrf: string) {
  return apiRequest<T & ApiErrorBody>(`/api/v1/backups/copies${path}`, { method, csrf, body: JSON.stringify(body) });
}

/** The key with which Redgres signs in to another server. This is the half that everybody may see. */
export function copiesKey(csrf: string) {
  return call<{ key?: string }>("POST", "/key", {}, csrf);
}

/** Writes, reads and deletes a small file there. */
export function testPlace(choice: CopyChoice, csrf: string) {
  return call<{ ok?: boolean }>("POST", "/test", choice, csrf);
}

/** Tests the place once more, keeps the choice and begins with the newest backup. */
export function saveCopies(choice: CopyChoice, ownerPassword: string, csrf: string) {
  return call<CopiesAnswer>("PUT", "", { ...choice, owner_password: ownerPassword }, csrf);
}

export function sendCopy(csrf: string) {
  return call<{ ok?: boolean }>("POST", "/send", {}, csrf);
}

export function endCopies(ownerPassword: string, csrf: string) {
  return call<CopiesAnswer>("POST", "/off", { owner_password: ownerPassword }, csrf);
}
