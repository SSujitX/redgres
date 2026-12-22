import { useEffect, useRef, type RefObject } from "react";
import Dialog from "../../components/Dialog";
import Icon from "../../components/icons";
import PasswordField from "../../components/PasswordField";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import ValueText from "./ValueText";

export type ReviewItem = {
  key: string;
  /** The column, field or member. */
  name: string;
  kind: "change" | "add" | "remove";
  from: string | null;
  to: string | null;
  /** Why the server refused this one. */
  problem?: string;
};

export type ReviewGroup = {
  key: string;
  /** The row, such as `id 48210`. Empty when everything belongs to one thing. */
  label: string;
  items: ReviewItem[];
};

type ReviewDialogProps = {
  /** Where the changes go, such as `public.customers`. */
  target: string;
  groups: ReviewGroup[];
  password: string;
  error: string;
  submitting: boolean;
  returnFocusRef?: RefObject<HTMLElement | null>;
  onPasswordChange: (value: string) => void;
  onCancel: () => void;
  onConfirm: () => void;
};

/** The warning before anything is overwritten: every old value next to its new one. */
export default function ReviewDialog({
  target,
  groups,
  password,
  error,
  submitting,
  returnFocusRef,
  onPasswordChange,
  onCancel,
  onConfirm,
}: ReviewDialogProps) {
  const total = groups.reduce((sum, group) => sum + group.items.length, 0);
  const listRef = useRef<HTMLDivElement | null>(null);

  // A change that was refused can be far down the list.
  useEffect(() => {
    listRef.current?.querySelector(".review-refused")?.scrollIntoView?.({ block: "nearest" });
  }, [error]);

  return (
    <Dialog
      title={`Save ${countOf(total, "change")}?`}
      intro={
        <>
          In <span className="identifier">{displayText(target)}</span>. The old values are overwritten and Redgres keeps no
          copy of them.
        </>
      }
      confirmLabel={total === 1 ? "Save change" : `Save ${countOf(total, "change")}`}
      wide
      incomplete={password === ""}
      submitting={submitting}
      error={error}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={onConfirm}
    >
      <div ref={listRef} className="review dialog-scroll" role="group" aria-label="Changes" tabIndex={0}>
        {groups.map((group) => (
          <section key={group.key} aria-label={group.label || undefined}>
            {group.label ? <h3 className="identifier">{displayText(group.label)}</h3> : null}
            <dl>
              {group.items.map((item) => (
                <div key={item.key} className={item.problem ? "review-item review-refused" : "review-item"}>
                  <dt className="identifier">{displayText(item.name)}</dt>
                  <dd>
                    {item.kind === "add" ? null : (
                      <del>
                        <span className="visually-hidden">Old value: </span>
                        <ValueText value={item.from} />
                      </del>
                    )}
                    {item.kind === "remove" ? (
                      <span className="review-gone">Is removed</span>
                    ) : (
                      <ins>
                        <Icon name={item.kind === "add" ? "add" : "arrow-right"} size={14} />
                        <span className="visually-hidden">New value: </span>
                        <ValueText value={item.to} />
                      </ins>
                    )}
                    {item.problem ? <p className="field-problem">{item.problem}</p> : null}
                  </dd>
                </div>
              ))}
            </dl>
          </section>
        ))}
      </div>
      <PasswordField first value={password} submitting={submitting} onChange={onPasswordChange} />
    </Dialog>
  );
}
