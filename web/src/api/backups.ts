import { apiRequest, loadMessage, type ApiErrorBody, type ApiResult } from "./client";
import type { Copies } from "./copies";

/** What the restore test said about a backup, or about one database in it. */
export type BackupTest = "passed" | "failed" | "not_tested" | "running";

export type BackupRun = {
  id: string;
  by: string;
  running: boolean;
  /** Asked for and not begun yet. */
  waiting: boolean;
  step: string;
  /** Databases. */
  done: number;
  total: number;
  started_at: string | null;
  ended_at: string | null;
  failed: string;
  /** There as soon as the backup is complete, which is before its test ends. */
  backup_id: string;
  need_bytes: number;
  free_bytes: number;
};

export type RestoreAction = "restore" | "exchange" | "delete";
export type RestoreWhat = "database" | "redis";
export type RestoreWay = "beside" | "replace" | "back";

export type RestoreRun = {
  id: string;
  action: RestoreAction;
  /** `everything` is what root started with a backup file of another server. */
  what: RestoreWhat | "everything";
  way: string;
  database: string;
  kept_id: string;
  backup_id: string;
  backup_at: string | null;
  running: boolean;
  waiting: boolean;
  can_stop: boolean;
  step: string;
  done: number;
  total: number;
  started_at: string | null;
  ended_at: string | null;
  failed: string;
  /** Foreign text that belongs to `failed`: the name of an extension, or a kind of object. */
  detail: string;
  /** Every extension that is missing here. `detail` is the first of them. */
  missing_extensions?: string[];
  need_bytes: number;
  free_bytes: number;
  /** The database that has the data of the backup, and the one that was left beside it. */
  name: string;
  kept_name: string;
  /** Of an exchange or a deletion: what the kept one was. Empty when this console did not ask for it. */
  kept_state: Kept["state"] | "";
  keys: number;
  new_password: boolean;
  /** At most 50 of the things that did not come back. `left_count` is all of them. */
  left_out: Left[];
  left_count: number;
  /** How each came back, in a restore of everything. */
  databases: RestoredDatabase[];
  parts: MissingPart[];
};

/** `kind` and `name` as PostgreSQL has them, such as `ACL` and `TABLE orders`. */
export type Left = { kind: string; name: string; database?: string };

/** `failed` is a code of a restore, and empty when the database is back. */
export type RestoredDatabase = { name: string; failed: string; detail: string; missing_extensions?: string[]; new_password: boolean };

/** What else of the old server did not come along: `account`, or `records`, its audit log. `failed` is a code of a restore. */
export type MissingPart = { name: string; failed: string; detail: string };

/** How everything of another server came here, over all restores from its file. */
export type Moved = Pick<RestoreRun, "backup_id" | "backup_at" | "left_out" | "left_count" | "parts"> & {
  ended_at: string;
  /** So long the opened files stay, and single databases can be added from them. */
  files_until: string;
  /** `failed` is empty as well for one that is here by now. */
  databases: RestoredDatabase[];
};

export type BackupFile = {
  id: string;
  name: string;
  size_bytes: number;
  received_bytes: number;
  state: "sending" | "complete" | "opening" | "failed";
  done_bytes: number;
  failed: string;
  need_bytes: number;
  free_bytes: number;
};

export type BackupDatabase = {
  name: string;
  size_bytes: number | null;
  test: BackupTest;
  /** Why it cannot be restored from this backup, or empty. */
  restore: string;
};

/**
 * A part that a backup lacks, or that its restore test left out, with the reason. `databases` is all of them, and
 * `name` that of one database.
 */
export type Gap = { part: "database" | "databases" | "redis" | "records"; name?: string; reason: string };

export type Backup = {
  id: string;
  made_at: string;
  /** Empty for one from before 1.4.0. */
  by: "timer" | "owner" | "file" | "";
  /** Where it was made, when it came from a file. */
  server: string;
  /** The version that it comes from. Empty for one from before 1.4.0. */
  postgres: string;
  /** When one from a file is removed. */
  until: string | null;
  size_bytes: number;
  /** The exact size of the download, or null when there is none. */
  file_bytes: number | null;
  test: BackupTest;
  newest_good: boolean;
  /** Deleted databases whose last good backup this is. */
  last_of: string[];
  databases: BackupDatabase[];
  missing: { name: string; reason: string }[];
  outside: { kind: string; name: string }[];
  redis: { keys: number; users: number } | null;
  without: Gap[];
  untested: Gap[];
};

export type DeletedDatabase = { name: string; backup_id: string; at: string; until: string };

export type Kept = {
  id: string;
  what: RestoreWhat;
  /** `before` was there until a restore took its place, `copy` came from a backup and is not in use. */
  state: "before" | "copy";
  name: string;
  of: string;
  /** The time of its content. */
  state_at: string;
  /** The time of the backup that the present one came from. */
  present_at: string | null;
  made_at: string;
  size_bytes: number;
  keys: number;
};

/** A day of the week, as the server names it. */
export type Day = "mon" | "tue" | "wed" | "thu" | "fri" | "sat" | "sun";

/** When this server backs itself up. */
export type Schedule = {
  enabled: boolean;
  /** In the order of the week, and never empty, also when it is off. */
  days: Day[];
  /** "02:30", in half hours and in the time zone of the server. */
  time: string;
  /** So many hours lie between two backups on a chosen day, counted from `time`. 0 is one a day. */
  every: number;
  /** All times of a chosen day. */
  times: string[];
  /** The name of that time zone, or empty when nobody knows it. */
  zone: string;
  /** So much the clock of the server is ahead of UTC now. */
  offset_minutes: number;
  /** Null when no backup comes by itself. */
  next_at: string | null;
  /** Root turned the timer off on the server, and only root can turn it on. */
  stopped: boolean;
};

export type Backups = {
  available: boolean;
  problem: "" | "app_only" | "off" | "job_missing";
  /** Null where no backups are set up. */
  schedule: Schedule | null;
  /** A chosen time is long ago, and there is no backup since then: 12 hours, or 6 when there are several a day. */
  overdue: boolean;
  keep_days: number;
  backup: BackupRun | null;
  usual_seconds: number;
  /** By the clock of this browser: from when on another one can be made by hand. 0 when it need not wait. */
  nextFrom: number;
  restore: RestoreRun | null;
  moved: Moved | null;
  file: BackupFile | null;
  backups: Backup[];
  deleted: DeletedDatabase[];
  kept: Kept[];
  /** Null when nobody can tell how much is free. */
  room: {
    free_bytes: number;
    backups_bytes: number;
    /** What has to be free before a backup begins, and the same with the room for its restore test. 0 when nobody knows yet. */
    least_bytes: number;
    want_bytes: number;
    /** The backups of the last two days that have to go for the next one. */
    goes: string[];
  } | null;
  /** Null when PostgreSQL does not answer. `needed` is empty when no version of its major is known to be safe. */
  postgres: { version: string; ready: boolean; needed: string } | null;
  downloaded: { backup_id: string; at: string } | null;
  /** The backup that the deletion of a database asks for, or empty: the newest that was tested. */
  drop_backup_id: string;
  /** The copies that the server sends to another place by itself. */
  copies: Copies | null;
};

export type BackupsAnswer = { backups: Backups } | { backups: null; error: string };

const missing = "the backups cannot be shown";

export async function fetchBackups(live: boolean, signal?: AbortSignal): Promise<BackupsAnswer> {
  const result = await apiRequest<Partial<Backups> & { wait_seconds?: number } & ApiErrorBody>(`/api/v1/backups${live ? "?live=1" : ""}`, { signal });
  const { status, body } = result;
  if (status !== 200 || typeof body.available !== "boolean" || !Array.isArray(body.backups)) {
    return { backups: null, error: loadMessage(result, missing) };
  }
  const { wait_seconds: wait = 0, request_id: _id, error: _error, ...rest } = body;
  return { backups: { ...(rest as Backups), nextFrom: wait > 0 ? Date.now() + wait * 1000 : 0 } };
}

export type Accepted = { id?: string } & ApiErrorBody;

function post<T>(path: string, body: object, csrf: string): Promise<ApiResult<T & ApiErrorBody>> {
  return apiRequest(`/api/v1/backups/${path}`, { method: "POST", csrf, body: JSON.stringify(body) });
}

export function runBackup(csrf: string) {
  return post<Accepted>("run", {}, csrf);
}

/** Deletes these first. The server knows no other way to get the room. */
export function runBackupInstead(remove: string[], ownerPassword: string, csrf: string) {
  return post<Accepted>("run", { remove, owner_password: ownerPassword }, csrf);
}

/** Ends the backup or the restore with this ID. */
export function stopRun(id: string, csrf: string) {
  return post<Accepted>("stop", { id }, csrf);
}

export type ScheduleChoice = Pick<Schedule, "enabled" | "days" | "time" | "every"> & Pick<Backups, "keep_days">;
export type ChosenSchedule = Pick<Backups, "schedule" | "keep_days">;

export function setSchedule(choice: ScheduleChoice, ownerPassword: string, csrf: string) {
  return apiRequest<ChosenSchedule & ApiErrorBody>("/api/v1/backups/schedule", {
    method: "PUT",
    csrf,
    body: JSON.stringify({ ...choice, owner_password: ownerPassword }),
  });
}

export type RestoreRequest = { backup_id: string; what: "database"; database: string; way: RestoreWay } | { backup_id: string; what: "redis"; way: "replace" };

export function restoreBackup(request: RestoreRequest, ownerPassword: string, csrf: string) {
  return post<Accepted>("restore", { ...request, owner_password: ownerPassword }, csrf);
}

/** What was kept and what is in use change places. */
export function exchangeKept(id: string, ownerPassword: string, csrf: string) {
  return post<Accepted>(`kept/${id}/exchange`, { owner_password: ownerPassword }, csrf);
}

export function deleteKept(id: string, nameConfirmation: string, ownerPassword: string, csrf: string) {
  return post<Accepted>(`kept/${id}/delete`, { name_confirmation: nameConfirmation, owner_password: ownerPassword }, csrf);
}

/** `lastOf` repeats what the page showed, so that nothing more goes than the owner read. */
export function deleteBackup(id: string, lastOf: string[], ownerPassword: string, csrf: string) {
  return post<Accepted>(`${id}/delete`, { owner_password: ownerPassword, last_of: lastOf }, csrf);
}

export type DownloadTicket = { ticket?: string; name?: string; size_bytes?: number } & ApiErrorBody;

export function askForFile(id: string, filePassword: string, ownerPassword: string, csrf: string) {
  return post<DownloadTicket>(`${id}/download`, { file_password: filePassword, owner_password: ownerPassword }, csrf);
}

/** Works once, for a minute and in this session. */
export function downloadPath(ticket: string): string {
  return `/api/v1/backups/download/${encodeURIComponent(ticket)}`;
}

export type FilePlace = { id?: string; received_bytes?: number; piece_bytes?: number } & ApiErrorBody;

/**
 * The first bytes of a file. A backup that is downloaded twice has the same name and size, but is locked differently
 * each time, and these differ. A file that cannot be read says so with its first piece.
 */
export async function beginsOf(file: File): Promise<string> {
  const bytes = await file
    .slice(0, 256)
    .arrayBuffer()
    .catch(() => new ArrayBuffer(0));
  return btoa(String.fromCharCode(...new Uint8Array(bytes)));
}

/** What the server is told about a file, so that it goes on only with the same one. */
export async function fileFacts(file: File) {
  return { name: file.name, size_bytes: file.size, begins: await beginsOf(file) };
}

/** Begins to send a file, or goes on with it. */
export async function beginFile(file: File, csrf: string, signal?: AbortSignal) {
  return apiRequest<FilePlace>("/api/v1/backups/file", {
    method: "POST",
    csrf,
    signal,
    body: JSON.stringify(await fileFacts(file)),
  });
}

export function sendPiece(id: string, offset: number, piece: ArrayBuffer, csrf: string, signal?: AbortSignal) {
  return apiRequest<FilePlace>(`/api/v1/backups/file/${id}?offset=${offset}`, { method: "PUT", csrf, signal, body: piece });
}

export function forgetFile(id: string, csrf: string) {
  return apiRequest<ApiErrorBody>(`/api/v1/backups/file/${id}`, { method: "DELETE", csrf });
}

export function openFile(id: string, filePassword: string, ownerPassword: string, csrf: string, signal?: AbortSignal) {
  return apiRequest<ApiErrorBody>(`/api/v1/backups/file/${id}/open`, {
    method: "POST",
    csrf,
    signal,
    body: JSON.stringify({ file_password: filePassword, owner_password: ownerPassword }),
  });
}
