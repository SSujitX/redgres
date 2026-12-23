import { useEffect, useRef, useState, type ReactNode } from "react";
import CopyButton from "../../components/CopyButton";
import { copyText } from "../../text/copyText";
import type { CommandEffect, ServerCommand } from "./commands";
import { commandPlace } from "./places";

const copiedFor = 2500;

export const effectText: Record<CommandEffect, string> = {
  changes: "Makes a change.",
  stops: "Causes an interruption.",
};

type CommandLineProps = {
  command: ServerCommand;
  onTry?: (text: string) => void;
  /** In the list of all commands a title is a heading, so that a screen reader can go through them. */
  asHeading?: boolean;
};

/** One server command: what it is for, what it does to the server, and then the command itself. */
export default function CommandLine({ command, onTry, asHeading = false }: CommandLineProps) {
  const Title = asHeading ? "h3" : "p";
  return (
    <div className="doc-command" id={asHeading ? commandPlace(command.id) : undefined} tabIndex={asHeading ? -1 : undefined}>
      <Title className="doc-command-title">{command.title}</Title>
      {command.effect || command.note ? (
        <p className="doc-command-note">
          {command.effect ? (
            <>
              <strong className={`doc-effect doc-effect-${command.effect}`}>{effectText[command.effect]}</strong>{" "}
            </>
          ) : null}
          {command.note}
        </p>
      ) : null}
      <CopyBlock text={command.text} name={command.title} onTry={onTry} />
    </div>
  );
}

/** Longer words may break, because they do not fit on a line of a phone. */
const longestWhole = 30;

/** Keeps an option such as --no-pager in one piece. */
function wholeWords(line: string): ReactNode[] {
  return line
    .split(/(\s+)/)
    .map((word, index) =>
      word.includes("-") && word.length <= longestWhole ? <span key={index}>{word}</span> : word,
    );
}

type CopyBlockProps = {
  text: string;
  /** What it is, for the names of the buttons. */
  name: string;
  /** What is copied, when it is not what is shown: a key stays short on the page. `action` then says so. */
  secret?: { text: string; action: string; onCopied: () => void };
  onTry?: (text: string) => void;
};

/** Lines to copy whole. A line that is too long goes on below, a little to the right. */
export function CopyBlock({ text, name, secret, onTry }: CopyBlockProps) {
  const [result, setResult] = useState<"copied" | "failed" | null>(null);
  const timer = useRef(0);

  useEffect(() => () => window.clearTimeout(timer.current), []);

  async function copy() {
    const ok = await copyText(secret?.text ?? text);
    window.clearTimeout(timer.current);
    setResult(ok ? "copied" : "failed");
    if (ok) {
      secret?.onCopied();
      timer.current = window.setTimeout(() => setResult(null), copiedFor);
    }
  }

  return (
    <div className="doc-copy-block">
      <code className="command-line">
        {text.split("\n").map((line, index, lines) => (
          <span key={index}>
            {wholeWords(line)}
            {index < lines.length - 1 ? "\n" : null}
          </span>
        ))}
      </code>
      <div className="doc-copy-actions">
        <CopyButton
          label={`${secret?.action ?? "Copy"}: ${name}`}
          action={secret?.action}
          copied={result === "copied"}
          onClick={() => void copy()}
        />
        {onTry ? (
          <button
            type="button"
            className="text-button"
            aria-label={`Put into terminal: ${name}`}
            onClick={() => onTry(text)}
          >
            Put into terminal
          </button>
        ) : null}
      </div>
      <p className={result === "failed" ? "doc-copy-status" : "visually-hidden"} role="status">
        {result === "failed"
          ? `The browser did not allow copying. ${secret ? "Copy the text, and put the whole key into it yourself." : "Select the text and copy it."}`
          : result === "copied"
            ? "Copied"
            : ""}
      </p>
    </div>
  );
}
