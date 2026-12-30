import { useCallback, useEffect, useRef, useState } from "react";
import { loadMessage } from "../../api/client";
import { fetchExtensions, type Extensions } from "../../api/extensions";

const answerWithin = 15_000;
const notListed = "the extensions cannot be listed";
/** What stands on the page then is from an earlier answer. */
const notRead = "this list may be out of date";

export type ExtensionsRead = {
  /** Null until the server has answered once. */
  answer: Extensions | null;
  /** Why the last question got no answer, or empty. An earlier answer stays on the page. */
  problem: string;
  /**
   * Asks again. Without `byOwner` it is the page that asks, and that keeps no session alive. `then` runs together
   * with the answer, or when there is none.
   */
  read: (byOwner?: boolean, then?: () => void) => void;
  /** For the button beside the problem: the message goes, the page is as while loading, and the server is asked again. */
  retry: () => void;
};

/**
 * The extensions of PostgreSQL and where each is on. The page asks when it opens and when the owner comes
 * back to it, and whoever uses this asks again after something was changed. Nothing is asked in between:
 * what runs on the server is told by the job itself.
 */
export function useExtensions(): ExtensionsRead {
  const [answer, setAnswer] = useState<Extensions | null>(null);
  const [problem, setProblem] = useState("");
  const request = useRef<AbortController | null>(null);
  const known = useRef(false);
  /** What waits for the next answer. A question that a newer one overtook leaves it to that one. */
  const waiting = useRef<(() => void)[]>([]);

  const read = useCallback((byOwner = false, then?: () => void) => {
    // The answer to an earlier question never lands on a newer one.
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    if (then) {
      waiting.current.push(then);
    }
    const goOn = () => waiting.current.splice(0).forEach((next) => next());
    const missing = known.current ? notRead : notListed;
    const limit = window.setTimeout(() => controller.abort(), answerWithin);
    const late = () => request.current !== controller;
    fetchExtensions(!byOwner, controller.signal, missing, (before) => {
      if (!late()) {
        known.current = true;
        setAnswer(before);
        setProblem("");
      }
    })
      .then((result) => {
        if (late()) {
          return;
        }
        if (result.extensions) {
          known.current = true;
          setAnswer(result.extensions);
          setProblem("");
        } else {
          setProblem(result.problem);
        }
        goOn();
      })
      .catch(() => {
        if (!late()) {
          setProblem(loadMessage(null, missing));
          goOn();
        }
      })
      .finally(() => window.clearTimeout(limit));
  }, []);

  useEffect(() => {
    read(true);
    // Somebody can have installed or turned on something meanwhile, here or in a shell.
    function onVisibility() {
      if (!document.hidden) {
        read(true);
      }
    }
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
      request.current?.abort();
      request.current = null;
    };
  }, [read]);

  const retry = useCallback(() => {
    known.current = false;
    setAnswer(null);
    setProblem("");
    read(true);
  }, [read]);

  return { answer, problem, read, retry };
}
