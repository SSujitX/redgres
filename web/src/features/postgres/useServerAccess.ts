import { useEffect, useRef, useState } from "react";
import { fetchPostgresAccess, parsePostgresAccess, type PostgresAccess } from "../../api/postgresAccess";

const askEvery = 2_000;
const answerWithin = 15_000;
/** PostgreSQL restarts within some seconds. Only a longer silence is worth a word. */
const patience = 10_000;

export type ServerAccess = {
  /** Null until the server has answered once. */
  state: PostgresAccess | null;
  /** The server has not answered for a while. The page goes on asking. */
  silent: boolean;
  /** Grows when PostgreSQL has been restarted, or may have been. */
  settled: number;
  /** Takes over what the server said about a change that was just sent. */
  accept: (state: PostgresAccess) => void;
};

/**
 * Who may connect from other computers. While a change is being made the server is
 * asked every two seconds, also after a reload; it may answer nothing or 503 while
 * PostgreSQL restarts.
 */
export function useServerAccess(): ServerAccess {
  const [state, setState] = useState<PostgresAccess | null>(null);
  const [silent, setSilent] = useState(false);
  const [settled, setSettled] = useState(0);
  const latest = useRef(state);
  latest.current = state;
  const waiting = state === null || state.applying;

  useEffect(() => {
    if (!waiting) {
      return;
    }
    let ended = false;
    let timer = 0;
    let silentSince = 0;
    let request: AbortController | null = null;

    async function ask() {
      request = new AbortController();
      const limit = window.setTimeout(() => request?.abort(), answerWithin);
      let answer: PostgresAccess | null = null;
      try {
        const result = await fetchPostgresAccess({ signal: request.signal });
        answer = result.status === 200 ? parsePostgresAccess(result.body.access) : null;
      } catch {
        // Nobody answers while a service restarts. The next question follows.
      }
      window.clearTimeout(limit);
      if (ended) {
        return;
      }
      if (answer === null) {
        silentSince ||= Date.now();
        setSilent(Date.now() - silentSince >= patience);
      } else {
        // An answer after a silence can be the end of a restart that began before this page did.
        if ((latest.current?.applying || silentSince > 0) && !answer.applying) {
          setSettled((count) => count + 1);
        }
        silentSince = 0;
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
  }, [waiting]);

  return { state, silent, settled, accept: setState };
}
