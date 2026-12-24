import { Fragment, type ReactNode } from "react";
import { splitAfter } from "../text/splitAfter";

/** A line has room for so many signs also on a small phone, after the spaces of an indented line. */
const fitsAnyLine = 24;

/**
 * Where a word that is longer than the line goes on: after a slash, an equals sign, a bar and the like. Not between a
 * path and its first slash, not inside `://`, and not where only closing signs would be left.
 */
const joints = /(?:[\w.*})]\/(?!\/)|[@?&:](?![/:-])|[=|,;(])(?!["')\]},;]*$)/g;

/** Only a name that is itself longer than the line breaks, and then after `_` or `.`. */
function longName(name: string): ReactNode {
  return name.length <= fitsAnyLine
    ? name
    : splitAfter(name, /[_.](?![_.])/g).map((part, index) => (
        <Fragment key={index}>
          {index > 0 ? <wbr /> : null}
          {part}
        </Fragment>
      ));
}

function wholeNames(word: string): ReactNode {
  return word.length <= fitsAnyLine ? word : splitAfter(word, joints).map((name, index) => <span key={index}>{longName(name)}</span>);
}

/**
 * Keeps an option, a path or a quoted name in one piece: a word goes to the next line whole, if it fits there. One that
 * is longer than a line goes on after one of its joints, so that no name in it is cut and two of them can be compared. A
 * call of PowerShell has no spaces, so it may also break before its first argument and after the name of a class. The
 * sign that the command goes on in the next line stays with the word before it, and so does a quote that stands alone.
 */
function wholeWords(line: string, indented: boolean): ReactNode[] {
  return line
    .replace(/\((?=")|\]::/g, "$&\0")
    .split(/(\s+(?![\\`]$|["'](?:\s|$))|\0)/)
    .map((word, index) => (
      <Fragment key={index}>
        {word === "\0" ? (
          <wbr />
        ) : word.trim() !== "" && (/[^\w.]/.test(word) || (indented && index === 0)) ? (
          <span>{wholeNames(word)}</span>
        ) : (
          word
        )}
      </Fragment>
    ));
}

/**
 * The lines of a command or of settings. The rest of a line that is too long stands a little to the right of its start.
 * The spaces before a line are kept for copying, and drawn as an edge, so that a long word after them does not leave an
 * empty line.
 */
export default function CommandText({ text, className }: { text: string; className?: string }) {
  return (
    <code className={className ? `command-text ${className}` : "command-text"}>
      {text.split("\n").map((line, index, lines) => {
        const words = line.trimStart();
        const spaces = line.length - words.length;
        return (
          <span key={index} style={spaces > 0 ? { paddingLeft: `${spaces + 2}ch` } : undefined}>
            {spaces > 0 ? <i>{line.slice(0, spaces)}</i> : null}
            {wholeWords(words, spaces > 0)}
            {index < lines.length - 1 ? "\n" : null}
          </span>
        );
      })}
    </code>
  );
}
