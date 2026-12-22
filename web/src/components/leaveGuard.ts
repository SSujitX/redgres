import { useLayoutEffect, useState } from "react";

type Proceed = () => void;

/** The one-time ticket on screen. `ask` is null once its password is copied. */
let ticket: { ask: ((proceed: Proceed) => void) | null } | null = null;

export function oneTimeTicketOpen(): boolean {
  return ticket !== null;
}

/** True while leaving would lose a password that nobody can show again. */
export function leaveNeedsAnswer(): boolean {
  return ticket !== null && ticket.ask !== null;
}

/** Runs `proceed` now, or after the owner answers "Leave" in the open ticket. */
export function confirmLeave(proceed: Proceed): void {
  if (ticket?.ask) {
    ticket.ask(proceed);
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
  const [pending, setPending] = useState<{ proceed: Proceed } | null>(null);

  // With the commit that shows the password: a plain effect may run after the first click.
  useLayoutEffect(() => {
    if (!oneTime) {
      return;
    }
    const own = { ask: copied ? null : (proceed: Proceed) => setPending({ proceed }) };
    ticket = own;
    return () => {
      if (ticket === own) {
        ticket = null;
      }
    };
  }, [oneTime, copied]);

  return {
    question: copied ? null : pending,
    stay: () => setPending(null),
    leave: () => {
      ticket = null;
      setPending(null);
      onLeave();
      pending?.proceed();
    },
  };
}
