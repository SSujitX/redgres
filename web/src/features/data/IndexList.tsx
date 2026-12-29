import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { formatCount } from "../../text/formatCount";
import { indexLengths } from "./indexLengths";

export type IndexItem = {
  key: string;
  /** What a screen reader says, and what the filter searches. */
  name: string;
  content: ReactNode;
  /** Null when nobody has counted. */
  count: string | null;
  /** How much room it takes, where that is known. */
  size?: string | null;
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
  of,
  about,
  items,
  regionRef,
  onSelect,
}: {
  title: string;
  /** What it belongs to, such as the database. */
  of: string;
  about?: ReactNode;
  items: IndexItem[] | null;
  regionRef?: RefObject<HTMLElement | null>;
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

  const place = `${title} ${of}`;
  useEffect(() => {
    if (items) {
      indexLengths.set(place, Math.min(items.length, collapsedLength));
    }
  }, [items, place]);

  const wanted = filter.trim().toLowerCase();
  const found = (items ?? []).filter((item) => item.name.toLowerCase().includes(wanted));
  const shown =
    whole || wanted !== "" ? found : found.filter((item, index) => index < collapsedLength || item.current === true);
  const hidden = found.length - shown.length;
  const sized = shown.some((item) => item.size);

  return (
    <section ref={regionRef} className="data-index" aria-label={title} tabIndex={-1}>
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
            autoCorrect="off"
            value={filter}
            onChange={(event) => setFilter(event.target.value)}
          />
        ) : null}
      </header>
      {items === null ? (
        <div className="data-index-list data-index-loading" aria-hidden="true">
          {Array.from({ length: Math.max(1, indexLengths.get(place) ?? 4) }, (_, index) => (
            <div key={index} className="data-index-item">
              <span className="loading-line" />
            </div>
          ))}
        </div>
      ) : shown.length > 0 ? (
        <ul ref={listRef} className="data-index-list" data-sizes={sized || undefined}>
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
                <span className="metric" aria-hidden={item.count === null || undefined}>
                  {item.count ?? "–"}
                </span>
                {sized ? (
                  <>
                    {" "}
                    <span className="metric data-index-size" aria-hidden={!item.size || undefined}>
                      {item.size || "–"}
                    </span>
                  </>
                ) : null}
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
