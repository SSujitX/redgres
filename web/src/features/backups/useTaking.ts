import { useCallback, useEffect, useState } from "react";
import { fetchAuditEvents, type AuditEvent } from "../../api/audit";
import { downloadPath, type Backup, type Backups, type DownloadTicket } from "../../api/backups";

export type Taking = {
  backup: Backup;
  name: string;
  size: number;
  /** `sending` until the server says how it ended. */
  state: "sending" | "complete" | "cut";
};

type Before = {
  /** When the last complete download was, before this one began. */
  completed: string;
  /** The newest entry of the audit log then. */
  entry: number;
};

const askAuditEvery = 10_000;

async function auditEntries(signal?: AbortSignal): Promise<AuditEvent[] | null> {
  const result = await fetchAuditEvents({ limit: 50, live: true }, { signal }).catch(() => null);
  return result?.status === 200 && Array.isArray(result.body.events) ? result.body.events : null;
}

/** One press of a link that the page makes. The browser saves the file and shows how far it is. */
function press(path: string, name: string) {
  const link = document.createElement("a");
  link.href = path;
  link.download = name;
  link.hidden = true;
  document.body.append(link);
  link.click();
  link.remove();
}

/**
 * The download under way. The browser does not tell the page how it ends. The server does: `downloaded` changes when
 * all of it was sent, and otherwise the end is in the audit log.
 */
export function useTaking(downloaded: Backups["downloaded"]) {
  const [taking, setTaking] = useState<Taking | null>(null);
  const [before, setBefore] = useState<Before>({ completed: "", entry: 0 });
  const active = taking?.state === "sending";

  const take = useCallback(
    async (backup: Backup, { ticket = "", name = "", size_bytes: size = 0 }: DownloadTicket) => {
      const events = await auditEntries(AbortSignal.timeout(5_000));
      setBefore({ completed: downloaded?.at ?? "", entry: events?.[0]?.id ?? Infinity });
      setTaking({ backup, name, size, state: "sending" });
      press(downloadPath(ticket), name);
    },
    [downloaded?.at],
  );

  useEffect(() => {
    if (active && downloaded && downloaded.at !== before.completed && downloaded.backup_id === taking.backup.id) {
      setTaking({ ...taking, state: "complete" });
    }
  }, [active, downloaded, before.completed, taking]);

  useEffect(() => {
    if (!active) {
      return;
    }
    const controller = new AbortController();
    const timer = window.setInterval(async () => {
      const events = await auditEntries(controller.signal);
      const ended = events?.find(({ id, action, outcome }) => id > before.entry && action === "backup.download" && outcome === "failure");
      if (ended && !controller.signal.aborted) {
        setTaking((now) => now && { ...now, state: "cut" });
      }
    }, askAuditEvery);
    return () => {
      controller.abort();
      window.clearInterval(timer);
    };
  }, [active, before.entry]);

  return { taking, take, forget: useCallback(() => setTaking(null), []) };
}
