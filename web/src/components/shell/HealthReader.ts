import { isAnswer, loadMessage, subscribeAnswers } from "../../api/client";
import { fetchStatus, isStatusPayload, type Finding, type StatusComponent } from "../../api/status";
import { leaveNeedsAnswer } from "../leaveGuard";

export type HealthState = "loading" | "healthy" | "degraded" | "unavailable";

export type HealthView = {
  /** Null until there is an answer, and when the last question got none. */
  components: StatusComponent[] | null;
  /** What needs the owner. The mark in the top bar and Overview say the same. */
  findings: Finding[];
  error: string;
  loading: boolean;
  state: HealthState;
};

const answerWithin = 10_000;
/** When the window comes back into view, an answer from just before still counts. */
const stillGood = 60_000;
/** The mark stands on every page, and on most of them nothing else would notice a stop. */
const againWhenHealthy = 5 * 60_000;
/** A service needs some seconds to start, and nobody should have to ask for the green mark. */
const againWhenDown = 15_000;
/** The server looks after everything else once a minute. */
const againWhenNot = 60_000;

// A service nobody set up is not a fault, as on the overview.
const allAnswer = (components: StatusComponent[] | null) => components?.every(({ state }) => state !== "unavailable") === true;

/** How many things need a look. What only happened is none of them. */
export const toLookAt = (findings: Finding[]) => findings.filter(({ level }) => level !== "note").length;

/**
 * The only place that reads the health of the server: for the mark in the top bar and for the pages that
 * show it. It asks when the console opens, when the owner does, when a page saw a service stop or come
 * back, when the server falls silent or answers again, and when the window comes back into view.
 */
export class HealthReader {
  private view: HealthView = { components: null, findings: [], error: "", loading: true, state: "loading" };
  private readonly listeners = new Set<() => void>();
  private request: { controller: AbortController; byOwner: boolean } | null = null;
  private timer = 0;
  private answeredAt = 0;
  /** Whether the server said anything at all the last time. */
  private reached = true;
  private stopListening = () => {};

  readonly subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  readonly snapshot = () => this.view;

  private set(next: Partial<HealthView>) {
    this.view = { ...this.view, ...next };
    this.listeners.forEach((listener) => listener());
  }

  start() {
    this.stopListening = subscribeAnswers((answered) => {
      // Its own question, when there is one, tells more than this does.
      if (this.request === null && answered !== this.reached) {
        this.look();
      }
    });
    document.addEventListener("visibilitychange", this.onVisibility);
    void this.read(true);
  }

  stop() {
    this.stopListening();
    document.removeEventListener("visibilitychange", this.onVisibility);
    window.clearTimeout(this.timer);
    this.request?.controller.abort();
    this.request = null;
  }

  /** The owner asks. */
  readonly refresh = () => void this.read(true);

  /** Something may have changed. The last answer stays until there is a new one. */
  readonly look = () => {
    // An answer to the owner that is on its way says the same.
    if (!this.request?.byOwner) {
      void this.read(false);
    }
  };

  private readonly onVisibility = () => {
    window.clearTimeout(this.timer);
    if (document.hidden || this.request) {
      return;
    }
    if (this.view.state === "healthy" && Date.now() - this.answeredAt < stillGood) {
      this.askAgainLater();
    } else {
      this.look();
    }
  };

  private askAgainLater() {
    window.clearTimeout(this.timer);
    if (document.hidden) {
      return;
    }
    this.timer = window.setTimeout(
      () => {
        // A question that finds the session at its end closes the console. What is not kept yet stays until the owner goes on.
        if (leaveNeedsAnswer()) {
          this.askAgainLater();
        } else {
          this.look();
        }
      },
      this.view.state === "healthy" ? againWhenHealthy : allAnswer(this.view.components) ? againWhenNot : againWhenDown,
    );
  }

  private async read(byOwner: boolean) {
    window.clearTimeout(this.timer);
    this.request?.controller.abort();
    const controller = new AbortController();
    this.request = { controller, byOwner };
    if (byOwner) {
      this.set({ loading: true, error: "", state: this.view.components ? this.view.state : "loading" });
    }
    const limit = window.setTimeout(() => controller.abort(), answerWithin);
    const result = await fetchStatus(!byOwner, { signal: controller.signal }).catch(() => null);
    window.clearTimeout(limit);
    if (this.request?.controller !== controller) {
      return;
    }
    this.request = null;
    this.answeredAt = Date.now();
    this.reached = result !== null && isAnswer(result);
    if (result?.status === 200 && isStatusPayload(result.body)) {
      const { components, findings = [] } = result.body;
      const healthy = allAnswer(components) && toLookAt(findings) === 0;
      this.set({ loading: false, components, findings, error: "", state: healthy ? "healthy" : "degraded" });
    } else {
      const error = loadMessage(result, "it is not known what is running");
      this.set({ loading: false, components: null, findings: [], error, state: "unavailable" });
    }
    this.askAgainLater();
  }
}
