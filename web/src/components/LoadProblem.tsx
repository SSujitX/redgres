/** What could not be loaded: a part of a page, or a page. The button says what to do, so the text does not. */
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
          event.currentTarget.closest("section, article")?.querySelector<HTMLElement>("h1, h2")?.focus({ preventScroll: true });
          onRetry();
        }}
      >
        Try again
      </button>
    </div>
  );
}
