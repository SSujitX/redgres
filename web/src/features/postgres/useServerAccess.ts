import { useEffect, useRef, useState } from "react";
import { fetchPostgresAccess, parsePostgresAccess, type PostgresAccess } from "../../api/postgresAccess";

const askEvery = 2_000;
const answerWithin = 15_000;
/** PostgreSQL restarts within some seconds. Only a longer silence is worth a word. */
const patience = 10_000;

export type ServerAccess = {
  /** Null until the server has answered once. */
  state: PostgresAccess | null;
  /** The server has not answered for a while. */
  silent: boolean;
  /** Asks again at once, with new patience. */
  askAgain: () => void;
  /** Grows when PostgreSQL has been restarted, or may have been. */
  settled: number;
  /** Takes over what the server said about a change that was just sent. */
  accept: (state: PostgresAccess) => void;
};

/**
 * Who may connect from other computers. While a change is being made the server is
 * asked every two seconds, also after a reload; it may answer nothing or 503 while
 * PostgreSQL restarts.
 *
 * `keepAsking`: whether to go on after a silence at the start. A page on which a late
 * answer would push away what the owner may already use waits to be told instead.
 */
export function useServerAccess(keepAsking = true): ServerAccess {
  const [state, setState] = useState<PostgresAccess | null>(null);
  const [silent, setSilent] = useState(false);
  const [settled, setSettled] = useState(0);
  const [asked, setAsked] = useState(0);
  const goesOn = useRef(keepAsking);
  goesOn.current = keepAsking;
  const latest = useRef(state);
  latest.current = state;
  const waiting = state === null || state.applying;

  useEffect(() => {
    if (!waiting) {
      return;
    }
    let ended = false;
    let timer = 0;
    // The first answer is waited for from the start, a later one from the first that did not come.
    let silentSince = latest.current === null ? Date.now() : 0;
    let toldSilent = false;
    let failed = false;
    let request: AbortController | null = null;

    const gaveUp = () => toldSilent && latest.current === null && !goesOn.current;

    async function ask() {
      if (gaveUp()) {
        return;
      }
      request = new AbortController();
      const limit = window.setTimeout(() => request?.abort(), latest.current === null ? patience : answerWithin);
      let answer: PostgresAccess | null = null;
      try {
        const result = await fetchPostgresAccess({ signal: request.signal });
        answer = result.status === 200 ? parsePostgresAccess(result.body.access) : null;
      } catch {
        // Nobody answers while a service restarts. The next question follows.
      }
      window.clearTimeout(limit);
      if (ended || gaveUp()) {
        return;
      }
      if (answer === null) {
        silentSince ||= Date.now();
        failed = true;
        toldSilent = Date.now() - silentSince >= patience;
        setSilent(toldSilent);
      } else {
        // An answer after a silence can be the end of a restart that began before this page did.
        if ((latest.current?.applying || failed) && !answer.applying) {
          setSettled((count) => count + 1);
        }
        silentSince = 0;
        failed = false;
        toldSilent = false;
        setSilent(false);
        setState(answer);
      }
      if (answer === null || answer.applying) {
        timer = window.setTimeout(() => void ask(), askEvery);
      }
    }

    if (latest.current === null) {
      void ask();
    } else {
      timer = window.setTimeout(() => void ask(), askEvery);
    }
    return () => {
      ended = true;
      window.clearTimeout(timer);
      request?.abort();
    };
  }, [waiting, asked]);

  function askAgain() {
    setSilent(false);
    setAsked((count) => count + 1);
  }

  return { state, silent, settled, askAgain, accept: setState };
}
