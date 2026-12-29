import { FormEvent, useEffect, useId, useRef, useState } from "react";
import { checkSetupLink, createOwner, errorMessage } from "../../api/auth";
import { loadMessage, type ApiErrorBody, type ApiResult } from "../../api/client";
import CopyCommand from "../../components/CopyCommand";
import Icon from "../../components/icons";
import LoadProblem from "../../components/LoadProblem";
import AuthFrame from "./AuthFrame";
import { makeSetupLink, newOwnerPassword, restoreEverything } from "./commands";
import LockoutText from "./LockoutText";
import { judgePassword, minimumLength } from "./newPassword";
import PasswordInput from "./PasswordInput";
import RestoreServer from "./RestoreServer";
import { rememberedUpload } from "./setupReload";
import { useLockout } from "./useLockout";
import { useSetupFile } from "./useSetupFile";
import type { SetupLink } from "./useSetupLink";
import { isPrivateConnection } from "../../connection";

type SetupPageProps = {
  link: SetupLink;
  /** The account is there and the browser is signed in. */
  onCreated: () => void;
};

/** `restoring`: root brings a backup back on this server, which brings an account of its own. */
type LinkState = "checking" | "good" | "refused" | "restoring" | "unknown";

const wholeToken = /^[A-Za-z0-9_-]{43}$/;

/** The answers that end this page, whatever was typed. */
function endOf({ status, body: { error } }: ApiResult<ApiErrorBody>): "refused" | "restoring" | null {
  if (status === 403 && error?.code === "setup_link_invalid") {
    return "refused";
  }
  return status === 409 && error?.code === "operation_in_progress" ? "restoring" : null;
}

/** Where the owner of a new server creates the account, with a link that root made on the server. */
export default function SetupPage({ link, onCreated }: SetupPageProps) {
  const [state, setState] = useState<LinkState>("checking");
  const [attempt, setAttempt] = useState(0);
  const [problem, setProblem] = useState("");
  const [username, setUsername] = useState("admin");
  const [password, setPassword] = useState("");
  const [shown, setShown] = useState(false);
  const [error, setError] = useState("");
  const [usernameProblem, setUsernameProblem] = useState("");
  /** What the server said about the password, or that it was sent before it was fine. */
  const [passwordProblem, setPasswordProblem] = useState("");
  const [submitting, setSubmitting] = useState(false);
  /** The other way: a backup file of another server. */
  const [fromFile, setFromFile] = useState(false);
  const upload = useSetupFile(link.token, (why) => {
    setFromFile(false);
    setState(why);
  });
  const checkAgain = () => setAttempt((count) => count + 1);
  const lockout = useLockout(() => {
    setError("");
    checkAgain();
  });
  const errorId = useId();
  const usernameId = useId();
  const passwordId = useId();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const usernameRef = useRef<HTMLInputElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);
  const whole = wholeToken.test(link.token);

  useEffect(() => {
    passwordRef.current?.focus();
    return () => setPassword("");
  }, []);

  useEffect(() => {
    if (!whole) {
      return;
    }
    const controller = new AbortController();
    setState("checking");
    setError("");
    if (lockout.locked) {
      lockout.clear();
    }
    checkSetupLink(link.token, controller.signal).then(
      (result) => {
        if (controller.signal.aborted) {
          return;
        }
        if (result.status === 204) {
          setState("good");
          return;
        }
        const end = endOf(result);
        if (end) {
          setState(end);
        } else if (result.status === 429) {
          setState("good");
          setError(errorMessage(result.body, "Too many attempts. Try again later."));
          lockout.start(result.retryAfter);
        } else {
          setState("unknown");
          setProblem(loadMessage(result, "your link could not be checked"));
        }
      },
      () => {
        if (!controller.signal.aborted) {
          setState("unknown");
          setProblem(loadMessage(null, "your link could not be checked"));
        }
      },
    );
    return () => controller.abort();
  // eslint-disable-next-line react-hooks/exhaustive-deps -- lockout.start only sets
  }, [link, whole, attempt]);

  // What was there is gone, and the focus with it. A text is read from its heading. The other way does this itself.
  const formShown = whole && !fromFile && (state === "checking" || state === "good");
  const part = fromFile ? "file" : formShown ? "form" : "text";
  const partBefore = useRef(part);
  useEffect(() => {
    if (partBefore.current !== part) {
      partBefore.current = part;
      (part === "form" ? passwordRef : part === "text" ? headingRef : null)?.current?.focus();
    }
  }, [part]);

  const verdict = judgePassword(password, username);

  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (submitting || state !== "good") {
      return;
    }
    setError("");
    setUsernameProblem("");
    setPasswordProblem("");
    if (username.trim() === "") {
      setUsernameProblem("Enter a username.");
      usernameRef.current?.focus();
      return;
    }
    if (!verdict.fine) {
      setPasswordProblem(verdict.text);
      passwordRef.current?.focus();
      return;
    }
    // A password manager saves what stands in a password field.
    setShown(false);
    setSubmitting(true);
    try {
      const result = await createOwner(link.token, username, password);
      if (result.status === 200 && result.body.csrf_token) {
        setPassword("");
        onCreated();
        return;
      }
      const end = endOf(result);
      if (end) {
        setPassword("");
        setState(end);
        return;
      }
      const fields = result.status === 422 ? result.body.error?.fields : undefined;
      if (fields?.username) {
        setUsernameProblem("This username cannot be used.");
        usernameRef.current?.focus();
      } else if (fields?.password) {
        setPasswordProblem(
          fields.password === "too_long" ? "This password is too long." : `Use at least ${minimumLength} characters, and not your username.`,
        );
        passwordRef.current?.focus();
      } else {
        setError(errorMessage(result.body, "Redgres did not answer, so your account may not be there yet."));
        if (result.status === 429) {
          lockout.start(result.retryAfter);
        }
      }
    } catch {
      setError("Redgres did not answer, so your account may not be there yet.");
    } finally {
      setSubmitting(false);
    }
  }

  if (fromFile) {
    return <RestoreServer upload={upload} onBack={() => setFromFile(false)} />;
  }
  if (!formShown) {
    if (whole && state === "unknown") {
      return (
        <AuthFrame steady heading="Create your account" headingRef={headingRef} sentence={sentence}>
          <div className="login-form">
            <LoadProblem text={problem} onRetry={checkAgain} />
          </div>
        </AuthFrame>
      );
    }
    const { heading, says, command } = noForm(whole ? state : "");
    return (
      <AuthFrame steady heading={heading} headingRef={headingRef} sentence={says}>
        <div className="login-form">
          {command ? <CopyCommand text={command} label="Copy the command for the server" /> : null}
          <a className={command ? "text-button" : "primary-button"} href="/">
            Sign in
          </a>
        </div>
      </AuthFrame>
    );
  }

  const checking = state === "checking";
  const describedBy = error || lockout.text ? errorId : "";
  return (
    <AuthFrame steady heading="Create your account" sentence={sentence}>
      <form className="login-form" onSubmit={handleSubmit} aria-busy={submitting || checking} noValidate>
        <LockoutText id={errorId} message={error} lockout={lockout} />
        <div className="login-field">
          <label htmlFor="username">Username</label>
          <input
            ref={usernameRef}
            id="username"
            name="username"
            autoComplete="username"
            autoCapitalize="none"
            spellCheck={false}
            autoCorrect="off"
            maxLength={64}
            value={username}
            onChange={(event) => {
              setUsername(event.target.value);
              setUsernameProblem("");
            }}
            required
            aria-invalid={usernameProblem ? true : undefined}
            aria-describedby={`${describedBy} ${usernameProblem ? usernameId : ""}`.trim() || undefined}
          />
          {usernameProblem ? (
            <p id={usernameId} className="field-problem" role="alert">
              {usernameProblem}
            </p>
          ) : null}
        </div>
        <div className="login-field">
          <label htmlFor="password">Password</label>
          <PasswordInput
            ref={passwordRef}
            id="password"
            name="password"
            shown={shown}
            onShownChange={setShown}
            autoComplete="new-password"
            minLength={minimumLength}
            value={password}
            onChange={(event) => {
              setPassword(event.target.value);
              setPasswordProblem("");
            }}
            required
            aria-invalid={passwordProblem ? true : undefined}
            aria-describedby={`${describedBy} ${passwordId}`.trim()}
          />
          {passwordProblem ? (
            <p id={passwordId} className="field-problem" role="alert">
              {passwordProblem}
            </p>
          ) : (
            <p id={passwordId} className="field-hint password-verdict">
              {verdict.fine ? <Icon name="check" size={14} /> : null}
              {verdict.text}
            </p>
          )}
          {/* The count is for the eyes. This says once that it is enough. */}
          <p className="visually-hidden" role="status">
            {verdict.fine ? "The password is long enough." : ""}
          </p>
        </div>
        <button
          type="submit"
          className="primary-button"
          disabled={lockout.locked}
          aria-disabled={submitting || checking || undefined}
        >
          {checking ? "Checking your link" : "Create account"}
        </button>
        {isPrivateConnection() ? null : (
          <p className="muted-copy">This address is not encrypted. Change this password once your domain works.</p>
        )}
        <p className="login-or">
          <span>or</span>
        </p>
        <button
          type="button"
          className="text-button"
          aria-disabled={submitting || undefined}
          onClick={() => {
            if (!submitting) {
              setPassword("");
              setFromFile(true);
              upload.ask();
            }
          }}
        >
          Restore from a backup file
        </button>
      </form>
    </AuthFrame>
  );
}

const sentence = "This console has one account, and it is yours.";

/** What stands in place of the form, and the command that helps. */
function noForm(state: LinkState | ""): { heading: string; says: string; command?: string } {
  if (state === "restoring") {
    return {
      heading: "A backup is being restored",
      says: "No account can be made until it has ended. The window on your server then says how to sign in. This command shows there how far it is, and goes on when it has stopped.",
      command: restoreEverything,
    };
  }
  if (state === "refused") {
    return {
      heading: "This link does not work",
      says: "It was used already or is too old. If you have an account, sign in. If not, this command on your server makes a new link.",
      command: makeSetupLink,
    };
  }
  // Without its link, because the page was loaded again.
  switch (rememberedUpload()) {
    case "sending":
      return {
        heading: "This page has forgotten your link",
        says: "Open the link from your server again, choose Restore from a backup file and take the same file. It goes on where it stopped. If the link is older than 30 minutes, this command makes a new one.",
        command: makeSetupLink,
      };
    case "sent":
      return {
        heading: "The file is on the server",
        says: "This page was loaded again and cannot follow it any more. This command asks on your server for the password of the file, or shows how far the restore is.",
        command: restoreEverything,
      };
    case "done":
      return { heading: "The restore is over", says: "Sign in with the name and password of your old server. Overview says what came back." };
    case "other-account":
      return {
        heading: "The restore is over",
        says: "The account of your old server did not come along. Sign in with the account of this server. If you do not have its password, this command makes a new one.",
        command: newOwnerPassword,
      };
    case "no-account":
      return {
        heading: "The restore is over",
        says: "The account of your old server did not come along. This command makes a link for a new one.",
        command: makeSetupLink,
      };
    default:
      return {
        heading: "This link is not complete",
        says: "A part of it is missing. Copy all of it from your server, or make a new one there with this command.",
        command: makeSetupLink,
      };
  }
}
