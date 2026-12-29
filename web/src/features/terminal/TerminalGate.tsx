import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from "react";
import { errorMessage, type RunningShell, type TerminalInfo } from "../../api/terminal";
import CopyCommand from "../../components/CopyCommand";
import Icon from "../../components/icons";
import { tunnelAddress, tunnelCommand } from "../../connection";
import { displayText } from "../../text/displayText";
import LockoutText from "../auth/LockoutText";
import { useLockout } from "../auth/useLockout";
import { turnTerminalOn } from "./commands";
import { terminalSession, type Reason, type TerminalState } from "./session";
import { clock } from "./time";

const startHelper = "sudo systemctl enable --now redgres-terminal.socket";

type TerminalGateProps = {
  csrf: string;
  username: string;
  info: TerminalInfo | null;
  error: string;
  loading: boolean;
  shell: TerminalState;
  onReload: () => void;
  onOpenDomain: () => void;
};

/** What stands in the frame of the terminal until a shell does. */
export default function TerminalGate({ csrf, username, info, error, loading, shell, onReload, onOpenDomain }: TerminalGateProps) {
  const ready = info?.state === "ready";
  const name = ready ? `${displayText(info.user ?? "root")}@${displayText(info.host ?? "")}` : "";
  return (
    <section className="terminal-frame terminal-frame-closed" aria-label="Terminal" aria-busy={loading}>
      <div className="terminal-bar">
        {info === null && !error ? (
          <span className="loading-line terminal-bar-loading" />
        ) : (
          <>
            {name ? <p className="terminal-name identifier">{name}</p> : null}
            <p className="terminal-state not-connected">{info?.state === "off" ? "Off" : "Not connected"}</p>
          </>
        )}
      </div>
      <div className="terminal-gate">
        {info === null ? (
          error ? (
            <>
              <p className="form-warning" role="alert">
                {error}
              </p>
              <CheckAgain loading={loading} onReload={onReload} />
            </>
          ) : (
            <div className="terminal-gate-loading" role="status">
              <span className="visually-hidden">Checking the terminal.</span>
              <span className="loading-line" />
              <span className="loading-line" />
              <span className="loading-line" />
            </div>
          )
        ) : info.state === "ready" ? (
          <PasswordForm csrf={csrf} username={username} info={info} name={name} shell={shell} onReload={onReload} />
        ) : info.state === "off" ? (
          <>
            <h2>Turn it on from the server</h2>
            <p>
              Run this command there once and type your Redgres password. From then on the same password opens a root
              shell here, so whoever knows it has the whole server.
            </p>
            <CopyCommand text={turnTerminalOn} label="Copy the command that turns the terminal on" />
            <CheckAgain loading={loading} onReload={onReload} />
          </>
        ) : info.state === "insecure" ? (
          <>
            <h2>This connection is not encrypted</h2>
            <p>
              A password typed here could be read on its way to the server. Connect a domain, and the console gets an
              HTTPS address. Or open a tunnel from your own computer:
            </p>
            <CopyCommand text={tunnelCommand()} label="Copy the command that opens the tunnel" />
            <p>
              Keep that window open and go to <span className="identifier">{tunnelAddress}</span>
            </p>
            <div className="form-actions">
              <button type="button" className="text-button" onClick={onOpenDomain}>
                Open Domain &amp; Network
              </button>
            </div>
          </>
        ) : (
          <>
            <h2>The terminal does not answer</h2>
            <p>A small service on the server starts the shell. It is not running, or this release came without it. This starts it:</p>
            <CopyCommand text={startHelper} label="Copy the command that starts the service" />
            <CheckAgain loading={loading} onReload={onReload} />
          </>
        )}
      </div>
    </section>
  );
}

function CheckAgain({ loading, onReload }: { loading: boolean; onReload: () => void }) {
  return (
    <div className="form-actions">
      <button
        type="button"
        className="text-button"
        aria-disabled={loading || undefined}
        onClick={() => {
          if (!loading) {
            onReload();
          }
        }}
      >
        <Icon name="refresh" size={16} />
        Check again
      </button>
    </div>
  );
}

/** Why the shell is not on this page any more: a name for the state, and what happened. */
const reasons: Partial<Record<Reason, { title: string; text: string }>> = {
  locked: { title: "Locked", text: "Nobody typed for 30 minutes, or the password was changed." },
  replaced: { title: "Opened elsewhere", text: "The terminal was opened in another tab or on another computer." },
  signed_out: { title: "Signed out", text: "The console session ended." },
  denied: { title: "Password needed", text: "This page cannot go on without your password." },
  lost: { title: "Connection lost", text: "There was no connection for more than two minutes." },
};

const tooMany = "Too many wrong passwords.";
const stillOlder =
  "This is your Redgres password, but the terminal still has an older one. This command on the server gives it the new one.";

function sentence(info: TerminalInfo, name: string): ReactNode {
  const running: RunningShell | null = info.session ?? null;
  const root = (
    <>
      Every command runs as root on <span className="identifier">{displayText(info.host ?? "") || name}</span>.
    </>
  );
  if (!running) {
    return root;
  }
  const since = clock(running.started_at);
  return (
    <>
      {running.busy
        ? `The shell from ${since} is still running a command.`
        : `The shell from ${since} is still open.`}{" "}
      {running.attached ? "Another page shows it now and will be disconnected. " : ""}
      {root}
    </>
  );
}

function PasswordForm({
  csrf,
  username,
  info,
  name,
  shell,
  onReload,
}: {
  csrf: string;
  username: string;
  info: TerminalInfo;
  name: string;
  shell: TerminalState;
  onReload: () => void;
}) {
  const [password, setPassword] = useState("");
  const [shown, setShown] = useState(false);
  const [error, setError] = useState("");
  /** The terminal still has the password from before a change. */
  const [older, setOlder] = useState(false);
  const [connecting, setConnecting] = useState(false);
  const field = useRef<HTMLInputElement>(null);
  const alive = useRef(true);
  const lockout = useLockout(() => setError(""));
  const id = useId();
  const reason = shell.reason ? reasons[shell.reason] : undefined;

  useEffect(() => {
    alive.current = true;
    field.current?.focus({ preventScroll: true });
    return () => {
      alive.current = false;
    };
  }, []);

  // The server counts on after a reload of the page.
  useEffect(() => {
    if (info.wait_seconds) {
      lockout.start(String(info.wait_seconds));
      setError(tooMany);
    }
  // eslint-disable-next-line react-hooks/exhaustive-deps -- lockout.start only sets
  }, [info]);

  async function connect(event: FormEvent) {
    event.preventDefault();
    if (connecting || lockout.locked) {
      return;
    }
    if (password === "") {
      field.current?.focus();
      return;
    }
    setConnecting(true);
    setError("");
    setOlder(false);
    lockout.clear();
    try {
      const result = await terminalSession.open(password, csrf);
      if (!alive.current || (result.status === 200 && result.body.terminal)) {
        return;
      }
      setPassword("");
      // The wrong password that is one too many comes back as wrong, and with the wait it began.
      const locked = result.status === 429 || (result.status === 403 && result.retryAfter !== null);
      const behind = !locked && result.body.error?.fields?.password === "older";
      setOlder(behind);
      setError(locked ? tooMany : behind ? stillOlder : errorMessage(result.body, "The terminal could not be opened."));
      if (locked) {
        lockout.start(result.retryAfter);
      } else if (result.status !== 403) {
        // It was turned off, or its service is gone. The page then says so.
        onReload();
      }
    } catch (err) {
      if (alive.current && !(err instanceof DOMException && err.name === "AbortError")) {
        setError("The terminal could not be opened. Reload the page and try again.");
      }
    } finally {
      if (alive.current) {
        setConnecting(false);
        field.current?.focus();
      }
    }
  }

  return (
    <form className="terminal-form" onSubmit={(event) => void connect(event)}>
      {reason ? <h2>{reason.title}</h2> : null}
      <p id={`${id}-about`}>
        {reason ? `${reason.text} ` : ""}
        {sentence(info, name)}
      </p>
      {shell.waiting ? (
        <p className="terminal-form-waiting">
          After you connect, this will be at the prompt: <code>{shell.waiting.text}</code>
        </p>
      ) : null}
      <LockoutText id={`${id}-error`} message={error} lockout={lockout} />
      {older ? <CopyCommand text={turnTerminalOn} label="Copy the command for the server" /> : null}
      <div className="field-stack">
        <label htmlFor={id}>Your Redgres password</label>
        {/* Tells a password manager which sign-in to fill in: the one of the console. */}
        <input type="text" name="username" autoComplete="username" value={username} readOnly hidden />
        <div className="terminal-form-row">
          <div className="password-row">
            <input
              ref={field}
              id={id}
              name="owner_password"
              type={shown ? "text" : "password"}
              autoComplete="current-password"
              autoCapitalize="none"
              spellCheck={false}
              autoCorrect="off"
              value={password}
              readOnly={connecting}
              aria-invalid={error !== "" && !lockout.locked ? true : undefined}
              aria-describedby={error ? `${id}-error` : `${id}-about`}
              onChange={(event) => setPassword(event.target.value)}
            />
            <button
              type="button"
              className="icon-button"
              aria-label={shown ? "Hide password" : "Show password"}
              title={shown ? "Hide password" : "Show password"}
              onClick={() => setShown(!shown)}
            >
              <Icon name={shown ? "eye-off" : "eye"} />
            </button>
          </div>
          <button
            type="submit"
            className="primary-button"
            disabled={lockout.locked}
            aria-disabled={connecting || undefined}
          >
            <span className="steady-label" data-longest="Connecting">
              {connecting ? "Connecting" : info.session ? "Reconnect" : "Connect"}
            </span>
          </button>
        </div>
      </div>
    </form>
  );
}
