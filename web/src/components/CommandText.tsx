import type { ReactNode } from "react";

/** Keeps an option or a path in one piece: a word goes to the next line whole, if it fits there. */
function wholeWords(line: string, indented: boolean): ReactNode[] {
  return line
    .split(/(\s+)/)
    .map((word, index) => (/[-/]/.test(word) || (indented && index === 0) ? <span key={index}>{word}</span> : word));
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
