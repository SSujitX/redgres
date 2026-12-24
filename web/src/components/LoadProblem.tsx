import { useLayoutEffect, useRef } from "react";

/**
 * What could not be loaded: a part of a page, or a page. The text says what is wrong and what that means, and
 * the button says what to do. `onRetry` takes the message away before it asks again.
 */
export default function LoadProblem({ text, onRetry }: { text: string; onRetry: () => void }) {
  const buttonRef = useRef<HTMLButtonElement | null>(null);

  // The button goes away with the message, also when an answer comes by itself. The focus stays at this part.
  useLayoutEffect(() => {
    const button = buttonRef.current;
    return () => {
      if (button === null || document.activeElement !== button) {
        return;
      }
      const part = button.closest<HTMLElement>("[tabindex], section, article");
      const target = part?.matches("[tabindex]") ? part : part?.querySelector<HTMLElement>("h1, h2, h3");
      if (target) {
        target.tabIndex = -1;
        target.focus({ preventScroll: true });
      }
    };
  }, []);

  return (
    <div className="load-problem">
      <p className="form-warning" role="alert">
        {text}
      </p>
      <button
        ref={buttonRef}
        type="button"
        className="text-button"
        onClick={(event) => {
          // Safari does not focus a button that is pressed.
          event.currentTarget.focus({ preventScroll: true });
          onRetry();
        }}
      >
        Try again
      </button>
    </div>
  );
}
