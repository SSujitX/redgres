import { fetchStats, fetchStatsHistory, type Stats } from "../../api/server";
import { fromHistory, fromStats, together, withinWindow, type Point } from "./series";

export type StatsView = {
  /** The last answer. Null until there is one. */
  stats: Stats | null;
  /** The last hour, the newest measurement at its end. */
  points: Point[];
  everyMs: number;
  /** Whether the server has answered what it kept, so that a short line is not taken for the whole. */
  complete: boolean;
  live: "on" | "off" | "retrying";
};

const every = 2_000;
const everyWhenFailing = 5_000;
const answerWithin = 10_000;
const historyAgainAfter = 15_000;

/** Reads the last hour once and then the present every two seconds, one question at a time. */
export class StatsReader {
  private view: StatsView = { stats: null, points: [], everyMs: 10_000, complete: false, live: "on" };
  private readonly listeners = new Set<() => void>();
  /** What the server kept, and the samples since then that will become its next point here. */
  private kept: Point[] = [];
  private samples: Point[] = [];
  private historyAsked = 0;
  private following = true;
  private stopped = true;
  private request: AbortController | null = null;
  private timer = 0;

  readonly subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  readonly snapshot = () => this.view;

  private set(next: Partial<StatsView>) {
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

  /** A tab that nobody sees asks for nothing. It catches up when it is shown again. */
  readonly onVisibility = () => this.schedule(0);

  private schedule(delay: number) {
    window.clearTimeout(this.timer);
    if (!this.stopped && this.following && !document.hidden) {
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
    const stats = await fetchStats(this.view.stats !== null, request.signal).catch(() => null);
    const now = stats ? Date.parse(stats.at) : 0;
    const history = this.behind(now) ? await fetchStatsHistory(request.signal).catch(() => null) : null;
    window.clearTimeout(limit);
    if (this.request !== request) {
      return;
    }
    this.request = null;
    // An answer that was on its way when the owner paused would move the page once more.
    if (!this.following) {
      return;
    }
    if (stats === null) {
      this.set({ live: "retrying" });
      this.schedule(everyWhenFailing);
      return;
    }
    if (history) {
      this.kept = history.points.map(fromHistory);
      this.samples = [];
    }
    const everyMs = history ? history.every * 1000 : this.view.everyMs;
    this.set({
      stats,
      points: this.add(fromStats(stats), everyMs),
      everyMs,
      complete: this.view.complete || history !== null,
      live: "on",
    });
    this.schedule(every);
  }

  /** The server went on measuring while this page did not ask. */
  private behind(now: number): boolean {
    if (now === 0) {
      return false;
    }
    const last = this.view.points.at(-1);
    const missing = !last || now - last.t > this.view.everyMs * 2 || !this.view.complete;
    if (!missing || now - this.historyAsked < historyAgainAfter) {
      return false;
    }
    this.historyAsked = now;
    return true;
  }

  /** The points with the newest sample at their end. Several samples become one kept point, as on the server. */
  private add(sample: Point, everyMs: number): Point[] {
    const last = this.kept.at(-1);
    this.samples.push(sample);
    if (!last || sample.t - last.t >= everyMs) {
      this.kept = [...this.kept, together(this.samples)];
      this.samples = [];
    }
    this.kept = withinWindow(this.kept, sample.t);
    return [...this.kept.filter((point) => point.t < sample.t), sample];
  }
}
