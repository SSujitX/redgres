import { useEffect, useLayoutEffect, useState } from "react";

type Proceed = () => void;

/** Something on the page that leaving would lose: a password shown once, or changes nobody saved. */
type Guard = {
  oneTime: boolean;
  /** Null once there is nothing left to lose. */
  ask: ((proceed: Proceed) => void) | null;
};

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
  return guards.some((guard) => guard.ask !== null);
}

/** Runs `proceed` now, or after the owner agrees to lose what is open. */
export function confirmLeave(proceed: Proceed): void {
  // What was opened last lies on top, and so does its question.
  const ask = guards.filter((guard) => guard.ask !== null).pop()?.ask;
  if (ask) {
    ask(proceed);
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
  const guard = useGuard(oneTime, !copied, onLeave, true);
  return { ...guard, question: copied ? null : guard.question };
}

/** The same question for changes that are not saved. The browser asks when the tab is closed. */
export function useUnsavedGuard(unsaved: boolean, onLeave: () => void) {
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
  return useGuard(unsaved, true, onLeave, false);
}

function useGuard(active: boolean, asks: boolean, onLeave: () => void, oneTime: boolean) {
  const [pending, setPending] = useState<{ guard: Guard; proceed: Proceed } | null>(null);

  // With the commit that shows it: a plain effect may run after the first click.
  useLayoutEffect(() => {
    if (!active) {
      return;
    }
    const guard: Guard = { oneTime, ask: null };
    guard.ask = asks ? (proceed) => setPending({ guard, proceed }) : null;
    return hold(guard);
  }, [active, asks, oneTime]);

  return {
    question: pending,
    stay: () => setPending(null),
    leave: () => {
      if (!pending) {
        return;
      }
      release(pending.guard);
      setPending(null);
      onLeave();
      // Something else on the page may have its own question.
      confirmLeave(pending.proceed);
    },
  };
}
