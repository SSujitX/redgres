import { useCallback, useEffect, useRef, useState } from "react";
import { fetchCare, type Care, type CareRequest, type CareRun } from "../../api/server";
import { isBusy } from "./careText";

const askEvery = 2_000;
const answerWithin = 10_000;
/** A service that restarts does not answer for some seconds. Only a longer silence is worth a word. */
const patience = 6_000;
export const noAnswer = "The server does not answer. This page keeps asking.";
/** So long the result of a run is news, also after the page was loaded again. */
const newsFor = 600_000;

export type ServerCare = {
  /** Null until the server has answered once. */
  care: Care | null;
  error: string;
  /** Somebody wants to know, and the answer is on its way. */
  asking: boolean;
  /** Since when the server has not answered, or 0. */
  silentSince: number;
  /** The last run ended while this page was open, or a moment before. */
  news: boolean;
  look: () => void;
  /** Takes over what was just asked for, before the server says anything about it. */
  accept: (id: string, request: CareRequest) => void;
};

/**
 * What waits on this server and what happens there. While something runs the server is asked
 * every two seconds, also after a reload; it may answer nothing while it restarts.
 */
export function useCare(onEnd: (run: CareRun) => void): ServerCare {
  const [care, setCare] = useState<Care | null>(null);
  const [error, setError] = useState("");
  const [asking, setAsking] = useState(false);
  const [silentSince, setSilentSince] = useState(0);
  const [asked, setAsked] = useState(0);
  const [endedHere, setEndedHere] = useState("");
  const latest = useRef(care);
  latest.current = care;
  const end = useRef(onEnd);
  end.current = onEnd;
  const busy = isBusy(care?.run ?? null);
  /** Somebody opened the page, came back to it or pressed a button. What the page asks by itself keeps no session alive. */
  const byOwner = useRef(true);

  useEffect(() => {
    let over = false;
    let timer = 0;
    let request: AbortController | null = null;
    let quietFrom = 0;

    async function ask() {
      const live = !byOwner.current;
      byOwner.current = false;
      request = new AbortController();
      const limit = window.setTimeout(() => request?.abort(), answerWithin);
      const answer = await fetchCare(live, request.signal).catch(() => ({ care: null, error: "" }));
      window.clearTimeout(limit);
      if (over) {
        return;
      }
      setAsking(false);
      const before = latest.current?.run ?? null;
      if (answer.care) {
        quietFrom = 0;
        setSilentSince(0);
        setError("");
        setCare(answer.care);
        const { run } = answer.care;
        if (isBusy(before) && run && !isBusy(run)) {
          setEndedHere(run.id);
          end.current(run);
        }
      } else {
        quietFrom ||= Date.now();
        if (isBusy(before)) {
          setSilentSince(Date.now() - quietFrom >= patience ? quietFrom : 0);
        } else {
          setError(answer.error ? `${answer.error} This page keeps asking.` : noAnswer);
        }
      }
      if (answer.care === null || isBusy(answer.care.run)) {
        timer = window.setTimeout(() => void ask(), askEvery);
      } else if (answer.care.memoryFrom !== null) {
        // Then it can be freed again, and there is more of it than now.
        timer = window.setTimeout(() => void ask(), answer.care.memoryFrom - Date.now());
      }
    }

    // What was just asked for is known already, and the first answer about it can wait.
    timer = window.setTimeout(() => void ask(), busy ? 500 : 0);
    return () => {
      over = true;
      window.clearTimeout(timer);
      request?.abort();
    };
  }, [busy, asked]);

  const askNow = useCallback(() => {
    byOwner.current = true;
    setAsking(true);
    setAsked((count) => count + 1);
  }, []);

  // Somebody can have done something else meanwhile, or the daily look was made.
  useEffect(() => {
    function onVisibility() {
      if (!document.hidden) {
        askNow();
      }
    }
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, [askNow]);

  const run = care?.run ?? null;
  const ended = run?.ended_at ? Date.parse(run.ended_at) : NaN;
  return {
    care,
    error,
    asking,
    silentSince,
    news: run !== null && (run.id === endedHere || Math.abs(Date.now() - ended) < newsFor),
    look: askNow,
    accept: useCallback((id: string, asking: CareRequest) => {
      setCare(
        (now) =>
          now && {
            ...now,
            run: { id, running: true, waiting: true, step: "", failed: "", started_at: null, ended_at: null, ...asking },
          },
      );
    }, []),
  };
}
