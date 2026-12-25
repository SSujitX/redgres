import { useEffect, useState } from "react";
import { fetchStorage } from "../../api/storage";
import { sinceMs, staleAfter } from "./backupText";

/**
 * Whether this server is old enough for a backup: it was installed longer ago than the longest time between two of
 * them. False as well when nobody knows.
 */
export async function isOverdue(signal: AbortSignal): Promise<boolean> {
  const answer = await fetchStorage({ signal }).catch(() => null);
  return answer?.status === 200 && sinceMs(answer.body.installed_at ?? "") > staleAfter;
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
