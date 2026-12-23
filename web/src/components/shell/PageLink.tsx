import type { MouseEvent as ReactMouseEvent, ReactNode } from "react";
import type { SectionId } from "../../nav";
import { pagePath, type PageId } from "../../route";

/** A click that asks for a new tab or window belongs to the browser. */
function opensElsewhere(event: ReactMouseEvent): boolean {
  return event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey;
}

/** A page is a link, so it can also be opened in a new tab. */
export default function PageLink({
  id,
  className,
  label,
  current = false,
  onSelect,
  children,
}: {
  id: PageId;
  className: string;
  label?: string;
  current?: boolean;
  onSelect: (id: SectionId) => void;
  children: ReactNode;
}) {
  return (
    <a
      href={pagePath(id)}
      className={className}
      draggable={false}
      aria-label={label}
      title={label}
      aria-current={current ? "page" : undefined}
      onClick={(event) => {
        if (!opensElsewhere(event)) {
          event.preventDefault();
          onSelect(id);
        }
      }}
    >
      {children}
    </a>
  );
}
