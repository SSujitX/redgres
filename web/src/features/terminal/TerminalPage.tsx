import { useEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { loadMessage } from "../../api/client";
import { fetchTerminal, errorMessage, type TerminalInfo } from "../../api/terminal";
import Dialog from "../../components/Dialog";
import Icon from "../../components/icons";
import { displayText } from "../../text/displayText";
import CommandPanel from "./CommandPanel";
import KeyRow from "./KeyRow";
import TerminalGate from "./TerminalGate";
import { terminalSession, useTerminal, type TerminalState } from "./session";
import { clock } from "./time";

type TerminalPageProps = {
  csrf: string;
  username: string;
  onOpenDomain: () => void;
};

const missing = "it is not known whether the terminal can be opened";
/** A shell ends after 24 hours. The page says so this long before. */
const warnBefore = 15 * 60_000;

/** A root shell on this server. While it is open it has the whole page. */
export default function TerminalPage({ csrf, username, onOpenDomain }: TerminalPageProps) {
  const shell = useTerminal();
  return shell.phase === "closed" ? (
    <ClosedTerminal csrf={csrf} username={username} shell={shell} onOpenDomain={onOpenDomain} />
  ) : (
    <OpenTerminal csrf={csrf} shell={shell} />
  );
}

function ClosedTerminal({ csrf, username, shell, onOpenDomain }: TerminalPageProps & { shell: TerminalState }) {
  const [info, setInfo] = useState<TerminalInfo | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const request = useRef<AbortController | null>(null);

  async function load() {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setLoading(true);
    try {
      const result = await fetchTerminal(controller.signal);
      if (controller.signal.aborted) {
        return;
      }
      const known = result.status === 200 ? result.body.terminal : undefined;
      setInfo(known ?? null);
      setError(known ? "" : loadMessage(result, missing));
    } catch {
      if (!controller.signal.aborted) {
        setInfo(null);
        setError(loadMessage(null, missing));
      }
    }
    if (!controller.signal.aborted) {
      setLoading(false);
    }
  }

  useEffect(() => {
    void load();
    return () => request.current?.abort();
  }, []);

  return (
    <article className="terminal-page">
      <header className="page-header">
        <h1>Terminal</h1>
        <p>A root shell on this server, for everything you would otherwise do over SSH.</p>
      </header>
      <TerminalGate
        csrf={csrf}
        username={username}
        info={info}
        error={error}
        loading={loading}
        shell={shell}
        onReload={() => void load()}
        onOpenDomain={onOpenDomain}
      />
    </article>
  );
}

const phaseText: Record<Exclude<TerminalState["phase"], "closed">, { text: string; short?: string; mark: string }> = {
  connecting: { text: "Connecting", mark: "not-connected" },
  open: { text: "Connected", mark: "status-ok" },
  lost: { text: "Connection lost, trying again", short: "Reconnecting", mark: "terminal-lost" },
  ended: { text: "Ended", mark: "not-connected" },
};

function endText({ reason, code }: TerminalState): string {
  if (reason === "limit") {
    return "The shell ended after 24 hours.";
  }
  if (reason === "exit" && code !== 0) {
    return `The shell ended with code ${code}.`;
  }
  return "The shell ended.";
}

function OpenTerminal({ csrf, shell }: { csrf: string; shell: TerminalState }) {
  const holder = useRef<HTMLDivElement>(null);
  const page = useRef<HTMLElement>(null);
  const commandsButton = useRef<HTMLButtonElement>(null);
  const endButton = useRef<HTMLButtonElement>(null);
  const [commandsOpen, setCommandsOpen] = useState(false);
  const [aloud, setAloud] = useState(false);
  const [asking, setAsking] = useState(false);
  const [ending, setEnding] = useState(false);
  const [endError, setEndError] = useState("");
  const endsSoon = useEndsSoon(shell.endsAt);
  const { phase, waiting } = shell;

  useEffect(() => {
    if (!holder.current) {
      return;
    }
    const hide = terminalSession.show(holder.current, () => commandsButton.current?.focus());
    terminalSession.focus();
    return hide;
  }, []);

  useEffect(() => terminalSession.readAloud(aloud), [aloud]);

  useRoomAboveKeyboard(page);
  useTabGuard(holder);

  async function end() {
    if (ending) {
      return;
    }
    setEnding(true);
    setEndError("");
    const result = await terminalSession.end(csrf).catch(() => null);
    setEnding(false);
    if (result?.status === 200) {
      setAsking(false);
    } else {
      setAsking(true);
      setEndError(errorMessage(result?.body ?? {}, "The shell could not be ended."));
    }
  }

  /** A shell that waits at its prompt has nothing to lose. */
  async function askToEnd() {
    if (await terminalSession.isBusy()) {
      setEndError("");
      setAsking(true);
    } else {
      await end();
    }
  }

  const state = phaseText[phase === "closed" ? "ended" : phase];
  /** The list may cover the terminal, which takes the keys only once it is in view again. */
  function closeCommands() {
    flushSync(() => setCommandsOpen(false));
    terminalSession.focus();
  }

  const name = `${displayText(shell.user)}@${displayText(shell.host)}`;

  return (
    <article ref={page} className="terminal-page terminal-page-open">
      <h1 className="visually-hidden">Terminal</h1>
      <section className={`terminal-frame terminal-frame-${phase}`} aria-label={name}>
        <div className="terminal-bar">
          <p className="terminal-name identifier" title={name}>
            {name}
          </p>
          <p className={`terminal-state ${state.mark}`} role="status" title={state.text}>
            <span className={state.short ? "terminal-state-long" : undefined}>{state.text}</span>
            {state.short ? <span className="terminal-state-short">{state.short}</span> : null}
          </p>
          <button type="button" className="terminal-aloud text-button" aria-pressed={aloud} onClick={() => setAloud(!aloud)}>
            Read the output aloud
          </button>
          {/* The mouse leaves the keyboard with the terminal. */}
          <div className="terminal-tools" onMouseDown={(event) => event.preventDefault()}>
            <button
              ref={commandsButton}
              type="button"
              className="text-button terminal-commands-button"
              aria-expanded={commandsOpen}
              onClick={() => {
                if (commandsOpen) {
                  closeCommands();
                } else {
                  setCommandsOpen(true);
                }
              }}
            >
              <Icon name="list" />
              <span>Commands</span>
            </button>
            <button
              type="button"
              className="icon-button"
              aria-label="Smaller text"
              title="Smaller text"
              disabled={!terminalSession.canChangeTextSize(-1)}
              onClick={() => terminalSession.changeTextSize(-1)}
            >
              <span className="terminal-size terminal-size-small" aria-hidden="true">
                A
              </span>
            </button>
            <button
              type="button"
              className="icon-button"
              aria-label="Larger text"
              title="Larger text"
              disabled={!terminalSession.canChangeTextSize(1)}
              onClick={() => terminalSession.changeTextSize(1)}
            >
              <span className="terminal-size" aria-hidden="true">
                A
              </span>
            </button>
            {phase === "ended" ? (
              <button type="button" className="primary-button" onClick={() => terminalSession.startOver()}>
                New shell
              </button>
            ) : (
              <button
                ref={endButton}
                type="button"
                className="text-button"
                aria-disabled={ending || undefined}
                onClick={() => void askToEnd()}
              >
                End
              </button>
            )}
          </div>
        </div>

        {phase === "ended" ? <p className="terminal-line">{endText(shell)}</p> : null}
        {phase === "open" && endsSoon ? (
          <p className="terminal-line" role="status">
            This shell ends at {clock(shell.endsAt)}, 24 hours after it was opened.
          </p>
        ) : null}
        {phase === "open" && waiting?.for === "command" ? (
          <div className="terminal-line" role="alert">
            <p>
              A program is running, so this was not inserted: <code>{waiting.text}</code>
            </p>
            <div className="form-actions">
              <button type="button" className="text-button" onClick={() => terminalSession.answer(false)}>
                Discard
              </button>
              <button type="button" className="text-button" onClick={() => terminalSession.answer(true)}>
                Insert anyway
              </button>
            </div>
          </div>
        ) : null}

        <div className={commandsOpen ? "terminal-body terminal-body-shared" : "terminal-body"}>
          <div ref={holder} className="terminal-view" onClick={() => terminalSession.focus()} />
          {commandsOpen ? (
            <CommandPanel
              disabled={phase !== "open"}
              onClose={closeCommands}
              onChoose={(text, close) => {
                if (close) {
                  closeCommands();
                }
                terminalSession.put(text);
                terminalSession.focus();
              }}
            />
          ) : null}
        </div>
        <KeyRow ctrl={shell.ctrl} disabled={phase !== "open"} />
      </section>

      {asking ? (
        <Dialog
          title="End the shell?"
          intro="A command is running in it. Ending the shell stops the command."
          confirmLabel="End shell"
          cancelLabel="Keep it"
          danger
          submitting={ending}
          error={endError}
          returnFocusRef={endButton}
          onCancel={() => setAsking(false)}
          onConfirm={() => void end()}
        />
      ) : null}
      {waiting?.for === "answer" ? <PasteQuestion text={waiting.text} /> : null}
    </article>
  );
}

function PasteQuestion({ text }: { text: string }) {
  const lines = text.replace(/\r\n?|\n$/g, "\n").trimEnd().split("\n");
  return (
    <Dialog
      title={lines.length === 1 ? "Paste and run it?" : `Paste ${lines.length} lines?`}
      intro={
        lines.length === 1
          ? "The text ends with a new line, so it runs at once."
          : "The program in the terminal runs each line as soon as it arrives."
      }
      confirmLabel="Paste"
      submitting={false}
      onCancel={() => terminalSession.answer(false)}
      onConfirm={() => terminalSession.answer(true)}
    >
      <pre className="terminal-paste" tabIndex={0}>
        {lines.slice(0, 200).join("\n")}
        {lines.length > 200 ? `\n… ${lines.length - 200} more lines` : ""}
      </pre>
    </Dialog>
  );
}

function useEndsSoon(endsAt: string): boolean {
  const [soon, setSoon] = useState(false);
  useEffect(() => {
    const wait = Date.parse(endsAt) - warnBefore - Date.now();
    setSoon(wait <= 0);
    if (!(wait > 0)) {
      return;
    }
    const timer = window.setTimeout(() => setSoon(true), wait);
    return () => window.clearTimeout(timer);
  }, [endsAt]);
  return soon;
}

/** The keyboard of a phone covers the page. The terminal ends above it, where the prompt is. */
function useRoomAboveKeyboard(page: React.RefObject<HTMLElement | null>) {
  useEffect(() => {
    const view = window.visualViewport;
    if (!view) {
      return;
    }
    function measure() {
      const covered = view !== null && view.scale === 1 && window.innerHeight - view.height > 120;
      page.current?.style.setProperty("--window-height", covered ? `${Math.floor(view.height)}px` : "100dvh");
      if (covered) {
        window.scrollTo(0, 0);
      }
    }
    measure();
    view.addEventListener("resize", measure);
    return () => view.removeEventListener("resize", measure);
  }, [page]);
}

/**
 * Ctrl+W deletes a word in a shell and closes the tab in a browser, and no page can change that.
 * The browser asks first while the keys go to the terminal.
 */
function useTabGuard(holder: React.RefObject<HTMLElement | null>) {
  useEffect(() => {
    function onBeforeUnload(event: BeforeUnloadEvent) {
      if (holder.current?.contains(document.activeElement) && terminalSession.snapshot().phase === "open") {
        event.preventDefault();
      }
    }
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => window.removeEventListener("beforeunload", onBeforeUnload);
  }, [holder]);
}
