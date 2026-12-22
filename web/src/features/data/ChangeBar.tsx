import { type RefObject } from "react";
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
  if (changes > 0) {
    return (
      <div className="change-bar has-changes" role="group" aria-label="Changes that are not saved">
        <p role="status">
          <strong>
            {countOf(changes, "change")}
            {about ? ` ${about}` : ""}
          </strong>{" "}
          <span>{note || "Nothing is saved yet."}</span>
        </p>
        <button type="button" className="text-button quiet-button" onClick={onDiscard}>
          Discard
        </button>
        <button ref={reviewRef} type="button" className="primary-button" onClick={onReview}>
          Review and save
        </button>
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
