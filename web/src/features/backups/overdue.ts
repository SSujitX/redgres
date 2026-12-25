import { useEffect, useState } from "react";
import { fetchStorage } from "../../api/storage";
import { sinceMs, staleAfter } from "./backupText";

/**
 * Whether this server is old enough for a backup: its audit log begins with the installation, and goes back further
 * than the longest time between two backups. False as well when nobody knows.
 */
export async function isOverdue(signal: AbortSignal): Promise<boolean> {
  const answer = await fetchStorage({ signal }).catch(() => null);
  return answer?.status === 200 && sinceMs(answer.body.audit?.oldest_at ?? "") > staleAfter;
}

/** The same for a page. It asks only when there is `none`. */
export function useOverdue(none: boolean): boolean {
  const [overdue, setOverdue] = useState(false);
  useEffect(() => {
    if (!none) {
      return;
    }
    const controller = new AbortController();
    void isOverdue(controller.signal).then((is) => controller.signal.aborted || setOverdue(is));
    return () => controller.abort();
  }, [none]);
  return none && overdue;
}
