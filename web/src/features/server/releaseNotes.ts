import type { NoteKind, NoteSpan, Release, ReleaseNotes } from "../../api/server";

/** The page has every release, each with a place of its own: #v1-4-0. */
export function changelogOf(version: string): string {
  return `https://redgres.com/changelog/#v${encodeURIComponent(version.replaceAll(".", "-"))}`;
}

export function releasePage(version: string): string {
  return `https://github.com/SSujitX/redgres/releases/tag/v${encodeURIComponent(version)}`;
}

/** The server lets no other link through. This page does not either. */
export function isOwnLink(link: string | undefined): link is string {
  return link !== undefined && /^https:\/\/(github\.com\/SSujitX\/redgres|redgres\.com)(?=[/?#]|$)/.test(link);
}

function numbers(version: string): number[] {
  return version.split(/[.+-]/, 3).map((part) => Number(part) || 0);
}

function compare(a: string, b: string): number {
  const [left, right] = [numbers(a), numbers(b)];
  return left[0] - right[0] || left[1] - right[1] || left[2] - right[2];
}

/** What an upgrade brings: every release after the installed one, the newest first. */
export function notesAhead({ notes, installed }: Release): ReleaseNotes[] {
  return notes.filter(({ version }) => compare(version, installed) > 0);
}

/** What came with the installed release, and with those that were left out before it. */
export function notesBehind({ notes, installed }: Release): ReleaseNotes[] {
  return notes.filter(({ version }) => compare(version, installed) <= 0);
}

export function itemsOf({ sections }: ReleaseNotes, kind: NoteKind): NoteSpan[][] {
  return sections.filter((section) => section.kind === kind).flatMap(({ items }) => items);
}

/** The versions whose notes cannot be shown here, so that nobody takes silence for "nothing to do". */
export function unreadable(release: Release, ahead: ReleaseNotes[]): string[] {
  const { latest = "" } = release;
  const none = ahead.filter(({ sections }) => sections.length === 0).map(({ version }) => version);
  return latest !== "" && !ahead.some(({ version }) => version === latest) ? [latest, ...none] : none;
}

/** The first sentence, for the window that only reminds. */
export function firstSentence(item: NoteSpan[]): NoteSpan[] {
  const kept: NoteSpan[] = [];
  for (const [index, span] of item.entries()) {
    const next = item[index + 1];
    const end = span.code ? -1 : span.text.search(/[.!?](?=\s+[^\s\p{Ll}]|\s*$)/u);
    const stops = end >= 0 && (end < span.text.trimEnd().length - 1 || !next || /^\s/.test(next.text) || /\s$/.test(span.text));
    if (stops) {
      return [...kept, { ...span, text: span.text.slice(0, end + 1) }];
    }
    kept.push(span);
  }
  return kept;
}
