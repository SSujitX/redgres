import { useEffect, useRef, type RefObject } from "react";
import { useLeaveGuard } from "./leaveGuard";

/**
 * What a ticket does with something that is shown only once: leaving asks until it
 * was copied, and closing the tab does too. `onLeave` clears it.
 */
export function useOneTime(oneTime: boolean, copied: boolean, onLeave: () => void) {
  useEffect(() => {
    if (!oneTime || copied) {
      return;
    }
    function onBeforeUnload(event: BeforeUnloadEvent) {
      event.preventDefault();
    }
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => window.removeEventListener("beforeunload", onBeforeUnload);
  }, [oneTime, copied]);
  return useLeaveGuard(oneTime, copied, onLeave);
}

type LeaveQuestionProps = {
  id: string;
  /** What is shown once, such as "password". */
  what: string;
  /** Has the focus after Stay. */
  titleRef: RefObject<HTMLElement | null>;
  onStay: () => void;
  onLeave: () => void;
};

/** The question takes the place of the foot, in the ticket it is about. */
export function LeaveQuestion({ id, what, titleRef, onStay, onLeave }: LeaveQuestionProps) {
  const stayRef = useRef<HTMLButtonElement>(null);

  useEffect(() => stayRef.current?.focus(), []);

  function stay() {
    onStay();
    titleRef.current?.focus();
  }

  return (
    <div
      className="ticket-leave"
      role="group"
      aria-labelledby={id}
      onKeyDown={(event) => {
        if (event.key === "Escape") {
          stay();
        }
      }}
    >
      <p id={id}>This {what} is shown only once. Leave without copying it?</p>
      <div className="form-actions">
        <button ref={stayRef} type="button" className="primary-button" onClick={stay}>
          Stay
        </button>
        <button type="button" className="text-button" onClick={onLeave}>
          Leave
        </button>
      </div>
    </div>
  );
}
