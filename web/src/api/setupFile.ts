import { fileFacts, type FilePlace, type MissingPart, type RestoredDatabase } from "./backups";
import { apiRequest, type ApiErrorBody } from "./client";

/** `key` lets this page send the file and look how far it is. It is good for a day and nothing else. */
export type SetupFilePlace = FilePlace & { key?: string; name?: string; size_bytes?: number; begins?: string };

/** What the server says about the file of a new server, and about the restore that root starts with it. */
export type SetupFile = {
  /** `complete` waits for its password, which is typed on the server. `opening`: the owner opened it in the console meanwhile. */
  state: "sending" | "complete" | "opening" | "restoring" | "done" | "failed";
  received_bytes: number;
  size_bytes: number;
  step: string;
  /** Databases. */
  done: number;
  total: number;
  failed: string;
  databases: RestoredDatabase[];
  /** Without their `detail`. */
  parts: MissingPart[];
  /** How many single things did not come back, such as an event trigger. */
  left_count: number;
  /** There is an account on this server. That of the old one is it only when `parts` does not name it. */
  account: boolean;
};

const path = "/api/v1/setup/file";
const keyHeader = "X-Redgres-Upload";

/** Begins to send a file, or goes on with it. Without a file it asks which one is there. */
export async function beginSetupFile(token: string, file: File | null, signal: AbortSignal) {
  return apiRequest<SetupFilePlace>(path, {
    method: "POST",
    signal,
    body: JSON.stringify(file ? { token, ...(await fileFacts(file)) } : { token }),
  });
}

export function sendSetupPiece(key: string, offset: number, piece: ArrayBuffer, signal: AbortSignal) {
  return apiRequest<FilePlace>(`${path}?offset=${offset}`, { method: "PUT", headers: { [keyHeader]: key }, signal, body: piece });
}

export function fetchSetupFile(key: string, signal: AbortSignal) {
  return apiRequest<Partial<SetupFile> & ApiErrorBody>(path, { headers: { [keyHeader]: key }, signal });
}
