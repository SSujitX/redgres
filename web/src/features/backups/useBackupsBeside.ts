import { useCallback, useEffect, useRef, useState } from "react";
import { fetchBackups, type Backups } from "../../api/backups";

/**
 * The backups for a page that is about something else. It asks once, and again only when `read` is called.
 * Without an answer that page simply does not speak of them.
 */
export function useBackupsBeside(): { backups: Backups | null; read: () => void } {
  const [backups, setBackups] = useState<Backups | null>(null);
  const request = useRef<AbortController | null>(null);
  const read = useCallback(() => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    fetchBackups(false, controller.signal)
      .then((answer) => {
        if (!controller.signal.aborted && answer.backups) {
          setBackups(answer.backups);
        }
      })
      .catch(() => {});
  }, []);
  useEffect(() => {
    read();
    return () => request.current?.abort();
  }, [read]);
  return { backups, read };
}
