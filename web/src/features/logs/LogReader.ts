import { errorMessage, fetchLog, type LogEntry, type LogPage, type LogQuery } from "../../api/logs";

export type LogView = {
  phase: "loading" | "ready" | "failed";
  error: string;
  entries: LogEntry[];
  /** What `entries` answer. It stays until the next answer is here. */
  shown: LogQuery | null;
  /** What lies above the first line. `stopped` means that the server looked long enough and waits for a yes. */
  older: "none" | "more" | "loading" | "stopped" | "failed";
  live: "on" | "off" | "retrying";
  /** Whether the newest line is in view. */
  atEnd: boolean;
  /** Lines that came while it was not. */
  arrived: number;
};

type Piece = { older: string; entries: LogEntry[] };

const firstLines = 200;
const olderLines = 200;
const liveLines = 500;
const every = 2000;
const everyWhenFailing = 5000;
/** Beyond this the oldest lines leave the page. They can be loaded again. */
const mostLines = 3000;
const keepLines = 2000;
/** The page stops following when nobody looks at the end. */
const mostArrived = 2000;

const unavailable = "This log could not be read. Try again.";

function isPage(body: Partial<LogPage>): body is LogPage {
  return Array.isArray(body.entries) && typeof body.older === "string" && typeof body.newest === "string";
}

function before(page: LogPage): LogView["older"] {
  return page.older === "" ? "none" : page.partial ? "stopped" : "more";
}

/** Reads one log: its newest lines, older ones when asked, and new ones as they come. */
export class LogReader {
  private view: LogView = {
    phase: "loading",
    error: "",
    entries: [],
    shown: null,
    older: "none",
    live: "on",
    atEnd: true,
    arrived: 0,
  };
  private readonly listeners = new Set<() => void>();
  private query: LogQuery | null = null;
  private pieces: Piece[] = [];
  private newest = "";
  private requests = new AbortController();
  private timer = 0;
  private following = true;
  private polling = false;

  readonly subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  readonly snapshot = () => this.view;

  private set(next: Partial<LogView>) {
    this.view = { ...this.view, ...next };
    this.listeners.forEach((listener) => listener());
  }

  private lines(): LogEntry[] {
    return this.pieces.flatMap((piece) => piece.entries);
  }

  /** Starts at the newest lines. The lines of before stay in place until the new ones are here. */
  async open(query: LogQuery): Promise<void> {
    this.requests.abort();
    this.requests = new AbortController();
    const { signal } = this.requests;
    window.clearTimeout(this.timer);
    this.query = query;
    this.set({ phase: "loading", error: "" });
    const page = await this.ask({ limit: firstLines }, signal);
    if (signal.aborted) {
      return;
    }
    if (typeof page === "string") {
      this.pieces = [];
      this.newest = "";
      this.set({ phase: "failed", error: page, entries: [], shown: null });
      return;
    }
    this.start(page);
    this.schedule(every);
  }

  private start(page: LogPage) {
    this.pieces = [{ older: page.older, entries: page.entries }];
    this.newest = page.newest;
    this.set({
      phase: "ready",
      entries: page.entries,
      shown: this.query,
      older: before(page),
      live: this.following ? "on" : "off",
      atEnd: true,
      arrived: 0,
    });
  }

  /** The page, or what went wrong. */
  private async ask(page: { limit: number; before?: string; after?: string }, signal: AbortSignal): Promise<LogPage | string> {
    if (!this.query) {
      return unavailable;
    }
    try {
      const result = await fetchLog(this.query, page, signal);
      return result.status === 200 && isPage(result.body) ? result.body : errorMessage(result.body, unavailable);
    } catch {
      return unavailable;
    }
  }

  /** Loads the lines before the first one. */
  async loadOlder(): Promise<void> {
    const position = this.pieces[0]?.older;
    const { signal } = this.requests;
    if (!position || this.view.phase !== "ready" || this.view.older === "loading") {
      return;
    }
    this.set({ older: "loading" });
    const page = await this.ask({ limit: olderLines, before: position }, signal);
    if (signal.aborted) {
      return;
    }
    if (typeof page === "string") {
      this.set({ older: "failed" });
      return;
    }
    this.pieces.unshift({ older: page.older, entries: page.entries });
    this.set({ entries: this.lines(), older: before(page) });
  }

  /* ---------------------------------------------------------------- Live */

  follow(following: boolean) {
    this.following = following;
    this.set({ live: following ? "on" : "off" });
    if (following) {
      this.schedule(0);
    } else {
      window.clearTimeout(this.timer);
    }
  }

  /** Whether the newest line is in view. Only then may the oldest ones go. */
  look(atEnd: boolean) {
    if (atEnd === this.view.atEnd) {
      return;
    }
    const waiting = this.view.arrived >= mostArrived;
    this.set({ atEnd, arrived: 0 });
    if (waiting) {
      this.schedule(0);
    }
  }

  /** A tab that nobody sees asks for nothing. It catches up when it is shown again. */
  readonly onVisibility = () => {
    if (document.hidden) {
      window.clearTimeout(this.timer);
    } else {
      this.schedule(0);
    }
  };

  stop() {
    this.requests.abort();
    window.clearTimeout(this.timer);
  }

  private schedule(delay: number) {
    window.clearTimeout(this.timer);
    if (this.following && this.view.phase === "ready" && !document.hidden && this.view.arrived < mostArrived) {
      this.timer = window.setTimeout(() => void this.poll(), delay);
    }
  }

  private async poll() {
    // One at a time, or the same lines would come twice. The one on its way goes on by itself.
    if (this.polling) {
      return;
    }
    const { signal } = this.requests;
    this.polling = true;
    const after = this.newest;
    // A log that did not exist yet has no position to go on from.
    const page = await this.ask(after ? { limit: liveLines, after } : { limit: firstLines }, signal);
    this.polling = false;
    if (signal.aborted || !this.following) {
      return;
    }
    if (typeof page === "string") {
      this.set({ live: "retrying" });
      this.schedule(everyWhenFailing);
      return;
    }
    if (!after) {
      this.start(page);
    } else {
      this.newest = page.newest || after;
      this.append(page);
    }
    const behind = page.partial || page.entries.length >= liveLines;
    this.schedule(behind && this.newest !== after ? 0 : every);
  }

  private append(page: LogPage) {
    const last = this.pieces.at(-1);
    if (page.entries.length === 0) {
      if (this.view.live !== "on") {
        this.set({ live: "on" });
      }
      return;
    }
    if (last && last.entries.length < olderLines) {
      last.entries = [...last.entries, ...page.entries];
    } else {
      this.pieces.push({ older: page.older, entries: page.entries });
    }
    const { atEnd } = this.view;
    const arrived = atEnd ? 0 : this.view.arrived + page.entries.length;
    let { older } = this.view;
    if (atEnd && older !== "loading") {
      let total = this.pieces.reduce((sum, piece) => sum + piece.entries.length, 0);
      while (total > mostLines && this.pieces.length > 1 && total - this.pieces[0].entries.length >= keepLines) {
        total -= this.pieces[0].entries.length;
        this.pieces.shift();
        older = "more";
      }
    }
    this.set({ entries: this.lines(), older, arrived, live: "on" });
  }
}
