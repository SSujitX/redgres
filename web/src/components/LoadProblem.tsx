/** A part of a page that could not be loaded. The rest of the page stays as it is. */
export default function LoadProblem({ text, onRetry }: { text: string; onRetry: () => void }) {
  return (
    <div className="load-problem">
      <p className="form-warning" role="alert">
        {text}
      </p>
      <button
        type="button"
        className="text-button"
        onClick={(event) => {
          // The button goes away with the message.
          event.currentTarget.closest("section")?.querySelector<HTMLElement>("h2")?.focus({ preventScroll: true });
          onRetry();
        }}
      >
        Try again
      </button>
    </div>
  );
}
