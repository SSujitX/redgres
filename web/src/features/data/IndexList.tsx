import { useEffect, useRef, useState, type ReactNode } from "react";
import { formatCount } from "../../text/formatCount";

export type IndexItem = {
  key: string;
  /** What a screen reader says, and what the filter searches. */
  name: string;
  content: ReactNode;
  count: string;
  current?: boolean;
  /** Cannot be opened. */
  fixed?: boolean;
};

const collapsedLength = 60;
const filterFrom = 13;

/**
 * Names in ruled columns, read downwards like the index of a book, each with its
 * number at the right edge. A long index starts short and can be filtered.
 */
export default function IndexList({
  title,
  about,
  items,
  onSelect,
}: {
  title: string;
  about?: ReactNode;
  items: IndexItem[] | null;
  onSelect: (key: string) => void;
}) {
  const [filter, setFilter] = useState("");
  const [whole, setWhole] = useState(false);
  const listRef = useRef<HTMLUListElement | null>(null);
  const focusAfter = useRef(false);

  useEffect(() => {
    if (focusAfter.current) {
      focusAfter.current = false;
      listRef.current?.querySelectorAll<HTMLElement>("button")[collapsedLength]?.focus();
    }
  }, [whole]);

  const wanted = filter.trim().toLowerCase();
  const found = (items ?? []).filter((item) => item.name.toLowerCase().includes(wanted));
  const shown =
    whole || wanted !== "" ? found : found.filter((item, index) => index < collapsedLength || item.current === true);
  const hidden = found.length - shown.length;

  return (
    <section className="data-index" aria-label={title}>
      <header className="data-index-head">
        <h3>{title}</h3>
        {items && items.length > 0 ? (
          <p className="muted-copy">
            {wanted === "" ? "" : `${formatCount(found.length)} of `}
            {formatCount(items.length)}
            {about ? <> · {about}</> : null}
          </p>
        ) : null}
        {items && items.length >= filterFrom ? (
          <input
            type="search"
            className="data-index-filter"
            aria-label={`Filter ${title.toLowerCase()}`}
            placeholder="Filter"
            autoComplete="off"
            spellCheck={false}
            value={filter}
            onChange={(event) => setFilter(event.target.value)}
          />
        ) : null}
      </header>
      {items === null ? (
        <div className="data-index-list data-index-loading" aria-hidden="true">
          {Array.from({ length: 8 }, (_, index) => (
            <span key={index} className="loading-line" />
          ))}
        </div>
      ) : shown.length > 0 ? (
        <ul ref={listRef} className="data-index-list">
          {shown.map((item) => (
            <li key={item.key}>
              <button
                type="button"
                className="data-index-item"
                aria-current={item.current ? "true" : undefined}
                data-key={item.key}
                disabled={item.fixed}
                onClick={() => onSelect(item.key)}
              >
                <span className="identifier">{item.content}</span>{" "}
                <span className="metric">{item.count}</span>
              </button>
            </li>
          ))}
        </ul>
      ) : wanted !== "" ? (
        <p className="muted-copy">Nothing here has “{filter.trim()}” in its name.</p>
      ) : null}
      {hidden > 0 ? (
        <button
          type="button"
          className="text-button quiet-button data-index-more"
          onClick={() => {
            focusAfter.current = true;
            setWhole(true);
          }}
        >
          Show {hidden} more
        </button>
      ) : null}
    </section>
  );
}
