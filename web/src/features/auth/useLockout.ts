import { useEffect, useEffectEvent, useState } from "react";

/** Retry-After as whole seconds, or null when the header is missing or unreadable. */
function retryAfterSeconds(value: string | null): number | null {
  const trimmed = value?.trim() ?? "";
  if (/^\d+$/.test(trimmed)) {
    return Number(trimmed);
  }
  const when = Date.parse(trimmed);
  return Number.isNaN(when) ? null : Math.max(1, Math.ceil((when - Date.now()) / 1000));
}

function formatWait(seconds: number): string {
  return seconds < 60
    ? `${seconds} ${seconds === 1 ? "second" : "seconds"}`
    : `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")} minutes`;
}

/**
 * Counts a lockout down to its end. `text` changes every second and is for the
 * eyes; `announcement` changes only at the start and the end, for screen readers.
 */
export function useLockout(onEnd: () => void) {
  const [until, setUntil] = useState<number | null>(null);
  const [remaining, setRemaining] = useState(0);
  const [announcement, setAnnouncement] = useState("");
  const ended = useEffectEvent(onEnd);

  useEffect(() => {
    if (until === null) {
      return;
    }
    const timer = window.setInterval(() => {
      const left = Math.max(0, Math.ceil((until - Date.now()) / 1000));
      setRemaining(left);
      if (left === 0) {
        setUntil(null);
        setAnnouncement("You can try again now.");
        ended();
      }
    }, 1000);
    return () => window.clearInterval(timer);
  }, [until]);

  return {
    locked: until !== null,
    text: until === null ? announcement : `Try again in ${formatWait(remaining)}.`,
    announcement,
    start(retryAfter: string | null) {
      const seconds = retryAfterSeconds(retryAfter);
      setUntil(seconds ? Date.now() + seconds * 1000 : null);
      setRemaining(seconds ?? 0);
      setAnnouncement(seconds ? `Try again in ${formatWait(seconds)}.` : retryAfter ? "Try again later." : "");
    },
    clear() {
      setUntil(null);
      setAnnouncement("");
    },
  };
}
