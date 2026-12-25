import { useEffect, useSyncExternalStore } from "react";
import { fetchAuditEvents, type AuditEvent } from "../../api/audit";
import { downloadPath, type Backup, type Backups, type DownloadTicket } from "../../api/backups";

/**
 * The download under way. The browser saves the file and does not tell the page how that ends. The server does:
 * `downloaded` changes when all of it was sent, and otherwise the end is in the audit log. It lives beside the pages,
 * because the download goes on while the owner looks at another one.
 */

export type Taking = {
  backup: Backup;
  name: string;
  size: number;
  /** `sending` until the server says how it ended, `unseen` when it does not even know of a beginning. */
  state: "sending" | "unseen" | "complete" | "cut";
  endedAt: string | null;
};

/** Nobody has said yet how it ended. */
export function isOpen(taking: Taking | null): boolean {
  return taking?.state === "sending" || taking?.state === "unseen";
}

const askEvery = 10_000;
/** The way to the file works for a minute, so after this a browser has begun or never will. */
const beginsWithin = 120_000;
/** As many entries as the server gives at once. */
const entries = 500;

async function auditEntries(signal: AbortSignal): Promise<AuditEvent[] | null> {
  const result = await fetchAuditEvents({ limit: entries, live: true }, { signal }).catch(() => null);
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

class FileTaker {
  private taking: Taking | null = null;
  private since = 0;
  /** When the last complete download was, before this one began. */
  private completed = "";
  /** The newest entry of the audit log before this one began, or null when it could not be read. */
  private newest: number | null = null;
  /** The request of this download, by which the server names how it ended. */
  private request = "";
  private pressed = false;
  private readonly listeners = new Set<() => void>();

  readonly subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  readonly snapshot = () => this.taking;

  private set(taking: Taking | null) {
    this.taking = taking;
    this.listeners.forEach((listener) => listener());
  }

  private end(state: "complete" | "cut") {
    if (this.taking) {
      this.set({ ...this.taking, state, endedAt: new Date().toISOString() });
    }
  }

  async take(backup: Backup, { ticket = "", name = "", size_bytes: size = 0 }: DownloadTicket, downloaded: Backups["downloaded"]) {
    const own: Taking = { backup, name, size, state: "sending", endedAt: null };
    this.since = Date.now();
    this.completed = downloaded?.at ?? "";
    this.newest = null;
    this.request = "";
    this.pressed = false;
    this.set(own);
    const events = await auditEntries(AbortSignal.timeout(5_000));
    // The owner signed out meanwhile.
    if (this.taking !== own) {
      return;
    }
    this.newest = events ? (events[0]?.id ?? 0) : null;
    this.pressed = true;
    press(downloadPath(ticket), name);
  }

  /** The server says which backup last left it completely. */
  arrived(downloaded: Backups["downloaded"]) {
    if (isOpen(this.taking) && downloaded && downloaded.at !== this.completed && downloaded.backup_id === this.taking?.backup.id) {
      this.end("complete");
    }
  }

  async look(signal: AbortSignal) {
    const own = this.taking;
    if (own === null || !this.pressed) {
      return;
    }
    const events = await auditEntries(signal);
    if (signal.aborted || this.taking !== own || !isOpen(own)) {
      return;
    }
    this.request ||= this.requestOf(own.backup, events ?? []);
    const entry = this.request ? events?.find(({ request_id, outcome }) => request_id === this.request && outcome !== "started") : undefined;
    const state = this.request || Date.now() - this.since < beginsWithin ? "sending" : "unseen";
    if (entry?.outcome === "failure") {
      this.end("cut");
    } else if (state !== own.state) {
      this.set({ ...own, state });
    }
  }

  /** The first that began after the press. Where nobody knows what was before it, the last one that has not ended. */
  private requestOf(backup: Backup, events: AuditEvent[]): string {
    const downloads = events.filter(({ action }) => action === "backup.download");
    const begun = downloads.filter(({ outcome, target }) => outcome === "started" && Date.parse(target ?? "") === Date.parse(backup.made_at));
    const { newest } = this;
    const own =
      newest === null
        ? begun.find((one) => !downloads.some(({ request_id, outcome }) => request_id === one.request_id && outcome !== "started"))
        : begun.filter(({ id }) => id > newest).at(-1);
    return own?.request_id ?? "";
  }

  forget() {
    if (this.taking) {
      this.set(null);
    }
  }
}

export const fileTaker = new FileTaker();

/** The download, and how it goes on as long as somebody looks. */
export function useFileTaker(downloaded: Backups["downloaded"]): Taking | null {
  const taking = useSyncExternalStore(fileTaker.subscribe, fileTaker.snapshot);
  const open = isOpen(taking);

  useEffect(() => fileTaker.arrived(downloaded), [taking, downloaded]);

  useEffect(() => {
    if (!open) {
      return;
    }
    const controller = new AbortController();
    const look = () => void fileTaker.look(controller.signal);
    look();
    const timer = window.setInterval(look, askEvery);
    return () => {
      controller.abort();
      window.clearInterval(timer);
    };
  }, [open]);

  return taking;
}
