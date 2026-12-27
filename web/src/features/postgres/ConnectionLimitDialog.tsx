import { useId, useState, type RefObject } from "react";
import Dialog from "../../components/Dialog";
import NameText from "../../components/NameText";

export const smallestLimit = 2;
export const largestLimit = 500;

/** The number that was typed, or null when it cannot be a limit. */
function limitIn(text: string): number | null {
  const value = /^\d{1,3}$/.test(text.trim()) ? Number(text) : 0;
  return value >= smallestLimit && value <= largestLimit ? value : null;
}

/** How many connections the user of a database may hold at the same time. */
export default function ConnectionLimitDialog({
  user,
  limit,
  used,
  error,
  submitting,
  returnFocusRef,
  onCancel,
  onSubmit,
}: {
  user: string;
  /** Null when there is none now. */
  limit: number | null;
  used: number;
  error: string;
  submitting: boolean;
  returnFocusRef?: RefObject<HTMLElement | null>;
  onCancel: () => void;
  onSubmit: (limit: number | null) => void;
}) {
  const [text, setText] = useState(limit === null ? "" : String(limit));
  const [none, setNone] = useState(limit === null);
  const id = useId();
  const typed = limitIn(text);
  const wrong = !none && text.trim() !== "" && typed === null;
  return (
    <Dialog
      title="Change the connection limit"
      intro={
        <>
          How many connections{" "}
          <span className="identifier bidi-isolate">
            <NameText value={user} />
          </span>{" "}
          may hold at the same time. It holds {used} now.
        </>
      }
      confirmLabel="Save"
      incomplete={(!none && typed === null) || (none ? null : typed) === limit}
      submitting={submitting}
      error={error}
      errorId={`${id}-error`}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => onSubmit(none ? null : typed)}
    >
      <div className="field-stack">
        <label htmlFor={`${id}-limit`}>Connections at most</label>
        <input
          id={`${id}-limit`}
          className="limit-input"
          inputMode="numeric"
          autoComplete="off"
          maxLength={3}
          value={none ? "" : text}
          disabled={none || submitting}
          onChange={(event) => setText(event.target.value)}
          aria-invalid={wrong || undefined}
          aria-describedby={`${id}-rule`}
        />
        <p id={`${id}-rule`} className={wrong ? "field-problem" : "field-hint"} role={wrong ? "alert" : undefined}>
          From {smallestLimit} to {largestLimit}. Redgres needs one itself to show the tables.
        </p>
        <label className="care-agree">
          <input type="checkbox" checked={none} disabled={submitting} onChange={(event) => setNone(event.target.checked)} />
          No limit
        </label>
      </div>
      <p className="muted-copy">
        All databases share the connections of PostgreSQL. A program that takes too many keeps the others out. Give one
        that uses the pooled port at least 10, because PgBouncer opens up to 8 for it. Connections that are open stay
        open.
      </p>
    </Dialog>
  );
}
