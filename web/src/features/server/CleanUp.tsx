import { useId, useState } from "react";
import type { CarePart, CareState } from "../../api/server";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import { partOrder, parts } from "./careText";
import type { Ask } from "./UpdatesPage";
import { listOf, plainSize } from "./words";

type Unused = CareState["clean"][number];

/** What can go: each part with its size and what it is. A part with nothing in it cannot be chosen. */
export default function CleanUp({ state, busy, onAsk }: { state: CareState; busy: boolean; onAsk: Ask }) {
  const found = partOrder.flatMap((part) => state.clean.find((item) => item.part === part) ?? []);
  const [left, setLeft] = useState<CarePart[]>([]);
  const chosen = found.filter((item) => item.count > 0 && !left.includes(item.part));
  const bytes = chosen.reduce((sum, item) => sum + item.bytes, 0);
  const empty = found.every((item) => item.count === 0);
  const name = bytes > 0 ? `Clean up ${plainSize(bytes)}` : "Clean up";

  function toggle(part: CarePart, take: boolean) {
    setLeft((now) => (take ? now.filter((one) => one !== part) : [...now, part]));
  }

  return (
    <section className="care-section" aria-labelledby="care-clean">
      <div className="care-head">
        <h2 id="care-clean" tabIndex={-1}>
          Clean-up
        </h2>
        {empty ? null : (
          <button
            type="button"
            className="text-button"
            disabled={busy || chosen.length === 0}
            onClick={(event) =>
              onAsk(
                {
                  title: `${name}?`,
                  intro: `${sentence(listOf(chosen.map(({ part }) => parts[part].name.toLowerCase())))} are removed. Nothing goes down, and your databases, backups, logs and settings are not touched.`,
                  confirm: name,
                  request: { action: "clean", plan: state.plan, parts: chosen.map(({ part }) => part) },
                },
                event.currentTarget,
              )
            }
          >
            {name}
          </button>
        )}
      </div>
      {empty ? (
        <p className="care-state">There is nothing to remove.</p>
      ) : (
        <ul className="care-rows">
          {found.map((item) => (
            <PartRow
              key={item.part}
              item={item}
              chosen={chosen.includes(item)}
              busy={busy}
              onToggle={(take) => toggle(item.part, take)}
            />
          ))}
        </ul>
      )}
      <p className="care-note">Databases, backups, logs and settings are never part of a clean-up.</p>
    </section>
  );
}

function sentence(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1);
}

type PartRowProps = {
  item: Unused;
  /** What it was before the server changed, or empty. */
  was?: string;
  /** Why it has to wait. It then cannot be chosen, and its size does not help. */
  wait?: string;
  chosen: boolean;
  busy: boolean;
  onToggle: (take: boolean) => void;
};

export function PartRow({ item, was = "", wait = "", chosen, busy, onToggle }: PartRowProps) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const { name, about, one, many } = parts[item.part];
  const nothing = item.count === 0;
  return (
    <li className={nothing || wait ? "care-part care-part-empty" : "care-part"}>
      <input
        id={id}
        type="checkbox"
        checked={chosen}
        disabled={nothing || wait !== "" || busy}
        aria-describedby={`${id}-about`}
        onChange={(event) => onToggle(event.target.checked)}
      />
      <div>
        <label htmlFor={id}>{name}</label>
        <p id={`${id}-about`}>
          {wait || about}
        </p>
        {item.items.length > 0 ? (
          <button type="button" className="link-button" aria-expanded={open} onClick={() => setOpen((now) => !now)}>
            {open ? "Hide" : "Show"} {countOf(item.count, one, many)}
          </button>
        ) : null}
        {open ? (
          <ul className="care-items">
            {item.items.map((entry, index) => (
              <li key={index} className="identifier">
                {displayText(entry)}
              </li>
            ))}
            {item.count > item.items.length ? <li>and {item.count - item.items.length} more</li> : null}
          </ul>
        ) : null}
      </div>
      <span className="care-size">
        {/* Some of the files are in use, and those copies stay. */}
        {item.part === "memory" && !wait ? <small>up to </small> : null}
        {wait ? "" : nothing ? "Nothing" : plainSize(item.bytes)}
        {was ? <small className="care-was"> {was}</small> : null}
      </span>
    </li>
  );
}
