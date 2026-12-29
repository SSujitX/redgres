import { useCallback, useEffect, useRef, useState } from "react";
import { fetchBackups, type Backups } from "../../api/backups";
import { sessionExpired } from "../../api/client";

const askEvery = 2_000;
/** Where nothing runs and only something is missing: PostgreSQL that does not answer, or a server that stays away. */
const askSlowly = 10_000;
/** So often a page without an answer asks quickly. */
const quickly = 5;
const answerWithin = 10_000;
/** A service that restarts does not answer for some seconds. Only a longer silence is worth a word. */
const patience = 6_000;
const noAnswer = "The server does not answer.";
/** So long the end of something is news, also after the page was loaded again. */
const newsFor = 600_000;

/** An automatic backup begins within a minute or so of its time, and so long the page looks out for it. */
const beginsWithin = 180_000;
/** Where nothing is to come before. A clock that is ahead of the server or behind it makes the page neither miss a backup for good nor ask without end. */
const askRarely = 3_600_000;

/** What the server has just taken, until it says something about it itself. */
export type Taken = Partial<Pick<Backups, "backup" | "restore" | "file" | "backups" | "schedule" | "keep_days" | "copies">>;

export type ServerBackups = {
  /** Null until the server has answered once. */
  backups: Backups | null;
  error: string;
  /** Since when the server has not answered while something runs, or 0. */
  silentSince: number;
  look: () => void;
  accept: (taken: Taken) => void;
  /** It ended while this page was open, or a moment before. */
  isNews: (run: { id: string; ended_at: string | null }) => boolean;
};

export function runs(run: { running: boolean; waiting: boolean } | null): boolean {
  return run !== null && (run.running || run.waiting);
}

function isBusy(backups: Backups | null): boolean {
  return backups !== null && (runs(backups.backup) || runs(backups.restore) || backups.file?.state === "opening");
}

function isCopying(backups: Backups | null): boolean {
  return backups?.copies?.last?.running === true;
}

/** A copy begins some seconds after its backup. */
const copyFollows = 60_000;

/** The backup has just ended, and its copy is not under way yet. */
function expectsCopy({ backup, copies }: Backups): boolean {
  const since = Date.now() - Date.parse(backup?.ended_at ?? "");
  return (
    copies?.on === true &&
    backup?.backup_id !== "" &&
    copies.last?.backup_id !== backup?.backup_id &&
    since < copyFollows &&
    (backup?.by === "timer" || copies.after_own || !copies.last)
  );
}

/** When something begins by itself the next time: a backup, or one more try of a copy that did not work. 0 without any. */
function nextStart({ schedule, copies }: Backups): number {
  const times = [schedule?.next_at, copies?.last?.again].map((at) => Date.parse(at ?? "")).filter((at) => at > 0);
  return times.length > 0 ? Math.min(...times) : 0;
}

/** Whether `at` is only minutes ago. The clock of the server can be a little ahead. */
export function isRecent(at: number): boolean {
  return Math.abs(Date.now() - at) < newsFor;
}

/**
 * The backups of this server and what happens to them. While something runs the server is asked
 * every two seconds, also after a reload. `watching` asks although nothing runs: the browser
 * takes a file away, and only the server knows how that ends.
 */
export function useBackups(watching: boolean): ServerBackups {
  const [backups, setBackups] = useState<Backups | null>(null);
  const [error, setError] = useState("");
  const [silentSince, setSilentSince] = useState(0);
  const [asked, setAsked] = useState(0);
  const [endedHere, setEndedHere] = useState<string[]>([]);
  const latest = useRef(backups);
  latest.current = backups;
  const busy = isBusy(backups) || isCopying(backups) || watching;
  /** Somebody opened the page, came back to it or pressed a button. What the page asks by itself keeps no session alive. */
  const byOwner = useRef(true);
  /** When the next backup or copy begins by itself, as the server said it last, or 0. */
  const due = useRef(0);

  useEffect(() => {
    let over = false;
    let timer = 0;
    let request: AbortController | null = null;
    let quietFrom = 0;
    let misses = 0;

    async function ask() {
      const live = !byOwner.current;
      byOwner.current = false;
      request = new AbortController();
      const limit = window.setTimeout(() => request?.abort(), answerWithin);
      const answer = await fetchBackups(live, request.signal).catch(() => ({ backups: null, error: "" }));
      window.clearTimeout(limit);
      if (over) {
        return;
      }
      const before = latest.current;
      if (answer.backups) {
        quietFrom = 0;
        misses = 0;
        setSilentSince(0);
        setError("");
        setBackups(answer.backups);
        const { backup, restore } = answer.backups;
        const ended = [
          runs(before?.backup ?? null) && !runs(backup) ? backup?.id : "",
          runs(before?.restore ?? null) && !runs(restore) ? restore?.id : "",
        ].filter((id): id is string => Boolean(id));
        if (ended.length > 0) {
          setEndedHere((ids) => [...ids, ...ended]);
        }
      } else {
        quietFrom ||= Date.now();
        misses += 1;
        if (isBusy(before)) {
          setSilentSince(Date.now() - quietFrom >= patience ? quietFrom : 0);
        } else {
          setError(answer.error === sessionExpired ? answer.error : `${answer.error || noAnswer} This page keeps asking.`);
        }
      }
      const now = answer.backups ?? before;
      if (isBusy(now) || (answer.backups && isCopying(now)) || watching || (answer.backups === null && misses <= quickly)) {
        timer = window.setTimeout(() => void ask(), askEvery);
      } else if (answer.backups === null || (answer.backups.problem === "" && answer.backups.postgres === null) || expectsCopy(answer.backups)) {
        timer = window.setTimeout(() => void ask(), askSlowly);
      } else if (Date.now() >= due.current && Date.now() < due.current + beginsWithin) {
        timer = window.setTimeout(() => void ask(), askSlowly);
      } else {
        due.current = nextStart(answer.backups);
        const left = due.current - Date.now() + 1_000;
        timer = window.setTimeout(() => void ask(), left > 0 ? Math.min(left, askRarely) : askRarely);
      }
    }

    // What was just asked for is known already, and the first answer about it can wait.
    timer = window.setTimeout(() => void ask(), busy && latest.current ? 500 : 0);
    return () => {
      over = true;
      window.clearTimeout(timer);
      request?.abort();
    };
  }, [busy, watching, asked]);

  const look = useCallback(() => {
    byOwner.current = true;
    setAsked((count) => count + 1);
  }, []);

  // An automatic backup can have run meanwhile, or somebody did something in another window.
  useEffect(() => {
    function onVisibility() {
      if (!document.hidden) {
        look();
      }
    }
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, [look]);

  return {
    backups,
    error,
    silentSince,
    look,
    accept: useCallback((taken: Taken) => setBackups((now) => now && { ...now, ...taken }), []),
    isNews: (run) => endedHere.includes(run.id) || isRecent(Date.parse(run.ended_at ?? "")),
  };
}
