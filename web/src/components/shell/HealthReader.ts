import { isAnswer, subscribeAnswers } from "../../api/client";
import { errorMessage, fetchStatus, isStatusPayload, type StatusComponent } from "../../api/status";
import { leaveNeedsAnswer } from "../leaveGuard";

export type HealthState = "loading" | "healthy" | "degraded" | "unavailable";

export type HealthView = {
  /** Null until there is an answer, and when the last question got none. */
  components: StatusComponent[] | null;
  error: string;
  loading: boolean;
  /** How often there was an answer, or none. */
  answers: number;
  state: HealthState;
};

const unavailable = "Component status is unavailable. Try again.";
const sessionExpired = "Your session has expired. Sign in again to continue.";
const parts: StatusComponent["id"][] = ["redgres_state", "postgres_direct", "pgbouncer", "redis"];

const answerWithin = 10_000;
/** When the window comes back into view, an answer from just before still counts. */
const stillGood = 60_000;
/** The mark stands on every page, and on most of them nothing else would notice a stop. */
const againWhenHealthy = 5 * 60_000;
/** A service needs some seconds to start, and nobody should have to ask for the green mark. */
const againWhenNot = 15_000;

function stateOf(components: StatusComponent[]): HealthState {
  // A service nobody set up is not a fault, as on the overview.
  const fine = ["ok", "not_configured"];
  const states = new Map(components.map(({ id, state }) => [id, state]));
  return parts.every((id) => fine.includes(states.get(id) ?? "")) ? "healthy" : "degraded";
}

/**
 * The only place that reads the health of the server: for the mark in the top bar and for the pages that
 * show it. It asks when the console opens, when the owner does, when a page saw a service stop or come
 * back, when the server falls silent or answers again, and when the window comes back into view.
 */
export class HealthReader {
  private view: HealthView = { components: null, error: "", loading: true, answers: 0, state: "loading" };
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
      this.view.state === "healthy" ? againWhenHealthy : againWhenNot,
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
    const next = { loading: false, answers: this.view.answers + 1 };
    if (result?.status === 200 && isStatusPayload(result.body)) {
      const { components } = result.body;
      this.set({ ...next, components, error: "", state: stateOf(components) });
    } else {
      const error =
        result?.status === 401 ? sessionExpired : result && result.status !== 200 ? errorMessage(result.body, unavailable) : unavailable;
      this.set({ ...next, components: null, error, state: "unavailable" });
    }
    this.askAgainLater();
  }
}
