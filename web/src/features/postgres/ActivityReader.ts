import { fetchActivity, type Activity, type Lack } from "../../api/activity";

export type ActivityView = {
  /** The last answer. Null until there is one. */
  now: Activity | null;
  /** Why the last question got no answer, or empty. */
  problem: string;
  /** What PostgreSQL has none left of, also none for this page. */
  lack: Lack;
  live: "on" | "off" | "retrying";
};

const every = 3_000;
const everyWhenFailing = 5_000;
const answerWithin = 10_000;

/** Asks what PostgreSQL does every three seconds, one question at a time, and only while somebody looks. */
export class ActivityReader {
  private view: ActivityView = { now: null, problem: "", lack: "", live: "on" };
  private readonly listeners = new Set<() => void>();
  private following = true;
  private stopped = true;
  /** Somebody wants to see what has changed, although the page is paused. */
  private once = false;
  private request: AbortController | null = null;
  private timer = 0;

  readonly subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  readonly snapshot = () => this.view;

  private set(next: Partial<ActivityView>) {
    this.view = { ...this.view, ...next };
    this.listeners.forEach((listener) => listener());
  }

  start() {
    this.stopped = false;
    this.schedule(0);
  }

  stop() {
    this.stopped = true;
    window.clearTimeout(this.timer);
    this.request?.abort();
    this.request = null;
  }

  follow(following: boolean) {
    this.following = following;
    this.set({ live: following ? "on" : "off" });
    this.schedule(0);
  }

  /** Looks at once, also when the page is paused: the owner has just stopped something. */
  look() {
    this.request?.abort();
    this.request = null;
    this.once = true;
    this.schedule(0);
  }

  /** A tab that nobody sees asks for nothing. It catches up when it is shown again. */
  readonly onVisibility = () => this.schedule(0);

  private schedule(delay: number) {
    window.clearTimeout(this.timer);
    if (!this.stopped && (this.following || this.once) && !document.hidden) {
      this.timer = window.setTimeout(() => void this.ask(), delay);
    }
  }

  private async ask() {
    if (this.request) {
      return;
    }
    const request = new AbortController();
    this.request = request;
    const limit = window.setTimeout(() => request.abort(), answerWithin);
    const { value, problem, lack } = await fetchActivity(this.view.now !== null, request.signal);
    window.clearTimeout(limit);
    if (this.request !== request) {
      return;
    }
    this.request = null;
    // An answer that was on its way when the owner paused would move the page once more.
    if (!this.following && !this.once) {
      return;
    }
    this.once = false;
    const live = !this.following ? "off" : value ? "on" : "retrying";
    this.set(value ? { now: value, problem, lack, live } : { problem, lack, live });
    this.schedule(value ? every : everyWhenFailing);
  }
}
