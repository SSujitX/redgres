import { apiRequest, type ApiErrorBody } from "./client";

export type BackupStatus = {
  configured: boolean;
  last_run?: { finished_at?: string; outcome?: string; failure_code?: string };
  last_backup?: { completed_at?: string; database_count?: number; size_bytes?: number };
  last_restore_test?: { completed_at?: string; outcome?: string };
  off_host?: { configured?: boolean; completed?: boolean; copied_at?: string };
  request_id?: string;
};

export async function fetchBackupStatus(init: RequestInit = {}) {
  return apiRequest<BackupStatus & ApiErrorBody>("/api/v1/backup", init);
}
