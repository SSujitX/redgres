import type { ReactNode } from "react";

/** Keeps an option or a path in one piece: a word goes to the next line whole, if it fits there. */
function wholeWords(line: string): ReactNode[] {
  return line
    .split(/(\s+)/)
    .map((word, index) => (/[-/]/.test(word) ? <span key={index}>{word}</span> : word));
}

/** The lines of a command. The rest of a line that is too long stands a little to the right. */
export default function CommandText({ text, className }: { text: string; className?: string }) {
  return (
    <code className={className ? `command-text ${className}` : "command-text"}>
      {text.split("\n").map((line, index, lines) => (
        <span key={index}>
          {wholeWords(line)}
          {index < lines.length - 1 ? "\n" : null}
        </span>
      ))}
    </code>
  );
}
