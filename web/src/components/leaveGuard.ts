import { useEffect, useLayoutEffect, useRef, useState } from "react";

type Proceed = () => void;

/** Something on the page that leaving would lose: a password shown once, or changes nobody saved. */
type Guard = {
  oneTime: boolean;
  /** What leaving loses, as a sentence. Empty once there is nothing left to lose. */
  loses: string;
  ask: (question: Question) => void;
  lose: () => void;
};

/** One question for everything that would be lost, however many things that are. */
type Question = { guards: Guard[]; proceed: Proceed };

const guards: Guard[] = [];

function hold(guard: Guard) {
  guards.push(guard);
  return () => release(guard);
}

function release(guard: Guard) {
  const at = guards.indexOf(guard);
  if (at >= 0) {
    guards.splice(at, 1);
  }
}

export function oneTimeTicketOpen(): boolean {
  return guards.some((guard) => guard.oneTime);
}

/** True while leaving would lose something. */
export function leaveNeedsAnswer(): boolean {
  return guards.some((guard) => guard.loses !== "");
}

/** Runs `proceed` now, or after the owner agrees to lose what is open. */
export function confirmLeave(proceed: Proceed): void {
  // What was opened last lies on top, so it asks, for the others as well.
  const held = guards.filter((guard) => guard.loses !== "").reverse();
  if (held.length > 0) {
    held[0].ask({ guards: held, proceed });
    return;
  }
  proceed();
}

/**
 * The ticket's side of the question. `onLeave` clears the password before the
 * way out that was asked about continues. Unmounting, as on session expiry,
 * ends the guard without asking.
 */
export function useLeaveGuard(oneTime: boolean, copied: boolean, onLeave: () => void) {
  const guard = useGuard(oneTime, copied ? "" : "A password that is shown only once has not been copied.", onLeave, true);
  return { ...guard, question: copied ? null : guard.question };
}

/**
 * The same question for changes that are not saved: `loses` says which, and is empty
 * when there are none. The browser asks when the tab is closed.
 */
export function useUnsavedGuard(loses: string, onLeave: () => void) {
  const unsaved = loses !== "";
  useEffect(() => {
    if (!unsaved) {
      return;
    }
    function onBeforeUnload(event: BeforeUnloadEvent) {
      event.preventDefault();
    }
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => window.removeEventListener("beforeunload", onBeforeUnload);
  }, [unsaved]);
  return useGuard(unsaved, loses, onLeave, false);
}

function useGuard(active: boolean, loses: string, onLeave: () => void, oneTime: boolean) {
  const [pending, setPending] = useState<Question | null>(null);
  const lose = useRef(onLeave);
  lose.current = onLeave;
  const own = useRef<Guard | null>(null);

  // With the commit that shows it: a plain effect may run after the first click.
  useLayoutEffect(() => {
    if (!active) {
      return;
    }
    const guard: Guard = { oneTime, loses: "", ask: setPending, lose: () => lose.current() };
    own.current = guard;
    return hold(guard);
  }, [active, oneTime]);

  // Not part of the effect above: a guard keeps its place while the sentence changes.
  useLayoutEffect(() => {
    if (own.current) {
      own.current.loses = loses;
    }
  }, [active, loses, oneTime]);

  return {
    /** Every sentence about what is lost, what lies on top first. */
    question: pending ? pending.guards.map((guard) => guard.loses).join(" ") : null,
    stay: () => setPending(null),
    leave: () => {
      if (!pending) {
        return;
      }
      setPending(null);
      for (const guard of pending.guards) {
        release(guard);
        guard.lose();
      }
      confirmLeave(pending.proceed);
    },
  };
}
