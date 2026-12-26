import { apiRequest, type ApiErrorBody } from "./client";

export type FailedDatabase = { name: string; reason?: string; last_good_at?: string | null };

export type BackupStatus = {
  configured: boolean;
  /** A chosen time is 12 hours or more ago, and there is no backup since then. */
  overdue?: boolean;
  last_run?: { finished_at?: string; outcome?: string; failure_code?: string };
  last_backup?: { completed_at?: string; database_count?: number; size_bytes?: number; failed_databases?: FailedDatabase[] };
  last_restore_test?: { completed_at?: string; outcome?: string };
  off_host?: { configured?: boolean; completed?: boolean; copied_at?: string };
  request_id?: string;
};

export async function fetchBackupStatus(init: RequestInit = {}) {
  return apiRequest<BackupStatus & ApiErrorBody>("/api/v1/backup", init);
}
