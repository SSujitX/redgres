import { useId, useLayoutEffect, useRef, useState } from "react";
import type { NoteKind, NoteSpan, ReleaseNotes } from "../../api/server";
import { formatDay } from "../../text/auditText";
import { displayText } from "../../text/displayText";
import { changelogOf, isOwnLink, itemsOf, releasePage } from "./releaseNotes";

const kinds: Partial<Record<NoteKind, string>> = {
  added: "Added",
  changed: "Changed",
  fixed: "Fixed",
  security: "Security",
  removed: "Removed",
};

/** At least so many changes show before the rest is asked for, and one of every kind. */
const shownItems = 3;

type Section = { kind: NoteKind; items: NoteSpan[][] };

/** The start of every kind, in turns, so that a long "Added" does not hide what was fixed. */
function startOf(sections: Section[]): Section[] {
  const counts = sections.map(() => 1);
  let shown = sections.length;
  for (let more = true; more && shown < shownItems; ) {
    more = false;
    sections.forEach(({ items }, index) => {
      if (shown < shownItems && counts[index] < items.length) {
        counts[index] += 1;
        shown += 1;
        more = true;
      }
    });
  }
  return sections.map(({ kind, items }, index) => ({ kind, items: items.slice(0, counts[index]) }));
}

export function OutsideLink({ href, children }: { href: string; children: string }) {
  return (
    <a href={href} className="doc-link" target="_blank" rel="noreferrer">
      {children}
    </a>
  );
}

/** Text of a release: bold, code and links of its own, and never markup from outside. */
export function NoteText({ spans }: { spans: NoteSpan[] }) {
  return spans.map((span, index) => {
    const text = displayText(span.text);
    const inner = span.code ? <code>{text}</code> : span.bold ? <b>{text}</b> : text;
    return isOwnLink(span.link) ? (
      <a key={index} href={span.link} target="_blank" rel="noreferrer">
        {inner}
      </a>
    ) : (
      <span key={index}>{inner}</span>
    );
  });
}

export function NoteList({ items }: { items: NoteSpan[][] }) {
  return (
    <ul className="release-items">
      {items.map((item, index) => (
        <li key={index}>
          <NoteText spans={item} />
        </li>
      ))}
    </ul>
  );
}

function VersionHead({ version, at }: { version: string; at?: string }) {
  return (
    <h4 className="release-version">
      {displayText(version)} {at ? <small>{formatDay(displayText(at))}</small> : null}
    </h4>
  );
}

/** What the owner has to know or do, all of it, under its version when there are several. */
export function UpgradeNotes({ releases, several }: { releases: ReleaseNotes[]; several: boolean }) {
  return releases.map((release) => {
    const items = itemsOf(release, "upgrade");
    return items.length === 0 ? null : (
      <div key={release.version}>
        {several ? <VersionHead version={release.version} /> : null}
        <NoteList items={items} />
      </div>
    );
  });
}

/** What was added, changed and fixed: the start of the newest release, and everything when asked. */
export function Changes({ releases }: { releases: ReleaseNotes[] }) {
  const [all, setAll] = useState(false);
  const id = useId();
  const box = useRef<HTMLDivElement>(null);
  const folded = useRef(false);
  const several = releases.length > 1;
  const Kind = several ? "h5" : "h4";
  const listed = releases.map((release, index) => {
    const sections = release.sections.filter(({ kind, items }) => kinds[kind] && items.length > 0);
    return { release, sections, short: index === 0 ? startOf(sections) : [] };
  });
  const count = (what: { items: unknown[] }[]) => what.reduce((sum, { items }) => sum + items.length, 0);
  const total = listed.reduce((sum, { sections }) => sum + count(sections), 0);
  const long = total > listed.reduce((sum, { short }) => sum + count(short), 0);

  // Folded from far below, the text would be gone from view, and its button with it.
  useLayoutEffect(() => {
    if (folded.current && box.current && box.current.getBoundingClientRect().top < 0) {
      box.current.scrollIntoView?.({ block: "start" });
    }
    folded.current = false;
  }, [all]);

  return (
    <div ref={box} className="release-changes">
      <div id={id}>
        {listed.map(({ release, sections, short }, index) => (
          <div key={release.version} className="release-one">
            {several ? <VersionHead version={release.version} at={release.at} /> : null}
            {/* That of the newest stands at the top already. */}
            {index > 0 && release.summary.length > 0 ? (
              <p>
                <NoteText spans={release.summary} />
              </p>
            ) : null}
            {(all ? sections : short).map(({ kind, items }, at) => (
              <div key={at}>
                <Kind className="release-kind">{kinds[kind]}</Kind>
                <NoteList items={items} />
              </div>
            ))}
          </div>
        ))}
      </div>
      {long ? (
        <p className={all ? "care-more care-more-open" : "care-more"}>
          <button
            type="button"
            className="link-button"
            aria-expanded={all}
            aria-controls={id}
            onClick={() => {
              folded.current = all;
              setAll(!all);
            }}
          >
            {all ? "Show fewer" : `Show all ${total} changes`}
          </button>
        </p>
      ) : null}
    </div>
  );
}

/** Where the rest stands. */
/** linked: the text above leads to this version on GitHub already. */
export function MoreAbout({ version, cut, linked = false }: { version: string; cut: boolean; linked?: boolean }) {
  return (
    <p className="care-note">
      {cut ? "There is more than this page shows. " : ""}
      <OutsideLink href={changelogOf(version)}>Changelog</OutsideLink>
      {linked ? null : (
        <>
          <span aria-hidden="true"> · </span>
          <OutsideLink href={releasePage(version)}>{`${displayText(version)} on GitHub`}</OutsideLink>
        </>
      )}
    </p>
  );
}
