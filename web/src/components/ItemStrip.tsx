import { useEffect, useRef, type ReactNode } from "react";
import { displayText } from "../text/displayText";
import Icon from "./icons";

/** Stands above what was opened from a list: the way back, and the others in that list. */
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

  useEffect(() => {
    const strip = namesRef.current;
    const current = strip?.querySelector<HTMLElement>('[aria-current="true"]');
    if (strip && current) {
      const around = strip.getBoundingClientRect();
      const at = current.getBoundingClientRect();
      strip.scrollLeft += at.left - around.left - (around.width - at.width) / 2;
    }
  }, [selected, names.length]);

  return (
    <nav className="strip" aria-label={label}>
      <button type="button" className="text-button quiet-button strip-back" onClick={onBack}>
        <Icon name="arrow-left" size={16} />
        {back}
      </button>
      <div ref={namesRef} className="strip-names">
        {names.length > 1
          ? names.map((name) => (
              <button
                key={name}
                type="button"
                className="strip-name identifier"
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
