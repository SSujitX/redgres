import { useEffect, useRef, type KeyboardEvent, type ReactNode } from "react";
import { displayText } from "../text/displayText";
import Icon from "./icons";

/** The strip has the names around the open one, not hundreds of buttons on both sides. */
const namesAround = 50;

/** Where names fade out at the edge of a strip, with a little room: `scroll-padding-inline` in data.css. */
export const namesFade = 36;

/**
 * Stands above what was opened from a list: the way back, and the others in that
 * list. Those are one Tab stop, and the arrow keys move between them.
 */
export default function ItemStrip({
  label,
  back,
  names,
  selected,
  onBack,
  onSelect,
  children,
}: {
  label: string;
  back: string;
  names: string[];
  selected: string;
  onBack: () => void;
  onSelect: (name: string) => void;
  children?: ReactNode;
}) {
  const namesRef = useRef<HTMLDivElement | null>(null);
  const from = Math.max(0, names.indexOf(selected) - namesAround);
  const near = names.slice(from, from + 2 * namesAround + 1);

  useEffect(() => {
    const strip = namesRef.current;
    const current = strip?.querySelector<HTMLElement>('[aria-current="true"]');
    if (strip && current) {
      const around = strip.getBoundingClientRect();
      const at = current.getBoundingClientRect();
      strip.scrollLeft += at.left - around.left - Math.max(namesFade, (around.width - at.width) / 2);
    }
  }, [selected, names.length]);

  function onKeyDown(event: KeyboardEvent) {
    const items = Array.from(namesRef.current?.querySelectorAll<HTMLElement>("button") ?? []);
    const at = items.indexOf(event.target as HTMLElement);
    const next = { ArrowLeft: at - 1, ArrowRight: at + 1, Home: 0, End: items.length - 1 }[event.key];
    if (at >= 0 && next !== undefined) {
      event.preventDefault();
      items[next]?.focus();
      items[next]?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    }
  }

  return (
    <nav className="strip" aria-label={label}>
      <button type="button" className="text-button quiet-button strip-back" onClick={onBack}>
        <Icon name="arrow-left" size={16} />
        {back}
      </button>
      <div
        ref={namesRef}
        className="strip-names"
        role={names.length > 1 ? "toolbar" : undefined}
        aria-label={names.length > 1 ? label : undefined}
        onKeyDown={onKeyDown}
      >
        {names.length > 1
          ? near.map((name) => (
              <button
                key={name}
                type="button"
                className="strip-name identifier"
                tabIndex={name === selected ? undefined : -1}
                aria-current={name === selected ? "true" : undefined}
                onClick={() => {
                  if (name !== selected) {
                    onSelect(name);
                  }
                }}
              >
                {displayText(name)}
              </button>
            ))
          : null}
      </div>
      {children}
    </nav>
  );
}
