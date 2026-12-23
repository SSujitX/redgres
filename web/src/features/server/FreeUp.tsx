import { useState, type RefObject } from "react";
import type { CarePart, CareRequest, CareState } from "../../api/server";
import CareDialog from "./CareDialog";
import { partOrder } from "./careText";
import { PartRow } from "./CleanUp";

type FreeUpProps = {
  csrf: string;
  state: CareState;
  returnFocusRef: RefObject<HTMLElement | null>;
  onStarted: (id: string, request: CareRequest) => void;
  onOutdated: () => void;
  onCancel: () => void;
};

/** What can be given back right now: the memory first, then everything on the disk that nothing needs. */
export function freeable(state: CareState | null): CareState["clean"] {
  const order: CarePart[] = ["memory", ...partOrder];
  return order.flatMap((part) => state?.clean.find((item) => item.part === part && item.count > 0) ?? []);
}

/** Asks what to give back, with the size of each part. Everything is chosen, because nothing of it is missed. */
export default function FreeUp({ csrf, state, returnFocusRef, onStarted, onOutdated, onCancel }: FreeUpProps) {
  const [left, setLeft] = useState<CarePart[]>([]);
  const rows = freeable(state);
  const chosen = rows.map(({ part }) => part).filter((part) => !left.includes(part));
  return (
    <CareDialog
      csrf={csrf}
      question={{
        title: "Free up memory and disk?",
        intro: "No program is stopped. Your databases, backups, logs and settings are not touched.",
        confirm: "Free up",
        request: { action: "clean", plan: state.plan, parts: chosen },
        incomplete: chosen.length === 0,
        children: (
          <ul className="care-rows">
            {rows.map((item) => (
              <PartRow
                key={item.part}
                item={item}
                chosen={chosen.includes(item.part)}
                busy={false}
                onToggle={(take) => setLeft((now) => (take ? now.filter((part) => part !== item.part) : [...now, item.part]))}
              />
            ))}
          </ul>
        ),
      }}
      returnFocusRef={returnFocusRef}
      onStarted={onStarted}
      onOutdated={onOutdated}
      onCancel={onCancel}
    />
  );
}
