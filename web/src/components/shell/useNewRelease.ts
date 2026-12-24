import { useEffect, useRef, useSyncExternalStore } from "react";
import { newRelease, subscribeNewRelease, tellNewRelease } from "../../api/newRelease";
import { fetchCare } from "../../api/server";
import type { PageId } from "../../route";
import { leaveNeedsAnswer } from "../leaveGuard";

/** The server looks for a release once a day, so a tab that stays open need not ask more often. */
const againAfter = 60 * 60_000;

/**
 * The version of Redgres that is out and not installed, or empty. The pages that read the state of
 * the server tell it by themselves; the shell asks only when it opens on another one.
 */
export function useNewRelease(section: PageId): string {
  const version = useSyncExternalStore(subscribeNewRelease, newRelease);
  const shown = useRef(section);
  shown.current = section;
  useEffect(() => {
    const controller = new AbortController();
    let askedAt = Date.now();
    function ask() {
      askedAt = Date.now();
      // It does not count as use of the session. Without an answer the menu stays as it is.
      fetchCare(true, controller.signal).catch(() => {});
    }
    function onVisibility() {
      if (!document.hidden && Date.now() - askedAt >= againAfter && !leaveNeedsAnswer()) {
        ask();
      }
    }
    if (shown.current !== "overview" && shown.current !== "updates") {
      ask();
    }
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      controller.abort();
      document.removeEventListener("visibilitychange", onVisibility);
      tellNewRelease("");
    };
  }, []);
  return version;
}
