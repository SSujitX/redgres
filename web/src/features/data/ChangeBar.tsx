import { useEffect, useRef, useState, type RefObject } from "react";
import Dialog from "../../components/Dialog";
import { countOf } from "../../text/formatCount";
import type { PermissionState } from "./useChangeSwitches";

/** The foot of a sheet: what is waiting to be saved, or how to change something. */
export default function ChangeBar({
  changes,
  about,
  permission,
  hint,
  note,
  reviewRef,
  onAllow,
  onDiscard,
  onReview,
}: {
  changes: number;
  /** Such as "in 2 rows". */
  about?: string;
  permission: PermissionState;
  /** How to change a value, once that is allowed. */
  hint: string;
  /** What just happened, such as "2 rows saved." */
  note?: string;
  reviewRef: RefObject<HTMLButtonElement | null>;
  onAllow: (opener: HTMLElement) => void;
  onDiscard: () => void;
  onReview: () => void;
}) {
  const [asking, setAsking] = useState(false);
  const discardRef = useRef<HTMLButtonElement | null>(null);
  const waiting = changes > 0;

  // The bar comes to rest over the page, and on a small screen over the cell just changed.
  useEffect(() => {
    if (waiting) {
      document.activeElement?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    }
  }, [waiting]);

  if (waiting) {
    return (
      <div className="change-bar has-changes" role="group" aria-label="Changes that are not saved">
        <p role="status">
          <strong>
            {countOf(changes, "change")}
            {about ? ` ${about}` : ""}
          </strong>{" "}
          <span>{note || "Nothing is saved yet."}</span>
        </p>
        <button
          ref={discardRef}
          type="button"
          className="text-button quiet-button"
          onClick={() => (changes > 1 ? setAsking(true) : onDiscard())}
        >
          Discard
        </button>
        <button ref={reviewRef} type="button" className="primary-button" onClick={onReview}>
          Review and save
        </button>
        {asking ? (
          <Dialog
            title={`Discard ${countOf(changes, "change")}?`}
            intro="What you entered would be lost. The stored values stay as they are."
            cancelLabel="Keep them"
            confirmLabel="Discard"
            danger
            submitting={false}
            returnFocusRef={discardRef}
            onCancel={() => setAsking(false)}
            onConfirm={() => {
              setAsking(false);
              onDiscard();
            }}
          />
        ) : null}
      </div>
    );
  }
  return (
    <div className={note || hint || permission === "off" || permission === "server-off" ? "change-bar" : "change-bar is-empty"}>
      <p role="status">{note}</p>
      {permission === "off" ? (
        <p>
          Read only.{" "}
          <button type="button" className="link-button" onClick={(event) => onAllow(event.currentTarget)}>
            Allow changes
          </button>
        </p>
      ) : permission === "server-off" ? (
        <p>Read only. This server does not allow changes.</p>
      ) : (
        <p className="change-hint">{hint}</p>
      )}
    </div>
  );
}
